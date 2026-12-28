package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/z"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/cfg"
	"github.com/lesomnus/xli/flg"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/login"
	"github.com/lesomnus/roster/login/admission"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
)

// NewCmdLogin is `roster login`: the box Hydra hands a `login_challenge` to.
//
// A subcommand of this binary for the reason `roster account` and `roster ldap`
// are -- one thing to build and pin, the same `rstr` clients -- and a separate
// process for the same reason too: it holds tenant keys and faces the internet,
// and roster's own listeners must not be in the process that does. See
// `docs/operating.md`, "One process, or six", which says the same thing about
// all of them.
func NewCmdLogin(l *cfg.Loader[cmd.Config], c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "login",
		Brief: "the Login App, for a deployment with Hydra in front",

		Commands: xli.Commands{newCmdLoginServe(l, c), newCmdLoginProvision(c), newCmdLoginDoctor(l, c), newCmdLoginMethods(c)},

		Handler: xli.RequireSubcommand(),
	}
}

func newCmdLoginServe(l *cfg.Loader[cmd.Config], c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "serve",
		Brief: "answer Hydra's login and consent challenges from roster's rows",

		// Bound to `login:`; see `cli/account.go`.
		Flags: flg.Flags{
			cfg.Bind(l, &c.Login.Addr, &flg.String{Name: "listen", Brief: "where to serve the sign-in page; :8091 if empty"}),
			cfg.Bind(l, &c.Login.Roster, &flg.String{Name: "roster", Brief: "roster's data plane, gRPC: host:port"}),
			cfg.Bind(l, &c.Login.Insecure, &flg.Switch{Name: "insecure", Brief: "dial roster without TLS"}),
			cfg.Bind(l, &c.Login.Hydra.Admin, &flg.String{Name: "hydra", Brief: "Hydra's admin API, e.g. http://hydra:4445. Private: anybody who reaches it can sign anybody in as anybody"}),
			cfg.BindText(l, &c.Login.DeploymentKey, &flg.String{Name: "deployment-key", Brief: "this app's one deployment key: rk_…, or one reference as the whole value, '${file:/run/key}' or '${env:NAME}' in single quotes"}),
			cfg.Bind(l, &c.Login.Consent, &flg.String{Name: "consent", Brief: "what the consent hop does: skip (grant what the client asked for; the default) or ask (draw a screen)"}),
			cfg.Bind(l, &c.Login.Base, &flg.String{Name: "base", Brief: "this app's public origin, registered with every provider as the redirect. One for the whole app"}),
			cfg.Bind(l, &c.Login.Enrol, &flg.String{Name: "enrol", Brief: "who a provider may sign in: invited (only somebody already linked), expected (somebody entered by address), domains (and anybody the tenant's own directory vouches for at its mail domains), enrolling (anybody); a tenant may narrow it (config.enrol)"}),
			cfg.BindFunc(l, &c.Login.Seal, &flg.Strings{Name: "seal", Brief: "the key sessions are sealed under, 32 bytes base64, or one reference to it as the whole value, '${env:NAME}' or '${file:/path}' in single quotes; repeat to rotate"}, tokensOf),
			cfg.Bind(l, &c.Login.InsecureCookie, &flg.Switch{Name: "insecure-cookie", Brief: "drop Secure from the cookies, for plain http in development"}),
			cfg.Bind(l, &c.Login.Page.Dir, &flg.String{Name: "static", Brief: "the built sign-in page (ts/dist/login)"}),
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			ctx, stop, err := telemetry(ctx, c, "roster-login")
			if err != nil {
				return err
			}
			defer stop()

			// The block, with the flags bound above already in it.
			lc := c.Login

			// One key rather than one per tenant, and that removes the whole of
			// `minted`: the file a per-tenant key lived in could be absent on a
			// first start -- a fresh volume has no customers, so
			// `roster login provision` skipped them and the server then would not
			// come up, so the customer could never be made. An `rk_` is the
			// **control plane's** and needs no customer to exist, so it can be
			// minted on an empty deployment and there is no cycle to break.
			if lc.DeploymentKey.IsZero() {
				return errors.New("--deployment-key (or login.deployment_key): this app's one deployment key")
			}
			key, err := lc.DeploymentKey.Value()
			if err != nil {
				return fmt.Errorf("login.deployment_key: %w", err)
			}
			// A **deployment** key, and an `rt_` is refused at start rather
			// than at somebody's first sign-in.
			//
			// It would half work, which is the worst shape: an `rt_` resolves to
			// a holder in one tenant already, so `roster-at` is refused for it
			// (`server/keys/at.go`) and every flow reaches a page saying the
			// login is not working -- for every customer, including the one whose
			// key it is. Here rather than in `login.New`, because the prefix is a
			// fact `server/keys` owns and that app may import no server package
			// but `server/front`.
			if !strings.HasPrefix(key, keys.PrefixDeployment) {
				return fmt.Errorf("login.deployment_key (--deployment-key): a deployment key (%s…), and this is not one",
					keys.PrefixDeployment)
			}

			if lc.Roster == "" {
				return errors.New("--roster (or login.roster): where roster speaks gRPC")
			}
			if lc.Addr == "" {
				lc.Addr = ":8091"
			}

			return serveLogin(ctx, lc, key)
		}),
	}
}

// newCmdLoginProvision is `roster login provision`: the credential this app
// needs, made where it will be used and living exactly as long.
//
// # The ordering it exists for
//
// `roster login serve` refuses to start without a tenant key, and a tenant key
// cannot exist before this deployment has run once: minting one takes a tenant,
// and a customer is made afterwards. So a deployment either does it by hand and
// keeps the answer in a Secret, or runs this beside the process -- in the same
// pod, on the same volume, before the server -- and points `login.deployment_key` at the
// file it writes.
//
// The second is better than a Secret and not only shorter. The key never leaves
// the machine it was minted on, there is nothing to rotate because it is
// replaced every time this runs, and a pod that is gone takes its credential
// with it.
//
// # What it makes, and what it refuses to
//
// **Its own front door and nothing else.** For each tenant named in
// `login.clients` it ensures the holder `login-app`, a role holding exactly
// what the app calls as itself, the binding between them, and a key -- then
// writes the key to a file. What it does **not** do is make a tenant: a
// customer is the tenant's, and a command that made one by mentioning it
// would be a way to write rows into somebody else's by typo.
//
// A tenant that is not there is **skipped and said**, not refused. This runs
// beside the server on every start, and a fresh volume has no customers -- so a
// refusal here is a deployment that cannot come up until somebody has run
// something inside a pod that is not running. The Login App stays off until
// `login.addr` names it, which is the line that waits.
//
// # It replaces rather than adds
//
// A key's alias is unique per holder, and a key cannot be read back -- so a
// second run cannot reuse the first one's and must not leave it behind. The old
// row is erased and a new one written, which is why a restart is a rotation and
// why nothing accumulates.
func newCmdLoginProvision(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "provision",
		Brief: "mint this deployment's own Login App key into a file, for `login.deployment_key: ${file:…}`",

		Flags: flg.Flags{
			&flg.String{Name: "out", Brief: "the directory to write login-app.key into; /run/roster-login if empty"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			// Check the policy before rotating the deployment's key, even
			// where the Login App is served in another process.
			door, err := loginDoor(c.Login)
			if err != nil {
				return err
			}
			out, _ := flg.Find[string](cl, "out")
			if out == "" {
				out = "/run/roster-login"
			}
			if err := os.MkdirAll(out, 0o700); err != nil {
				return err
			}

			s, err := unnamed(ctx, *c)
			if err != nil {
				return err
			}
			defer s.Close()
			if err := namedTooEarly(ctx, c, s); err != nil {
				return err
			}

			// The schema, said the way `serve` says it. This runs **before**
			// the server on a fresh volume -- that is the whole point of it --
			// so the tables are not there yet, and a command that assumed they
			// were would fail on exactly the first boot it exists for.
			// `db.migrate: false` is a deployment saying this process may not
			// alter tables, and it is answered here rather than worked around.
			if err := ready(told(ctx, cl), s, c.Db, "data"); err != nil {
				return err
			}

			// **And the control plane's**, which this needs since #36 and did
			// not before: the key is an `rk_` on a control-plane holder, where it
			// was an `rt_` inside each tenant. `roster control key add` says the
			// same thing one file over -- *the control database may be new: this
			// is often the first thing that writes to it* -- and it is truer
			// here, because this is an init container and runs before anything
			// else has opened that database at all.
			//
			// Left out, the first start of a fresh deployment fails in the init
			// container on `no such table: tenant`, the pod never becomes ready,
			// and what the rig reports is `timed out waiting for the condition`
			// about a Deployment. Which is how this was found.
			if s.Control != nil {
				if err := ready(told(ctx, cl), s.Control, c.Control.Db, "control"); err != nil {
					return err
				}
			}

			// Who `--as` names, now that both planes are this build's shape.
			if _, err := namedAt(ctx, c, s); err != nil {
				return err
			}
			if err := checkAdmissionRows(ctx, s, c.Login.Admission, toStderr); err != nil {
				return err
			}

			// The key first, because it is the half that needs no customer.
			//
			// An `rk_` is the **control plane's**, so a fresh volume with no
			// tenants in it can still be given one -- which is what closed the
			// cycle the per-tenant keys had: their files were absent until a
			// customer existed, the server would not start without the files, and
			// the customer could not be made without the server. `deploy/` hit
			// exactly that on its first run against an empty cluster.
			_, borrower, err := provisionKey(ctx, s, loginResolvingFor(c.Login), out)
			if err != nil {
				return err
			}

			// And a nomination per name, which is the per-customer half.
			//
			// Walked off the `Host` rows and not off a list: a tenant that
			// registered a name is a tenant this app fronts (#42), so what used
			// to be `login.clients` is a query. A deployment with no names yet
			// is **said and not refused**, for the reason the skip above was:
			// this runs beside the server on every start, and a fresh volume
			// having nothing to nominate is not a deployment that should fail to
			// come up.
			//
			// To stderr rather than through `log`: this command stands up no
			// telemetry, and what it says is read in `kubectl logs` of an init
			// container.
			n, err := nominate(ctx, s, door, borrower)
			if err != nil {
				return err
			}
			if n == 0 {
				fmt.Fprintln(os.Stderr,
					"roster: no tenant has a `Host` row yet, so there is nobody to front."+
						" The write that gives a tenant its first name nominates it.")
			}

			return nil
		}),
	}
}

// newCmdLoginDoctor is the check a deployment runs before anybody clicks
// anything, and `login/doctor.go` says at length what it is for.
//
// It exits **3** when something is broken, so a Job that runs it fails rather
// than logging into a stream nobody reads, and tells a finding from a doctor
// that could not ask (1). Fragile findings are printed and do
// not fail: they are things that work, and a deployment that has decided to
// live with one should not have a red sync forever.
func newCmdLoginDoctor(l *cfg.Loader[cmd.Config], c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "doctor",
		Brief: "ask hydra whether the clients this app fronts are registered in a way this stack works with",

		Flags: flg.Flags{
			// The setting `login serve --hydra` is, so bound to it the same way.
			cfg.Bind(l, &c.Login.Hydra.Admin, &flg.String{Name: "hydra", Brief: "where hydra's admin API answers; the `login.hydra.admin` block otherwise"}),
			&flg.String{Name: "public", Brief: "where hydra's public endpoints answer, for the half about what hydra was told; derived from --hydra otherwise"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			if _, err := admission.Compile(c.Login.Admission); err != nil {
				return err
			}
			at := c.Login.Hydra.Admin
			if at == "" {
				return errors.New("login.hydra.admin (--hydra): where hydra's admin API answers")
			}

			// What Hydra was told is only answerable on its **public** port,
			// and roster has no field that says where that is -- the Login App
			// needs the admin API and nothing else. Rather than add a setting
			// for a check, this derives it from the address it already has,
			// which is `4445` -> `4444` on a Hydra left at its defaults. A
			// deployment that moved them passes `--public`, and one that does
			// neither is **told** the checks were skipped rather than left to
			// read a pass that did not happen.
			public, _ := flg.Find[string](cl, "public")
			if public == "" {
				public = strings.Replace(at, ":4445", ":4444", 1)
			}

			// Roster knows which tenant a client's redirects resolve to,
			// which names callbacks use and who an admission policy covers.
			//
			// Local, through the server this process can open: `doctor` is a
			// command run beside a deployment, the same place `init` and
			// `key add` are, and asking over the wire would need a credential
			// for a question about rows this shell already reaches. A run that
			// cannot open it is **told** the check was skipped rather than left
			// to read a pass that did not happen, which is `--public`'s
			// arrangement one field over.
			var whose login.Whose
			// And every name of the deployment, for `login.callbacks`: which
			// callbacks a client should list, and which it lists at a name
			// nobody has. Nil where roster cannot be reached, which is said.
			var names []string
			var admissionFindings []login.Finding
			reached := false
			if s, err := built(ctx, *c); err == nil {
				defer s.Close()
				warn := func(_ context.Context, _ bool, msg string) {
					admissionFindings = append(admissionFindings, login.Finding{
						Severity: login.Fragile,
						What:     msg,
						Costs:    "a stale identifier leaves the intended holder outside the admission policy",
					})
				}
				if err := checkAdmissionRows(ctx, s, c.Login.Admission, warn); err != nil {
					return err
				}
				if len(c.Login.Callbacks) > 0 {
					after := ""
					for {
						res, err := s.Ungated.Host().List(ctx, rstr.HostListRequest_builder{After: after}.Build())
						if err != nil {
							return err
						}
						for _, v := range res.GetItems() {
							names = append(names, v.GetName())
						}
						if after = res.GetNext(); after == "" {
							break
						}
					}
				}
				reached = true
				whose = func(ctx context.Context, host string) (string, error) {
					res, err := front.New(s.Ungated).WhoseHost(ctx, rstr.FrontWhoseHostRequest_builder{Host: host}.Build())
					if err != nil {
						return "", err
					}
					v, err := s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
						Ref:    rstr.TenantRef_builder{Id: res.GetTenant()}.Build(),
						Select: rstr.TenantSelect_builder{Alias: z.Ptr(true)}.Build(),
					}.Build())
					if err != nil {
						return "", err
					}

					return v.GetAlias(), nil
				}
			}

			found, err := login.Doctor(ctx, at, public, nil, whose)
			if err != nil {
				return err
			}
			if !reached && len(c.Login.Admission) > 0 {
				found = append(found, login.Finding{
					Severity: login.Fragile,
					What:     "login.admission identifiers could not be checked against roster",
					Costs:    "this run cannot tell whether the policy covers the intended holders",
				})
			}
			found = append(found, admissionFindings...)
			if len(c.Login.Callbacks) > 0 {
				if reached {
					more, err := login.DoctorCallbacks(ctx, at, nil, callbacksOf(c.Login.Callbacks), names)
					if err != nil {
						return err
					}
					found = append(found, more...)
				} else {
					found = append(found, login.Finding{
						Severity: login.Fragile,
						What:     "login.callbacks is not checked against the deployment's names",
						Costs:    "this run cannot reach roster, so which callbacks a client should list is unchecked",
					})
				}
				sort.SliceStable(found, func(i, j int) bool { return found[i].Severity < found[j].Severity })
			}

			broken := 0
			for _, f := range found {
				if f.Severity == login.Broken {
					broken++
				}
				fmt.Fprintln(os.Stdout, f)
			}

			if len(found) == 0 {
				fmt.Fprintln(os.Stdout, "ok: nothing this can see is wrong")

				return nil
			}
			if broken == 0 {
				fmt.Fprintf(os.Stdout, "nothing broken, %d thing(s) to know about\n", len(found))

				return nil
			}

			return finding(fmt.Errorf("%d thing(s) here cannot sign anybody in", broken))
		}),
	}
}

// LoginMethods is what the Login App calls as itself in every tenant.
// Enrolment and admission add what each policy needs ([loginDoor]).
//
// The password half is the flow: read what the tenant is called and whether it
// takes passwords, check a secret and mint the delegation in one call
// (`Delegate`), end it. The provider half is the other way in -- read the
// tenant's `Connection` rows to draw the buttons and to be the relying party,
// find the `Identity` a directory's answer names, link one for somebody the
// policy enrolled, and hand the claim over. `login.Methods` is `Me.Get`, which
// is the claims that go in the token.
//
// **In a tenant**, because this is the role of the holder a tenant nominated:
// it lists what the app calls narrowed to that tenant, and nothing it calls
// otherwise. `SyncService/Watch` was here and is not: it is one stream that
// hears every tenant, opened by the key as itself, and is [LoginResolving]'s.
// `VouchService/Verify` was here too, and out while the app never called it --
// a sign-in needs the delegation, so the forms call `Delegate` -- and is here
// again, for the one call that wants nothing handed back (below).
//
// `Email.Get` is the invitation: an tenant who entered somebody in advance
// knows their address and not the subject a directory will assert, so the first
// sign-in is matched by the one and linked to the other -- for as long as that
// person has no way in, which `HolderService.SignsIn` says. `Email.Attest` is
// the other direction -- the address the directory itself handed over, kept
// with the identity that vouched for it.
//
// **`HolderService.Add` is not here, and that is the point of the list.** It is
// what `enrol: enrolling` and `enrol: domains` need, and making people is a
// wider grant than signing them in: a key that holds it can write a row into an
// tenant's tenant for anybody a directory will vouch for. `provision` adds it
// when -- and only when -- a deployment has written one of those two down as
// `login.enrol`, so the grant follows a line somebody typed rather than a
// default.
//
// `enrol: expected`, which admits the people an tenant entered and nobody
// else, needs nothing beyond this list: it reads an `Email` row and writes an
// `Identity`.
//
// The app draws no account screens and reads nobody's rows but the person it is
// signing in, which is why this list is short and why it is written here rather
// than left to whoever runs the command.
var LoginMethods = append([]string{
	// What the tenant a name resolved to is called, and its alias, which a
	// sign-in is addressed by (`login/at.go`); and whether it takes passwords
	// and fills profiles. Its own row, as the holder it nominated.
	rstr.TenantService_Get_FullMethodName,
	rstr.VouchService_Delegate_FullMethodName,

	// Checking a code of somebody already signed in here, whom a client asked
	// to prove who they are again, with nothing handed back to act with
	// (`login/amr.go`, #757). It widens nothing: `Delegate`, held above,
	// checks the same secret and mints as well.
	rstr.VouchService_Verify_FullMethodName,

	// Setting an authenticator app up as a step of a sign-in, where the
	// tenant says a password is no way in on its own and the person has no
	// second factor (`config.second_factor`, #760). It takes the attempt
	// `Delegate` answered and names nobody, so it widens nothing: what
	// finishes the sign-in is `Delegate` with the app's first code.
	rstr.VouchService_Enrol_FullMethodName,

	rstr.VouchService_Accept_FullMethodName,
	rstr.DelegationService_Revoke_FullMethodName,
	rstr.ConnectionService_Get_FullMethodName,
	rstr.ConnectionService_List_FullMethodName,

	// The client secret a connection keeps, asked at the exchange it is spent
	// in and kept by nothing (`arrives`, `Connection.secret`). Held always,
	// like `Fill`: whether a connection keeps one is each tenant's, and what it
	// answers goes to the issuer the tenant named and nowhere else.
	rstr.ConnectionService_Reveal_FullMethodName,

	rstr.IdentityService_Get_FullMethodName,
	rstr.IdentityService_Add_FullMethodName,
	rstr.EmailService_Get_FullMethodName,

	// Whether an address's domain is one of the tenant's and routes to the
	// connection somebody arrived through, which is what a tenant at
	// `config.enrol: domains` makes a stranger a person by
	// (`arrives.Domains`). Held always, because which policy applies is each
	// tenant's to narrow; it answers about the tenant the caller is narrowed
	// to and no other (`server/front`).
	rstr.FrontService_WhereFrom_FullMethodName,

	// Whether the person an invitation names has arrived yet: an address an
	// operator entered admits somebody only while they have no way in
	// (`arrives.invitation`), and this is the read that says so -- identities,
	// credentials and keys, and never a verifier.
	rstr.HolderService_SignsIn_FullMethodName,

	// Moving somebody to the claim their connection now names, at their next
	// sign-in (`Connection.subject_claim`). Held always, like `Fill`: whether a
	// connection names one is each tenant's, and the move is of a row the
	// token's own `sub` already names, to the claim the same token carries.
	rstr.IdentityService_Resubject_FullMethodName,

	// The address a directory hands over, written down on that directory's
	// word. Without it a person who arrived through one has an account roster
	// cannot say the address of, and the token every product reads is missing
	// the claim it asked for -- with no other route to fix it in a deployment
	// that cannot send mail.
	rstr.EmailService_Attest_FullMethodName,

	// What a tenant's profile setting fills, where a profile has nothing
	// (`TenantProfile`). Held always, because whether to fill is each tenant's
	// to say and this app fronts all of them -- and holding it costs nothing a
	// tenant did not decide: it writes only blanks, reads nothing back, and is
	// called only for a tenant that said `fill`.
	rstr.HolderService_Fill_FullMethodName,
}, login.Methods...)

// LoginResolving is what this app calls naming no tenant -- **before** it knows
// whose flow it is, or about every tenant at once -- and the whole of what its
// key allows.
//
// Two calls, and the list is short because of where the other bound is.
// `keys.At` answers a request carrying `roster-at` as the nominated holder with
// `frame.Whole()` -- the key's own method list is **not** carried through -- so
// what bounds every call inside a flow is that holder's role, which `nominate`
// writes with [LoginMethods]. What this list bounds is the calls that cannot be
// narrowed that way: the one that works out what the narrowing is, and the one
// that is about every tenant at once.
//
//	FrontService.WhoseHost   which tenant claims the name a flow named
//	SyncService.Watch        every tenant's sign-outs, on one stream, so that
//	                         Hydra can be told to forget somebody
//
// `TenantService.Get` was a third, for what the tenant a name resolved to is
// called. It does not come before the narrowing: by then the name has answered
// with a tenant, and the name is what narrows. Held here it was the key reading
// **any** tenant's whole row as itself -- by identifier or by alias, fronted or
// not -- where the app needs one tenant's alias and name. It is asked as the
// holder that tenant nominated now, and is the role's.
//
// A key with no methods at all was the first draft, on the reading that the
// policy hands an `rk_` `frame.Everything` and a list would be a narrowing
// nothing reads. Half right: `policy.Where` does answer `frame.Everything`, and
// its own comment says what the other half is -- *what narrows it is its
// methods*. An empty list is a key that may call nothing, which is what the
// tests said in as many words.
var LoginResolving = []string{
	rstr.FrontService_WhoseHost_FullMethodName,
	rstr.SyncService_Watch_FullMethodName,
}

// loginResolvingFor is what the key is allowed as itself under the `login:`
// block `c`: [LoginResolving], and `HostService/List` where `login.callbacks`
// says something, as `enrol` adds `HolderService/Add` to the role -- every
// `Host` name of the deployment, which the callbacks at the issuer are added
// at (`login/callbacks.go`), read as the key and of every tenant at once, and
// held by no key that does not add them. The key is minted again by every
// `provision` and every start, so a deployment upgraded has it.
func loginResolvingFor(c cmd.LoginConfig) []string {
	vs := slices.Clone(LoginResolving)
	if len(c.Callbacks) > 0 {
		vs = append(vs, rstr.HostService_List_FullMethodName)
	}

	return vs
}

// LoginTenantMethods is the base role for a Login App told
// which tenants it serves (`login.tenants`), under the enrolment policy
// `enrol`: what a flow calls, and the two calls the key
// otherwise makes as itself ([LoginResolving]), which such an app makes as the
// nominee instead. Its key holds nothing of its own. Admission may add a
// further method in a particular tenant ([frontDoorOf.methodsIn]).
func LoginTenantMethods(enrol string) []string {
	return append(policyMethods(LoginMethods, enrol), LoginResolving...)
}

// newCmdLoginMethods is `roster login methods`: the list a Login App's role in
// a tenant has to hold, one method a line, for the `--allow` of `roster app
// install` -- so that a deployment installing a door by hand types no list
// from memory, and the manual cannot say one the release does not call.
func newCmdLoginMethods(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "methods",
		Brief: "print what the Login App's role in a tenant holds, one method a line; --tenants for a door that serves the tenants login.tenants names",

		Flags: flg.Flags{
			&flg.Switch{Name: "tenants", Brief: "for a door told which tenants it serves (login.tenants), whose role also holds what its key would otherwise ask as itself"},
			&flg.String{Name: "tenant-id", Brief: "the tenant's identifier, required with login.admission to print just the grants needed there"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			// The enrolment policy as `login provision` reads it, since
			// `enrolling` and `domains` add the one method that makes people.
			if _, err := arrives.ParseEnrol(c.Login.Enrol); err != nil {
				return fmt.Errorf("login.enrol: %w", err)
			}
			door, err := loginDoor(c.Login)
			if err != nil {
				return err
			}
			var tenant pdid.Id
			if v, _ := flg.Find[string](cl, "tenant-id"); v != "" {
				var ok bool
				tenant, ok = admission.ParseTenant(v)
				if !ok {
					return errors.New("--tenant-id: a tenant's identifier as roster prints it")
				}
			} else if len(c.Login.Admission) > 0 {
				return errors.New("--tenant-id: login.admission makes the role depend on the tenant. Give its identifier")
			}
			if tenants, _ := flg.Find[bool](cl, "tenants"); tenants {
				door.methods = LoginTenantMethods(c.Login.Enrol)
			}
			for _, v := range door.methodsIn(tenant) {
				cl.Println(v)
			}

			return nil
		}),
	}
}

// provisionKey mints the one credential this app holds, into a file.
//
// A **deployment** key, on a control-plane holder, which is the change #36 is:
// it was one `rt_` per tenant on a holder inside each, and what separated
// customers was which key was picked. A `Nomination` in each tenant separates
// them now, per request, so the credential is one and the nomination is what
// narrows it.
//
// Replaced rather than added to, for the reason the per-tenant version was: a
// key's alias is unique per holder and cannot be read back, so the row from the
// last run is of no use to anybody and is one more thing that would answer if it
// leaked. A restart is a rotation.
//
// `methods` is what the key is allowed as itself: [LoginResolving], and what
// the deployment's `login:` block adds to it ([loginResolvingFor]).
func provisionKey(ctx context.Context, s *cmd.Server, methods []string, out string) (string, pdid.Id, error) {
	return provisionDeploymentKey(ctx, s, provisioned, methods, out)
}

// provisionDeploymentKey mints the one deployment key a roster-hosted app holds,
// on a control-plane holder called `alias`, allowed `methods` as itself, into
// `<out>/<alias>.key` -- or into memory alone when `out` is empty. It answers the
// token and the holder, which is what that app's nominations are found by.
//
// The Login App's and the account app's, which are the same act for two apps
// (#76): one credential, and what it may do unnarrowed is only what it calls
// before a request names a tenant.
func provisionDeploymentKey(ctx context.Context, s *cmd.Server, alias string, methods []string, out string) (string, pdid.Id, error) {
	if s.Control == nil {
		return "", pdid.Nil, errors.New("this app's key is a deployment key, and there is no control plane to hold it")
	}

	who, err := cmd.HolderNamed(ctx, s.Control, alias)
	if err != nil {
		return "", pdid.Nil, err
	}

	// [LoginResolving] and not [LoginMethods], which is the split that matters:
	// what a call inside a flow may do is the nominated holder's role, and what
	// this key may do is what it calls before a request names a tenant.
	token, err := mintNamed(ctx, s.Control.Ungated, who.Bytes(), alias, methods, keys.PrefixDeployment)
	if err != nil {
		return "", pdid.Nil, err
	}

	// Into memory alone when nothing names a directory, which is `roster serve`
	// making the key at start; `cli/provision.go` says what that is worth.
	if out == "" {
		return token, who, nil
	}

	path := filepath.Join(out, alias+".key")
	if err := writeKey(path, token); err != nil {
		return "", pdid.Nil, err
	}

	fmt.Fprintf(os.Stderr, "roster: the deployment key for @%s written to %s.\n", alias, path)

	return token, who, nil
}

// loginDoor is what the nominated holder's role allows. [LoginMethods] and
// the enrolment policy are common to every tenant, and [frontDoorOf.methodsIn]
// adds what admission asks for in each. `enrolling` and `domains` make people,
// and making people is wider than signing them in -- so it is granted only
// where a deployment wrote one of them down as `login.enrol`, and never by
// default. A tenant's own `config.enrol` narrows what the front door does and
// grants nothing: it is read at the sign-in, and never widens the front
// door's (`arrives.Tenanted`).
func loginDoor(c cmd.LoginConfig) (frontDoorOf, error) {
	rules, err := admission.Compile(c.Admission)
	if err != nil {
		return frontDoorOf{}, err
	}

	return frontDoorOf{
		alias:      provisioned,
		methods:    policyMethods(LoginMethods, c.Enrol),
		admission:  rules,
		declaredBy: "config: login",
	}, nil
}

// checkAdmissionRows checks a compiled policy's identifiers at the box,
// before a provision rotates the key. A stale identifier leaves whoever it
// was meant to name outside the policy. A provision can precede the resources
// that create a row. A holder already in another tenant can never match, even
// when the policy's tenant is still to be created.
func checkAdmissionRows(ctx context.Context, s *cmd.Server, policies []admission.Policy, tell telling) error {
	for i, p := range policies {
		at, _ := admission.ParseTenant(p.Tenant)
		_, err := s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
			Ref:    rstr.TenantRef_builder{Id: at.Bytes()}.Build(),
			Select: rstr.TenantSelect_builder{}.Build(),
		}.Build())
		if status.Code(err) == codes.NotFound {
			tell(ctx, true, fmt.Sprintf("login.admission[%d].tenant: no such tenant yet. Check the identifier before taking sign-ins", i))
		} else if err != nil {
			return fmt.Errorf("login.admission[%d].tenant: %w", i, err)
		}
		for j, value := range p.Holders {
			id, _ := pdid.Parse(value)
			who, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
				Ref:    rstr.HolderRef_builder{Id: id.Bytes()}.Build(),
				Select: rstr.HolderSelect_builder{Tenant: rstr.TenantSelect_builder{}.Build()}.Build(),
			}.Build())
			if status.Code(err) == codes.NotFound {
				tell(ctx, true, fmt.Sprintf("login.admission[%d].holders[%d]: no such holder yet. Check the identifier before taking sign-ins", i, j))
				continue
			}
			if err != nil {
				return fmt.Errorf("login.admission[%d].holders[%d]: %w", i, j, err)
			}
			if !bytes.Equal(who.GetTenant().GetId(), at.Bytes()) {
				return fmt.Errorf("login.admission[%d].holders[%d]: this holder belongs to another tenant", i, j)
			}
		}
	}

	return nil
}

// policyMethods is a front door's own list and what its enrolment policy adds
// to it -- the Login App's and the account app's alike, since the policy is the
// same word in both.
func policyMethods(own []string, enrol string) []string {
	vs := append([]string{}, own...)
	if enrol == "enrolling" || enrol == "domains" {
		vs = append(vs, rstr.HolderService_Add_FullMethodName)
	}

	return vs
}

// nominate is the per-customer half: in every tenant with a name, a holder the
// app is answered as, its role, and the [rstr.Nomination] that says so for this
// app's key.
//
// It answers with how many tenants it nominated in, because none is a state
// worth saying out loud rather than a failure.
//
// # Walked off the names and not off a list
//
// A tenant that registered a `Host` row is a tenant this app fronts, so *who do
// we front* is a query rather than `login.clients`. That is what #42 made
// possible: the row is theirs to write, so nothing here has to be told about a
// customer by a roster operator.
//
// # Once per tenant, and found by the key's holder
//
// This walked the names and wrote `Host.acts_as` on each, which made two things
// wrong at once. A tenant with eight names had its binding added eight times on
// every start. And a name could nominate only one app, so this overwrote
// whatever any other roster-hosted app had put there -- a product served at the
// very name the Login App narrows to for that product's sign-in.
//
// The nomination is per tenant and per app now (`nomination.proto`): `borrower`
// is the control-plane holder this app's key hangs off, and the row says who
// that key is answered as here. The names only decide which tenants there are.
//
// # Nominating is a way in, and this is the deployment's own work
//
// A narrowed key is answered with the nominated holder's bindings and not its
// own methods, so `server/core` holds a nomination to `mayWriteAWayIn`. This
// goes through the unwalled server with no frame, which is the deployment's own
// work and passes, and the holder it nominates is the one it just made.
func nominate(ctx context.Context, s *cmd.Server, door frontDoorOf, borrower pdid.Id) (int, error) {
	tenants, err := tenantsWithNames(ctx, s)
	if err != nil {
		return 0, err
	}

	n := 0
	for _, t := range tenants {
		in, err := nominateIn(ctx, s, t, door, borrower, toStderr)
		if err != nil {
			return n, err
		}
		if in {
			n++
		}
	}

	return n, nil
}

// telling is where [nominateIn] says what it skipped and what it wrote: a
// command's standard error ([toStderr]), or the log of a process serving a
// call ([toLog]). `skipped` is a tenant left as it was.
type telling func(ctx context.Context, skipped bool, msg string)

// toStderr is a command's: the line `provision` and a start have always said.
func toStderr(_ context.Context, _ bool, msg string) {
	fmt.Fprintf(os.Stderr, "roster: %s.\n", msg)
}

// toLog is a served call's, which has no terminal to say it on.
func toLog(ctx context.Context, skipped bool, msg string) {
	level := slog.LevelInfo
	if skipped {
		level = slog.LevelWarn
	}
	log.From(ctx).Log(ctx, level, msg)
}

// nominateIn is [nominate] in one tenant, `t`: the holder, the role, the
// binding and the nomination, or the tenant skipped and said why. It answers
// whether the app is nominated in it now.
func nominateIn(ctx context.Context, s *cmd.Server, t pdid.Id, door frontDoorOf, borrower pdid.Id, tell telling) (bool, error) {
	// Every row below is the configuration's: it is written because the
	// deployment turned this front door on, and rewritten at every start. So
	// each carries the label that makes it read-only to anybody reaching it
	// through a port (`server/core/declared.go`) -- a tenant ending the Login
	// App's nomination was everybody's sign-in stopping until the next deploy.
	labels := map[string]string{cmd.Declared: door.declaredBy}
	alias, methods := door.alias, door.methodsIn(t)

	at := rstr.TenantRef_builder{Id: t.Bytes()}.Build()

	tn, err := s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
		Ref:    at,
		Select: rstr.TenantSelect_builder{Alias: z.Ptr(true), DateDestroyed: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return false, err
	}
	name := tn.GetAlias()

	// A row of the same name that is somebody else's is said and the
	// tenant skipped, rather than failing the run: this is an init
	// container, and one that fails is every tenant's sign-in down because
	// one tenant named somebody `login-app`.
	skip := func(why string) {
		tell(ctx, true, fmt.Sprintf("%s: not answering @%s's key as @%s/%s: %s", name, alias, name, alias, why))
	}

	// And a tenant that is being destroyed, for the same reason. Its
	// names are the last of it to go, so one whose destruction is under
	// way -- or that an operator holds half way -- is still walked here,
	// and nothing is written into a tenant that is gone: this made a
	// person there at every start, and refused, it would stop the run
	// (#279). A closed tenant is not this, and is provisioned as it was:
	// restored, its people sign in at once.
	if tn.GetDateDestroyed() != nil {
		skip("the tenant is destroyed, and nothing is written into one that is gone")
		return false, nil
	}

	// Whose the rows of this name are, asked before anything is written:
	// the holder is looked at and not yet made or marked ([holderFound]).
	found, err := holderFound(ctx, s, at, alias)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	existing, err := roleNamed(ctx, s, at, alias)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	why, err := somebodys(ctx, s, name, alias, found, existing, labels)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	if why != "" {
		skip(why)
		return false, nil
	}

	who, _, err := holderNamed(ctx, s, at, alias, labels)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	role, err := ensureRoleNamed(ctx, s, at, alias, methods, labels)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	if err := ensureBinding(ctx, s, role, who, labels); err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}

	changed, err := ensureNominated(ctx, s, at, borrower, who, alias, labels)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	if changed {
		tell(ctx, false, fmt.Sprintf("%s: @%s's key is answered as @%s/%s, allowing %d method(s)",
			name, alias, name, alias, len(methods)))
	}

	return true, nil
}

// tenantsWithNames is every tenant that has a `Host` row, once each, in the
// order their first name was written.
//
// Paged, which the walk this replaced was not: it read the first page of names
// and stopped, so the twenty-first name a deployment registered was a tenant
// this app never fronted.
func tenantsWithNames(ctx context.Context, s *cmd.Server) ([]pdid.Id, error) {
	seen := map[pdid.Id]bool{}
	out := []pdid.Id{}

	after := ""
	for {
		vs, err := s.Ungated.Host().List(ctx, rstr.HostListRequest_builder{
			Size:  100,
			After: after,
		}.Build())
		if err != nil {
			return nil, err
		}

		for _, v := range vs.GetItems() {
			t, err := pdid.From(v.GetTenant().GetId())
			if err != nil {
				return nil, err
			}
			if seen[t] {
				continue
			}
			seen[t] = true
			out = append(out, t)
		}

		if after = vs.GetNext(); after == "" {
			return out, nil
		}
	}
}

// ensureNominated makes `borrower`'s keys answer as `who` in this tenant, and
// says whether that changed anything.
//
// Already pointing at them is nothing to write, which keeps a restart from
// being a row changed and a `Watch` event in every tenant.
func ensureNominated(ctx context.Context, s *cmd.Server, at *rstr.TenantRef, borrower pdid.Id, who []byte, name string, labels map[string]string) (bool, error) {
	v, err := s.Ungated.Nomination().Get(ctx, rstr.NominationGetRequest_builder{
		Ref: rstr.NominationRef_builder{
			Borrower: rstr.NominationRefByBorrower_builder{Tenant: at, BorrowerId: borrower.Bytes()}.Build(),
		}.Build(),
		Select: rstr.NominationSelect_builder{
			ActsAs:      rstr.HolderSelect_builder{}.Build(),
			Labels:      z.Ptr(true),
			DateUpdated: z.Ptr(true),
		}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		_, err := s.Ungated.Nomination().Add(ctx, rstr.NominationAddRequest_builder{
			Tenant:     at,
			BorrowerId: borrower.Bytes(),
			ActsAs:     rstr.HolderRef_builder{Id: who}.Build(),
			Name:       name,
			Labels:     labels,
		}.Build())

		return err == nil, err
	}
	if err != nil {
		return false, err
	}

	next, relabel := withLabels(v.GetLabels(), labels)
	repoint := !bytes.Equal(v.GetActsAs().GetId(), who)
	if !relabel && !repoint {
		return false, nil
	}

	patch := rstr.NominationPatchRequest_builder{
		Ref:         rstr.NominationRef_builder{Id: v.GetId()}.Build(),
		DateUpdated: v.GetDateUpdated(),
	}
	if repoint {
		patch.ActsAs = rstr.HolderRef_builder{Id: who}.Build()
	}
	if relabel {
		patch.Labels = next
	}
	_, err = s.Ungated.Nomination().Patch(ctx, patch.Build())

	return err == nil && repoint, err
}

// provisioned is what this command's rows are called, so that a later run finds
// them and a person reading the admin console can tell them from somebody's.
const provisioned = core.LoginRole

func mustFind[T any](cl *xli.Command, name string) T {
	v, _ := flg.Find[T](cl, name)

	return v
}

// serveLogin answers login and consent challenges until ctx is done.
//
// Told a [cmd.LoginConfig] and the key read from it, for the reason
// `serveAccount` is:
// it is called from the command above and from `roster serve` when `login:`
// names an address, and both have to build the same thing.
func serveLogin(ctx context.Context, lc cmd.LoginConfig, key string) error {
	// Both names in every refusal, for the reason `serveLdap` gives: the value
	// reached here from a block or from a flag and this cannot tell which.
	if lc.Hydra.Admin == "" {
		return errors.New("login.hydra.admin (--hydra): where Hydra's admin API answers")
	}
	// What has a form, held to it before anything is dialled; `roster serve`
	// asks the same in `cmd.Build`.
	if err := lc.Meant(); err != nil {
		return err
	}

	sealed, err := sealOf("login", lc.Seal)
	if err != nil {
		return err
	}
	opts := []authsession.Option{}
	if lc.InsecureCookie {
		opts = append(opts, authsession.Insecure())
	}

	// The app's own memory of a browser, on **Hydra's clock**.
	//
	// This session used to live from the form to the consent screen and be
	// closed at the redirect, on the rule that a credential should not outlive
	// its use. The cost of that was invisible and large: the claims in a token
	// are read as the person, with the delegation this session holds, so every
	// flow after the first -- a second product, or the same one opened again --
	// found no session and put nothing but `sub` in the token. With `remember`
	// set, that is **most** flows, and a deployment's tokens carry no name and
	// no address for eight hours at a time.
	//
	// So the session lasts as long as Hydra will skip the form. Hydra
	// remembering this browser and this app remembering it are one fact, and a
	// second clock under it is what produced the hole. No idle window for the
	// same reason: Hydra's `remember_for` is absolute, and an idle timeout here
	// would end the app's half early and bring the empty tokens back for
	// anybody who steps away.
	//
	// **This line is not the whole of it**, though it was written as if it
	// were. A session the front door mints carries the expiry of the
	// delegation it holds, and `authsession` takes the store's lifetime only
	// for a session that came without one -- so the clock that decided was the
	// delegation's, roster's fifteen-minute default, and from fifteen minutes
	// after the form until `remember` ran out every token Hydra issued without
	// a form carried `sub` alone (#121). The app now asks for its delegations
	// to last `remember` and a minute (`login.outlast`), which is the other
	// half of this, in `login.New`. What is set here is still right: it is
	// what a session minted without an expiry gets.
	//
	// What the cookie is worth is the other half of why this is safe: the
	// delegation it holds is narrowed to [login.Methods], which is `Me.Get`
	// and nothing else, about the one person it names. Somebody who steals it
	// reads that person's own profile; they cannot sign in as them, write
	// anything, or read anybody else. And it is revoked where every other
	// delegation is -- `Holder.Invalidate`, which this app already hears
	// through `Sync.Watch`.
	//
	// *Cannot sign in as them* was written before it was so: `POST /accept`
	// told Hydra whoever the cookie named, for any challenge and with roster
	// asked nothing, so a copy of the cookie finished a flow that whoever had
	// the copy began in a browser of their own (#278). It answers one
	// challenge now -- the one the cookie's form was answered at -- and Hydra
	// takes the answer to a challenge only in the browser it raised it for
	// (v26.2.0: *No CSRF value available in the session cookie*, for a
	// verifier carried anywhere else). And roster is asked who is there first,
	// so a cookie whose delegation was revoked, or whose person was signed out
	// everywhere or suspended, names nobody.
	if lc.Remember > 0 {
		opts = append(opts, authsession.WithLifetime(lc.Remember), authsession.WithIdle(0))
	}

	how, err := login.ParseConsent(lc.Consent)
	if err != nil {
		return fmt.Errorf("login.consent (--consent): %w", err)
	}

	var base *url.URL
	if lc.Base != "" {
		base, err = url.Parse(lc.Base)
		if err != nil {
			return fmt.Errorf("login.base (--base): %w", err)
		}
	}

	// The same two words the account app takes, and the same default. What is
	// **not** the same is where `enrolling`'s cost lands: `HolderService.Add` is
	// added to the role `roster login provision` binds to this app's holder in
	// each tenant, never to the key -- so it is only as wide as the tenant that
	// role is in. Said at start rather than at the first stranger's sign-in.
	//
	// The front door's is the ceiling, and each tenant may narrow it
	// (`TenantConfig.enrol`), read at the sign-in it is asked about.
	door, err := arrives.ParseEnrol(lc.Enrol)
	if err != nil {
		return fmt.Errorf("login.enrol (--enrol): %w", err)
	}
	enrol := arrives.Tenanted(door)

	// Read at start, as the account app's is and for its reason.
	private, err := arrives.ParsePrivateHosts(lc.PrivateHosts)
	if err != nil {
		return fmt.Errorf("login.private_hosts: %w", err)
	}

	cfg := login.Config{
		Consent:        how,
		Roster:         lc.Roster,
		Insecure:       lc.Insecure,
		Hydra:          strings.TrimSuffix(lc.Hydra.Admin, "/"),
		Sessions:       authsession.New(sealed, opts...),
		Remember:       lc.Remember,
		InsecureCookie: lc.InsecureCookie,
		Base:           base,
		Enrol:          enrol,
		PrivateHosts:   private,

		// `env:NAME`, a `Connection` row's word for where its secret is kept,
		// which is the row's own and not the file's. The same function the
		// account app resolves a row's with, and its refusals name no app for
		// that reason.
		Secret: account.EnvSecret,

		// One credential, and the app narrows it per request. It was one `rt_`
		// per tenant in a map, with a second map saying which OAuth client was
		// whose so the right key could be picked; both are gone (#36).
		Key: key,

		// The tenants it serves, where the deployment said; every tenant that
		// nominated the key otherwise.
		Tenants:   lc.Tenants,
		Admission: lc.Admission,

		// Which names each client is served at, for its callbacks at the
		// issuer.
		Callbacks: callbacksOf(lc.Callbacks),

		// How many tries one address may make, where the file says how its
		// address is read.
		Limit: doorLimit(lc.Limit.Address),
	}
	if len(lc.Hydra.Header) > 0 {
		cfg.HydraHeader = http.Header{}
		for k, v := range lc.Hydra.Header {
			cfg.HydraHeader.Set(k, v)
		}
	}
	if lc.Page.Dir != "" {
		cfg.Page = cmd.Page(lc.Page.Dir)
	}

	a, err := login.New(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.Close()

	l, err := cmd.Listen(ctx, lc.Addr)
	if err != nil {
		return err
	}
	log.From(ctx).InfoContext(ctx, "login", slog.String("addr", l.Addr().String()),
		slog.String("hydra", cfg.Hydra))

	// With clocks on what a stranger controls, as the account app's listener
	// has (`serveAccount`) and for its reason: how long a request's headers may
	// take to arrive, how long a connection may sit idle, and how much header
	// is read. This listener had none, and it is the one Hydra sends every
	// browser to -- a connection opened and left half way through a header was
	// kept for ever. Nothing bounds a body here, which each route does for
	// itself, or an answer.
	srv := &http.Server{
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	// The sign-in and the sign-out, in one errgroup: an app that answers
	// challenges while roster cannot tell it who has been signed out is an app
	// serving a token it should not have. A listener that fails stops the
	// watcher, and ctx stops both.
	//
	// `App.Watch` stops for nothing else, and returns when ctx is done. A
	// dropped stream is asked for again; one roster refuses -- a deployment
	// with no broker, a key whose list does not name it -- is loud, not fatal,
	// and asked for again every ten minutes; and what Hydra would not take is
	// tried until it does. It returned on a refusal once, and the listener
	// went on answering with nothing listening for sign-outs until the next
	// restart.
	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error { return a.Watch(ctx) })

	// And the callbacks at the issuer, where `login.callbacks` says something
	// (`login/callbacks.go`). As `Watch`, it stops for nothing but ctx: what it
	// cannot do is said and tried again, and a sign-in never waits for it.
	if len(cfg.Callbacks) > 0 {
		g.Go(func() error { return a.Callbacks(ctx) })
	}

	// Stopped as roster's own listeners stop: a request in flight is
	// answered, under the one grace from the signal.
	g.Go(func() error { return cmd.ServeUntil(ctx, srv, l) })

	return g.Wait()
}

// callbacksOf is `login.callbacks` as the Login App takes it.
func callbacksOf(vs []cmd.LoginCallback) []login.Callback {
	out := make([]login.Callback, len(vs))
	for i, v := range vs {
		out[i] = login.Callback{Client: v.Client, Names: v.Names, Redirects: v.Redirects, AfterLogout: v.AfterLogout}
	}

	return out
}

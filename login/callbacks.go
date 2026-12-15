package login

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	rstr "github.com/lesomnus/roster/rstr"
)

// A tenant's new name is a callback of the clients served at it (#708).
//
// # What was so
//
// A product served at a name per tenant (`acme.loft.example`) is one OAuth
// client with a callback at every name (`at.go` says why it is one). A
// tenant's new `Host` row was followed here at once, and by the nominations;
// the issuer was not told. It refuses a redirect its client does not list, so
// until somebody edited the registration the tenant's people got the issuer's
// error page.
//
// # Who adds it
//
// This app, because it is what holds the issuer's admin address, and because
// what a tenant's names are is roster's and this app already follows roster.
// What a client **is** stays the product's and its declaration's: this
// registers no client and writes nothing of one but its two lists of URLs, and
// only for the clients and the names `login.callbacks` says.
//
// # It adds, and it never takes away
//
// The rule `resources` and a declared client (`deploy/clients.yaml`) keep, for
// their reason: what one writer took away might have been another's. A
// callback at a name no tenant has any more does nothing: a flow that names it
// resolves to no tenant, and this app refuses it; and one that names none,
// read off the registration ([App.arrivedAt]), passes it by. `roster login
// doctor` says which those are ([DoctorCallbacks]), and a person prunes.
//
// # When
//
// The names are read at start, on each `SYNC_REASON_NAMES` the stream hears,
// when the stream comes back, and at least every [namesEvery]. Each client's
// registration is read and compared at start, after each reading of the names
// and every [Config.Mend]: a deployment that declares its clients in files
// writes the whole document at a sync and puts back one without these, and
// this puts them back within that period.
//
// # What is missing is added, and no more
//
// `PATCH /admin/clients/{id}`, a JSON patch of nothing but appends: an `add`
// at `/redirect_uris/-` or `/post_logout_redirect_uris/-` for each URL
// missing, which the issuer takes on a list that is there, null or absent
// alike. Then the client is read again, and patched again where something is
// still missing, [mendTries] times at most in a round; what is missing after
// that is no failure, since the next round reads it again. Each patch is said
// in the log, with what it added: it writes at the issuer.
//
// # What that gives, and what it does not
//
// An append sends nothing of what was read, so this app puts back no list it
// read earlier. The issuer itself reads the client, applies the patch and
// writes the whole of it, and has no compare-and-set (it refuses a patch's
// `test`), so of two writes at the same moment one may be lost. Ours is added
// again within the period. Somebody else's -- a sync of the declared client in
// that same moment -- is theirs to run again. Two replicas that add the same
// URL at once may list it twice, which the issuer takes and which does
// nothing.
//
// A failure -- the issuer down, a refusal, roster -- is logged as it begins and
// as it ends and tried again after the stream's backoff. A sign-in never waits
// for this and never fails for it.

// Callback is one client's callbacks at the names it is served at
// (`login.callbacks`).
type Callback struct {
	// Client is its id at the issuer, which holds it already.
	Client string

	// Names is which names it is served at: an exact name, or `*.` before a
	// name, where `*` is exactly one label.
	Names []string

	// Redirects and AfterLogout are URLs with `{name}` once, in the host.
	Redirects   []string
	AfterLogout []string
}

// callbackName is what a callback's URL says a name is in.
const callbackName = "{name}"

// namesEvery is the longest the names are believed before they are read
// again, whatever the stream said.
const namesEvery = time.Minute

// mendEvery is how often each client's registration is read and compared,
// where [Config.Mend] does not say.
const mendEvery = 10 * time.Second

// mendTries is how many patches one round makes of a client, each read again
// after, before it leaves what is still missing to the next round.
const mendTries = 3

// covers is whether a pattern of [Callback.Names] covers a name.
func covers(pattern, name string) bool {
	rest, wild := strings.CutPrefix(pattern, "*.")
	if !wild {
		return pattern == name
	}
	label, tail, ok := strings.Cut(name, ".")

	return ok && label != "" && tail == rest
}

// Covers is whether any of its names covers `name`.
func (c Callback) Covers(name string) bool {
	return slices.ContainsFunc(c.Names, func(p string) bool { return covers(p, name) })
}

// Wants is what the client's registration should list of these callbacks,
// given the deployment's names: every URL at every name covered, each once,
// in order.
func (c Callback) Wants(names []string) (redirects, afterLogout []string) {
	for _, n := range names {
		if !c.Covers(n) {
			continue
		}
		for _, u := range c.Redirects {
			redirects = append(redirects, strings.Replace(u, callbackName, n, 1))
		}
		for _, u := range c.AfterLogout {
			afterLogout = append(afterLogout, strings.Replace(u, callbackName, n, 1))
		}
	}
	slices.Sort(redirects)
	slices.Sort(afterLogout)

	return slices.Compact(redirects), slices.Compact(afterLogout)
}

// nameOf is the name a registered URL is at, read through one of the entry's
// URLs, or empty where it is not of that URL's shape.
func nameOf(shape, u string) string {
	before, after, ok := strings.Cut(shape, callbackName)
	if !ok || !strings.HasPrefix(u, before) || !strings.HasSuffix(u, after) || len(u) < len(before)+len(after) {
		return ""
	}
	n := u[len(before) : len(u)-len(after)]
	if n == "" || strings.ContainsAny(n, "/:?#@") {
		return ""
	}

	return n
}

// namesMoved says the names may have changed: the stream said so, or came
// back. Never waits.
func (a *App) namesMoved() {
	select {
	case a.renamed <- struct{}{}:
	default:
	}
}

// Callbacks keeps every client of `login.callbacks` listing a callback at
// every name it is served at, and blocks until ctx is done. With nothing in
// `login.callbacks` it returns at once.
func (a *App) Callbacks(ctx context.Context) error {
	if len(a.c.Callbacks) == 0 {
		return nil
	}
	log := slog.Default()

	every := a.c.Mend
	if every <= 0 {
		every = mendEvery
	}

	var (
		names   []string
		read    time.Time
		reread  = true
		wait    = watchBackoff
		failing error

		// Which clients the issuer was found not to hold, said once until
		// that changes.
		absent = map[string]bool{}
	)
	for ctx.Err() == nil {
		err := func() error {
			if reread || a.now().Sub(read) >= namesEvery {
				ns, err := a.hostNames(ctx)
				if err != nil {
					return err
				}
				names, read, reread = ns, a.now(), false
			}
			// Each client on its own: one the issuer refuses does not keep
			// the others from their callbacks.
			var failed []error
			for _, c := range a.c.Callbacks {
				held, err := a.mend(ctx, c, names)
				if err != nil {
					failed = append(failed, fmt.Errorf("%s: %w", c.Client, err))

					continue
				}
				switch {
				case !held && !absent[c.Client]:
					absent[c.Client] = true
					log.WarnContext(ctx, "login: the issuer holds no such client, so no callback is added to it; it is asked again",
						"client", c.Client)
				case held && absent[c.Client]:
					delete(absent, c.Client)
					log.InfoContext(ctx, "login: the issuer holds the client now, and its callbacks are added", "client", c.Client)
				}
			}

			return errors.Join(failed...)
		}()
		if ctx.Err() != nil {
			// Stopping, which is no failure to say.
			return nil
		}

		pause := every
		switch {
		case err != nil:
			if failing == nil {
				if status.Code(err) == codes.PermissionDenied {
					log.ErrorContext(ctx, "login: this key may not list the deployment's names (HostService/List), so no tenant's name is added as a callback; "+
						"run `roster login provision` again, which mints the key with it", "err", err)
				} else {
					log.ErrorContext(ctx, "login: a tenant's names cannot be added as callbacks at the issuer; tried again", "err", err)
				}
			}
			failing = err
			pause = wait
			wait = min(wait*2, watchAtMost)
			reread = true
		case failing != nil:
			log.InfoContext(ctx, "login: a tenant's names are added as callbacks at the issuer again")
			failing = nil
			wait = watchBackoff
		}

		t := time.NewTimer(pause)
		select {
		case <-ctx.Done():
		case <-a.renamed:
			reread = true
		case <-t.C:
		}
		t.Stop()
	}

	return nil
}

// hostNames is every `Host` name of the deployment, every page, asked as the
// key itself.
func (a *App) hostNames(ctx context.Context) ([]string, error) {
	var out []string
	after := ""
	for {
		res, err := a.roster.Host().List(ctx, rstr.HostListRequest_builder{After: after}.Build())
		if err != nil {
			return nil, err
		}
		for _, v := range res.GetItems() {
			out = append(out, v.GetName())
		}
		if after = res.GetNext(); after == "" {
			return out, nil
		}
	}
}

// mend adds to one client what it should list and does not. It answers false
// for a client the issuer does not hold, which it leaves as it is.
func (a *App) mend(ctx context.Context, c Callback, names []string) (bool, error) {
	redirects, afterLogout := c.Wants(names)
	if len(redirects) == 0 && len(afterLogout) == 0 {
		return true, nil
	}

	for try := 0; ; try++ {
		v, err := a.admin.getClient(ctx, c.Client)
		if err != nil {
			return true, err
		}
		if v == nil {
			return false, nil
		}
		ops, added := appends(v, redirects, afterLogout)
		if len(ops) == 0 || try == mendTries {
			// Done, or another writer's moment: the next round reads it again.
			return true, nil
		}
		if err := a.admin.patchClient(ctx, c.Client, ops); err != nil {
			return true, err
		}
		slog.Default().InfoContext(ctx, "login: callbacks added at the issuer", "client", c.Client, "added", added)
	}
}

// patchOp is one operation of a JSON patch (RFC 6902).
type patchOp struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value"`
}

// appends is the patch that appends to the client's two lists what of
// `redirects` and `afterLogout` they do not list, and those URLs; nothing
// where nothing is missing. Redirects first, though one patch is applied
// whole.
func appends(v *hydraClient, redirects, afterLogout []string) ([]patchOp, []string) {
	var (
		ops   []patchOp
		added []string
	)
	for _, f := range []struct {
		path string
		has  []string
		want []string
	}{
		{"/redirect_uris/-", v.Redirects, redirects},
		{"/post_logout_redirect_uris/-", v.AfterOut, afterLogout},
	} {
		for _, u := range f.want {
			if slices.Contains(f.has, u) {
				continue
			}
			ops = append(ops, patchOp{Op: "add", Path: f.path, Value: u})
			added = append(added, u)
		}
	}

	return ops, added
}

// DoctorCallbacks is what `roster login doctor` says of `login.callbacks`,
// given every `Host` name of the deployment:
//
//   - a client the issuer does not hold is **broken**: nothing is added to it
//   - a name covered whose callback its client does not list is **broken**: its
//     people are refused by the issuer, until the Login App adds it
//   - a callback of the entry's shape at a name no tenant has is **fragile**:
//     it does nothing, since a flow that names it resolves to no tenant and one
//     that names none passes it by, and the Login App never takes one away, so
//     a person prunes it
func DoctorCallbacks(ctx context.Context, hydra string, header http.Header, cs []Callback, names []string) ([]Finding, error) {
	a := admin{base: strings.TrimSuffix(hydra, "/"), header: header, client: http.DefaultClient}

	out := []Finding{}
	for _, c := range cs {
		v, err := a.getClient(ctx, c.Client)
		if err != nil {
			return nil, err
		}
		if v == nil {
			out = append(out, Finding{
				Severity: Broken, About: c.Client,
				What:  "login.callbacks names it, and hydra has no such client",
				Costs: "no callback is added to it, so nobody signs in at a name it is served at; the Login App registers no client, its declaration does",
			})

			continue
		}

		redirects, afterLogout := c.Wants(names)
		for _, f := range []struct {
			key  string
			want []string
			has  []string
		}{{"redirect_uris", redirects, v.Redirects}, {"post_logout_redirect_uris", afterLogout, v.AfterOut}} {
			for _, u := range f.want {
				if slices.Contains(f.has, u) {
					continue
				}
				out = append(out, Finding{
					Severity: Broken, About: c.Client,
					What:  fmt.Sprintf("%s does not list %s, at a name it is served at", f.key, u),
					Costs: "the issuer refuses its people there until the Login App adds it, which it does within ten seconds of running",
				})
			}
		}

		for _, f := range []struct {
			key    string
			shapes []string
			has    []string
		}{{"redirect_uris", c.Redirects, v.Redirects}, {"post_logout_redirect_uris", c.AfterLogout, v.AfterOut}} {
			for _, u := range f.has {
				for _, shape := range f.shapes {
					n := nameOf(shape, u)
					if n == "" || !c.Covers(n) || slices.Contains(names, n) {
						continue
					}
					out = append(out, Finding{
						Severity: Fragile, About: c.Client,
						What:  fmt.Sprintf("%s lists %s, at %s, which no tenant has", f.key, u, n),
						Costs: "it does nothing, since a flow that names it resolves to no tenant and one that names none passes it by; the Login App adds and never takes away, so a person prunes it",
					})

					break
				}
			}
		}
	}

	return out, nil
}

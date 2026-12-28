package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/quote"
)

// A tenant made from a template the deployment declares (#706).
//
// A portal -- a service a customer uses to make a workspace -- had no way to
// make a tenant somebody could use. `TenantService/Add` makes the tenant and
// its `admin`, and then somebody wrote the connection people sign in through,
// with the deployment's secret, the name it is served at, each app's
// installation at the box, and a way in for the first person. A bare
// deployment key could not even call `Add`: nobody hands out what they do not
// hold, and a key holds nothing in a tenant (`mayGrant`).
//
// So `Provision` is the deployment's verb (`tenant_svc.ext.proto` says who may
// call it and why it is not `Add`), and what it writes is the template's: the
// caller names a template, an alias, a name and an owner, and nothing else.

// Template is a tenant as this deployment's configuration declares one
// (`tenant.templates`), as data of this package's: what `cmd` reads its file
// into, so that nothing of YAML reaches the core.
type Template struct {
	// Hosts are the names the tenant is served at, each with `{alias}` once,
	// which is the tenant's alias.
	Hosts []string

	// Connections are the connections people of the tenant sign in through.
	// `tenant` is left out of each, and filled with the tenant made.
	Connections []*app.ConnectionAddRequest

	// Config is the tenant's settings, as `Add` takes them. Nil is none.
	Config *app.TenantConfig

	// Apps are the apps installed in it, by name ([Installing]).
	Apps []string
}

// AliasIn is what a template's host holds once in place of the tenant's alias.
const AliasIn = "{alias}"

// Provisioning calls `write` with a server that writes as the deployment, on
// `drv`, the transaction a provision's tenant row was written in, and with the
// context `write` is to write by ([AsTheDeployment]).
//
// # Why a function, and not a server
//
// The rows after the tenant's are the deployment's own work: written with the
// frame set aside, which the walled stack a caller reaches cannot write --
// its wall is a predicate on who is asking, and nobody is. So they are
// written through the stack with no wall, which this package is never handed
// to keep ([Releasing]'s reason): `cmd` rebinds it onto `drv` for the length
// of the one call, as it does for [Fronting], and the rules of this layer
// stand in front of it there as here.
type Provisioning func(ctx context.Context, drv dialect.Driver, write func(ctx context.Context, at app.Server) error) error

// Installing installs the app this deployment declares as `app` in `tenant`,
// whose alias is `alias`, on `drv`, the transaction the write is in:
// `roster app install --file` from the app's document, with each holder of
// `administer` administering it -- their identifiers, each of the tenant's.
// Nil is a deployment that installs none: a template that names an app, and
// `Install`, are refused `Unimplemented`.
//
// `mends` is whether what a tenant took away is put back, as the command
// puts it back: true of the deployment at work in its own process and of an
// operator, false of a key ([coreTenant.Install]). It answers the release the
// tenant is recorded at and what was written, a sentence each, as the command
// says it; an app no document declares is [ErrUndeclared], and somebody in
// `administer` for an app whose document serves nothing is [ErrServesNothing].
//
// A function of `cmd`'s for [Fronting]'s reasons: an app's document is read by
// `cli`, which this package does not import, and what is written is written
// through the server with no wall.
type Installing func(ctx context.Context, drv dialect.Driver, tenant pdid.Id, alias string, app string, administer [][]byte, mends bool) (Installed, error)

// Installed is what came of an install: the release the tenant is recorded at
// now, and what was written, a sentence each.
type Installed struct {
	Release int
	Said    []string
}

// ErrUndeclared is an [Installing] asked for an app no document of `apps`
// declares, which each verb refuses in words of its own.
var ErrUndeclared = errors.New("no document of apps declares it")

// ErrServesNothing is an [Installing] asked to have somebody administer an app
// whose document serves nothing of its own, answered before anything is
// written: what an administrator of an app is handed is the app's own methods
// and roster's verbs over what is the app's, and such an app has neither. Each
// verb meets it in its own way: `Install` refuses it on `administer`, which
// its caller named, and `Provision` installs the app with nobody to
// administer it, since nobody asked it for anybody.
var ErrServesNothing = errors.New("its document serves nothing of its own, so nobody is given it to administer")

// The deployment's own work, with the caller beside it.

// asideKey is what [AsTheDeployment] keeps the caller's frame under.
type asideKey struct{}

// AsTheDeployment is `ctx` for writes that are the deployment's own work done
// for a caller, three things together:
//
//   - the frame set aside (`frame.Without`), so every rule below answers as it
//     does for the deployment: the caller holds nothing in a tenant being made,
//     and the rules about handing out would refuse the first role;
//   - the caller kept beside it ([SetAside]), so that the trail still names
//     them on every row (`cmd` wraps the trail's recorder to read it);
//   - admission trusted (`bare.TrustAdmission`), as every write of the
//     deployment's own in roster is: a hook is asked about what a caller does,
//     and was asked already about the write that made it the deployment's
//     work. Of a `Provision` that is the tenant's row, which is written with
//     the caller's own frame, so the hook is asked once, with the caller as
//     the caller and `Provision`'s request as the request, and not again about
//     each row the template writes into the tenant.
func AsTheDeployment(ctx context.Context) context.Context {
	if f, ok := frame.From(ctx); ok {
		ctx = context.WithValue(ctx, asideKey{}, f)
	}

	return bare.TrustAdmission(frame.Without(ctx))
}

// SetAside is the frame [AsTheDeployment] set aside, and false where there is
// none: a context it did not make, or one of a caller with no frame.
func SetAside(ctx context.Context) (*frame.Frame, bool) {
	f, ok := ctx.Value(asideKey{}).(*frame.Frame)

	return f, ok && f != nil
}

// Provision makes a tenant from a template; see `tenant_svc.ext.proto`.
//
// # Who may, and whose work it is
//
// The deployment ([Core.deployment]): a key as itself, an operator at
// `admin.addr`, the box. Asked first, before anything is read. The request,
// the template and the owner are read through the stack that was called, as
// the caller; so is the tenant's row written, which is what a hook is asked
// about. Every row after it is the deployment's own work, written as
// [AsTheDeployment] says through the server [Rules.Provisioning] hands over,
// in front of which this layer stands too: every rule that would meet a row
// written on its own -- the form of a connection, a name taken, an account
// that is not the provider's to say -- meets it there.
//
// # One transaction
//
// The tenant, its connections, its hosts (which nominate the front doors,
// [Fronting]), its apps ([Installing]), the owner on `admin`, and an owner's
// invitation where they brought no account ([coreHolder.Invite]): a refusal
// anywhere leaves nothing. But for one thing, which is not in this database:
// an app's holder at the control plane, which an install makes where there is
// none. That write is idempotent, and one left by a refusal is a holder with
// no key, which the next install of that app uses.
func (s coreTenant) Provision(ctx context.Context, req *app.TenantProvisionRequest) (*app.TenantProvisionResponse, error) {
	if s.prefix != keys.PrefixTenant {
		return nil, status.Error(codes.FailedPrecondition,
			"the control plane's tenant is this deployment, and a tenant is provisioned on the data plane")
	}
	if !s.deployment(ctx) {
		return nil, status.Error(codes.PermissionDenied,
			"TenantService/Provision is the deployment's: a key of its own as itself, an operator at its admin port or a command at the box. "+
				"Somebody of a tenant, and a key narrowed to one, does not make tenants, whatever their role names")
	}

	t, ok := s.rules.Templates[req.GetTemplate()]
	if !ok {
		return nil, pderr.Invalidf("template", "this deployment declares no template called %s (tenant.templates)", quote.Sent(req.GetTemplate()))
	}
	if s.rules.Provisioning == nil {
		return nil, status.Error(codes.Unimplemented, "this server cannot write a tenant's rows as the deployment, so it provisions none")
	}
	if len(t.Apps) > 0 && s.rules.Installing == nil {
		return nil, status.Errorf(codes.Unimplemented,
			"template: %s installs apps, and this server cannot install one; a template that installs none is provisioned here", req.GetTemplate())
	}

	add := app.TenantAddRequest_builder{
		Id:    req.GetId(),
		Alias: req.GetAlias(),
		Name:  req.GetName(),
	}.Build()
	if t.Config != nil {
		add.SetConfig(proto.Clone(t.Config).(*app.TenantConfig))
	}
	add, err := addWithConfig(add)
	if err != nil {
		return nil, err
	}
	// Asked here, as `Add` asks it: the row below is written past this
	// layer's `Add`.
	if err := s.mayHoldFactors(add.GetConfig()); err != nil {
		return nil, err
	}
	if err := mayLinkRecovery(nil, add.GetConfig()); err != nil {
		return nil, err
	}

	owner, err := s.owner(ctx, req, t)
	if err != nil {
		return nil, err
	}

	// One transaction. The owner was read and matched before it, and nothing of
	// theirs is written, so there is nothing of theirs to lock; the tenant's
	// row is written first and nobody else can see it, so the order of locks
	// a person's row before their tenant's keeps (#705) has nothing to hold
	// against here.
	var out *app.Tenant
	var invited *app.HolderInviteResponse
	err = s.atomicallyOn(ctx, "make a tenant and what its template writes into it as one", func(next app.Server, drv dialect.Driver) error {
		// The row, as the caller, through the stack they called: what the
		// hook is asked about, once.
		v, err := next.Tenant().Add(ctx, add)
		if status.Code(err) == codes.AlreadyExists {
			return status.Errorf(codes.AlreadyExists, "alias: a tenant called @%s, or of that identifier, is here already", req.GetAlias())
		}
		if err != nil {
			return err
		}

		// And the rest, as the deployment, on the same transaction.
		err = s.rules.Provisioning(ctx, drv, func(work context.Context, at app.Server) error {
			invited, err = s.fill(work, drv, at, v, t, owner, req.GetTemplate())
			return err
		})
		if err != nil {
			return err
		}

		out = v

		return nil
	})
	if err != nil {
		return nil, err
	}

	return app.TenantProvisionResponse_builder{
		Tenant:            out,
		Invitation:        invited.GetToken(),
		InvitationExpired: invited.GetDateExpired(),
	}.Build(), nil
}

// fill writes, through `at` on `drv`, what makes `v` whole and what the
// template `t` declares in it, and the owner onto its `admin`; and answers an
// invitation for `admin` where the owner brought no account, nil otherwise.
func (s coreTenant) fill(work context.Context, drv dialect.Driver, at app.Server, v *app.Tenant, t Template, owner *owned, template string) (*app.HolderInviteResponse, error) {
	admin, err := s.whole(work, at, v)
	if err != nil {
		return nil, err
	}
	tenant := app.TenantRef_builder{Id: v.GetId()}.Build()

	for i, c := range t.Connections {
		c = proto.Clone(c).(*app.ConnectionAddRequest)
		c.SetTenant(tenant)
		if _, err := at.Connection().Add(work, c); err != nil {
			return nil, fmt.Errorf("template %s, connections[%d]: %w", template, i, err)
		}
	}

	for _, h := range t.Hosts {
		name := strings.Replace(h, AliasIn, v.GetAlias(), 1)
		_, err := at.Host().Add(work, app.HostAddRequest_builder{Tenant: tenant, Name: name}.Build())
		if status.Code(err) == codes.AlreadyExists {
			return nil, status.Errorf(codes.AlreadyExists, "%s: another tenant is served at this name already, so @%s cannot be", name, v.GetAlias())
		}
		if err != nil {
			return nil, err
		}
	}

	id, err := pdid.From(v.GetId())
	if err != nil {
		return nil, err
	}
	// A tenant made in this transaction has taken nothing away, so there is
	// nothing for `mends` to decide: true, as the command.
	for _, a := range t.Apps {
		_, err := s.rules.Installing(work, drv, id, v.GetAlias(), a, [][]byte{admin}, true)
		if errors.Is(err, ErrServesNothing) {
			// `admin` is the deployment's choice and not the caller's, made
			// so that the tenant's administrator holds what each app serves;
			// an app that serves nothing has nothing of its own to hand on,
			// so it is installed with nobody administering it. Refused, the
			// caller was refused on `administer`, a field it never sent. It
			// is answered before anything is written, so the transaction
			// goes on.
			_, err = s.rules.Installing(work, drv, id, v.GetAlias(), a, nil, true)
		}
		if errors.Is(err, ErrUndeclared) {
			return nil, status.Errorf(codes.FailedPrecondition, "template: installs %s, and no document of apps: declares it", a)
		}
		if err != nil {
			return nil, err
		}
	}

	if owner == nil {
		return nil, nil
	}
	if err := owner.write(work, at, admin); err != nil {
		return nil, err
	}
	if len(owner.identities) > 0 {
		return nil, nil
	}

	// An owner with no account to bring: nothing else lets them in -- a
	// recovery mail gives no password to somebody who holds a role of
	// roster's, and an address links nobody who does -- so they are invited,
	// through the same server, by the same rules as any invitation, as the
	// deployment's own work. The caller delivers it.
	return at.Holder().Invite(work, app.HolderInviteRequest_builder{
		Ref: app.HolderRef_builder{Id: admin}.Build(),
	}.Build())
}

// owned is what of the owner goes onto `admin`: their name, one address, and
// their accounts at the template's connections.
type owned struct {
	name       string
	address    string
	identities []*app.IdentityAddRequest
}

// owner reads who `req.owner` is, before anything is written, and refuses
// somebody who cannot be the first administrator; nil where it names nobody,
// which leaves `admin` as `Add` does.
func (s coreTenant) owner(ctx context.Context, req *app.TenantProvisionRequest, t Template) (*owned, error) {
	if len(req.GetOwner()) == 0 {
		if req.GetAddress() != "" {
			return nil, pderr.Invalidf("address", "an address of the owner's, and no owner is named")
		}

		return nil, nil
	}

	nobody := func(why string) error {
		return pderr.Invalidf("owner", "names nobody: %s", why)
	}
	id, err := pdid.From(req.GetOwner())
	if err != nil {
		return nil, nobody(err.Error())
	}
	if id.Domain() != pd.HolderDomain {
		return nil, nobody("not the identifier of a holder")
	}

	h, err := s.Next().Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Id: id.Bytes()}.Build(),
		Select: app.HolderSelect_builder{
			Name:         z.Ptr(true),
			Labels:       z.Ptr(true),
			DateDisabled: z.Ptr(true), DateStarted: z.Ptr(true), DateExpired: z.Ptr(true),
			DateErased: z.Ptr(true),
			Tenant: app.TenantSelect_builder{
				DateClosed:    z.Ptr(true),
				DateDestroyed: z.Ptr(true),
			}.Build(),
		}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		// An erased holder is read as no holder at all, so it is refused
		// here, as nobody, and not below as somebody erased.
		return nil, nobody("no holder has that identifier, or the one who had it was erased")
	}
	if err != nil {
		return nil, err
	}

	refused := func(why string) error {
		return status.Errorf(codes.FailedPrecondition, "owner: %s, and is nobody to make a tenant's first administrator of", why)
	}
	switch {
	case h.GetDateErased() != nil:
		return nil, refused("erased")
	case !h.InWindow(time.Now()):
		return nil, refused("outside the access period")
	case h.GetDateDisabled() != nil:
		return nil, refused("suspended")
	case h.GetTenant().GetDateDestroyed() != nil:
		return nil, refused("of a tenant that is destroyed")
	case h.GetTenant().GetDateClosed() != nil:
		return nil, refused("of a tenant that is closed")
	case h.NoPerson():
		return nil, refused("an app's holder or a front door's, and no person")
	}

	out := &owned{name: h.GetName()}
	if out.address, err = s.ownersAddress(ctx, id, req.GetAddress()); err != nil {
		return nil, err
	}
	// None is no refusal: `fill` invites them.
	if out.identities, err = s.ownersAccounts(ctx, id, h.GetTenant().GetId(), t); err != nil {
		return nil, err
	}

	return out, nil
}

// ownersAddress is the address that goes with the owner: the one `said`
// names, which must be one they proved, or with none said the one they proved
// first; empty where they proved none.
func (s coreTenant) ownersAddress(ctx context.Context, owner pdid.Id, said string) (string, error) {
	type proved struct {
		address string
		at      time.Time
	}
	var all []proved
	var unproved []string
	if err := listAll(func(after string) ([]*app.Email, string, error) {
		vs, err := s.Next().Email().List(ctx, app.EmailListRequest_builder{
			Filters: []*app.EmailFilter{app.EmailFilter_builder{Holder: app.HolderRef_builder{Id: owner.Bytes()}.Build()}.Build()},
			After:   after,
		}.Build())
		return vs.GetItems(), vs.GetNext(), err
	}, func(e *app.Email) {
		if v := e.GetDateVerified(); v != nil {
			all = append(all, proved{e.GetAddress(), v.AsTime()})
		} else {
			unproved = append(unproved, e.GetAddress())
		}
	}); err != nil {
		return "", err
	}

	if said != "" {
		w := front.Address(said)
		if slices.ContainsFunc(all, func(p proved) bool { return p.address == w }) {
			return w, nil
		}
		if slices.Contains(unproved, w) {
			return "", pderr.Invalidf("address", "%s is the owner's, and nobody proved it there; one of their proved addresses goes with them", quote.Sent(said))
		}

		return "", pderr.Invalidf("address", "%s is not the owner's", quote.Sent(said))
	}
	if len(all) == 0 {
		return "", nil
	}
	first := slices.MinFunc(all, func(a, b proved) int { return a.at.Compare(b.at) })

	return first.address, nil
}

// ownersAccounts is the owner's accounts at the template's connections: each
// identity of theirs whose connection, in their own tenant, is at the same
// issuer as one of the template's, names people by the same claim, and is the
// same client -- unless the claim is `oid`, which is the person whichever
// client asks, where a `sub` may be one a provider mints for each client. Each
// is written with the template's connection's name and the same subject.
func (s coreTenant) ownersAccounts(ctx context.Context, owner pdid.Id, tenant []byte, t Template) ([]*app.IdentityAddRequest, error) {
	var ids []*app.Identity
	if err := listAll(func(after string) ([]*app.Identity, string, error) {
		vs, err := s.Next().Identity().List(ctx, app.IdentityListRequest_builder{
			Filters: []*app.IdentityFilter{app.IdentityFilter_builder{Holder: app.HolderRef_builder{Id: owner.Bytes()}.Build()}.Build()},
			After:   after,
		}.Build())
		return vs.GetItems(), vs.GetNext(), err
	}, func(v *app.Identity) { ids = append(ids, v) }); err != nil {
		return nil, err
	}

	out := []*app.IdentityAddRequest{}
	for _, v := range ids {
		c, err := s.Next().Connection().Get(ctx, app.ConnectionGetRequest_builder{
			Ref: app.ConnectionRef_builder{
				At: app.ConnectionRefByAt_builder{
					Tenant: app.TenantRef_builder{Id: tenant}.Build(),
					Name:   z.Ptr(v.GetProvider()),
				}.Build(),
			}.Build(),
			Select: app.ConnectionSelect_builder{Issuer: z.Ptr(true), ClientId: z.Ptr(true), SubjectClaim: z.Ptr(true)}.Build(),
		}.Build())
		if status.Code(err) == codes.NotFound {
			// An account at a connection their tenant no longer has.
			continue
		}
		if err != nil {
			return nil, err
		}

		for _, m := range t.Connections {
			if !sameAccounts(c, m) {
				continue
			}
			if slices.ContainsFunc(out, func(r *app.IdentityAddRequest) bool { return r.GetProvider() == m.GetName() }) {
				// One account a provider: the first found.
				continue
			}
			out = append(out, app.IdentityAddRequest_builder{Provider: m.GetName(), Subject: v.GetSubject()}.Build())
		}
	}

	return out, nil
}

// sameAccounts is whether an account at `c` is one at `m`: the same issuer,
// the same claim, and the same client unless the claim is `oid`.
func sameAccounts(c *app.Connection, m *app.ConnectionAddRequest) bool {
	claim := subjectClaimOf(c.GetSubjectClaim())
	switch {
	case spelt(c.GetIssuer()) != spelt(m.GetIssuer()):
		return false
	case claim != subjectClaimOf(m.GetSubjectClaim()):
		return false
	case claim == claimOid:
		return true
	}

	return c.GetClientId() == m.GetClientId()
}

// write puts the owner on `admin`: their name, their address written proved,
// and their accounts.
func (o *owned) write(ctx context.Context, at app.Server, admin []byte) error {
	ref := app.HolderRef_builder{Id: admin}.Build()
	if o.name != "" {
		h, err := at.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: ref, Select: app.HolderSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return err
		}
		if _, err := at.Holder().Patch(ctx, app.HolderPatchRequest_builder{
			Ref: ref, Name: z.Ptr(o.name), DateUpdated: h.GetDateUpdated(),
		}.Build()); err != nil {
			return err
		}
	}

	if o.address != "" {
		e, err := at.Email().Add(ctx, app.EmailAddRequest_builder{Holder: ref, Address: o.address}.Build())
		if err != nil {
			return err
		}
		// Through `Patch`, as `Confirm` stamps one: `date_verified` is
		// `stamped:` and refused to an `Add`.
		if _, err := at.Email().Patch(ctx, app.EmailPatchRequest_builder{
			Ref:          app.EmailRef_builder{Id: e.GetId()}.Build(),
			DateVerified: timestamppb.Now(),
			DateUpdated:  e.GetDateUpdated(),
		}.Build()); err != nil {
			return err
		}
	}

	for _, v := range o.identities {
		v = proto.Clone(v).(*app.IdentityAddRequest)
		v.SetHolder(ref)
		if _, err := at.Identity().Add(ctx, v); err != nil {
			return err
		}
	}

	return nil
}

// listAll reads every page `list` answers, handing each row to `each`.
func listAll[T any](list func(after string) ([]T, string, error), each func(T)) error {
	after := ""
	for {
		vs, next, err := list(after)
		if err != nil {
			return err
		}
		for _, v := range vs {
			each(v)
		}
		if next == "" {
			return nil
		}
		after = next
	}
}

// TemplatesMeant refuses templates that cannot be meant, each naming the key
// under `key` (`tenant.templates`), by the rules this package holds a row they
// write to: a template called something that is no alias; a host with no
// `{alias}`, with two, or that is no host name with an alias in its place; two
// hosts alike; a connection whose name, issuer, client, claim or secret
// reference is refused, or two of one name; settings that are refused.
//
// What it cannot ask is the apps' (`cmd`, and `cli`, which reads their
// documents).
func TemplatesMeant(key string, ts map[string]Template) error {
	names := slices.Sorted(func(yield func(string) bool) {
		for k := range ts {
			if !yield(k) {
				return
			}
		}
	})
	for _, name := range names {
		at := key + "." + name
		if err := named("", name); err != nil {
			return fmt.Errorf("%s: a template is called as a tenant is, and %s is no alias: %s", at, quote.Sent(name), whyOf(err))
		}
		if err := ts[name].meant(at); err != nil {
			return err
		}
	}

	return nil
}

func (t Template) meant(at string) error {
	for i, h := range t.Hosts {
		key := fmt.Sprintf("%s.hosts[%d]", at, i)
		switch strings.Count(h, AliasIn) {
		case 0:
			return fmt.Errorf("%s: %s holds no %s, so every tenant made from it would be served at one name, and only the first could be", key, quote.Sent(h), AliasIn)
		case 1:
		default:
			return fmt.Errorf("%s: %s holds %s more than once; a tenant's alias is in its name once", key, quote.Sent(h), AliasIn)
		}
		if err := hostnamed("name", strings.Replace(h, AliasIn, "alias", 1)); err != nil {
			return fmt.Errorf("%s: %s with an alias in place of %s is no host name: %s", key, quote.Sent(h), AliasIn, whyOf(err))
		}
		if j := slices.Index(t.Hosts[:i], h); j >= 0 {
			return fmt.Errorf("%s: %s is hosts[%d] too, and a name is one tenant's", key, quote.Sent(h), j)
		}
	}

	for i, c := range t.Connections {
		key := fmt.Sprintf("%s.connections[%d]", at, i)
		for _, err := range []error{
			named("name", c.GetName()),
			addressed("issuer", c.GetIssuer()),
			called("client_id", c.GetClientId()),
			referencedInAFile("secret_ref", c.GetSecretRef()),
			claimed(c.GetSubjectClaim()),
			mayNameBy("subject_claim", c.GetSubjectClaim(), c.GetIssuer()),
			connected(c.GetIssuer(), c.GetClientId(), c.GetSecretRef(), c.GetScopes()),
		} {
			if err != nil {
				return keyed(key, err)
			}
		}
		if j := slices.IndexFunc(t.Connections[:i], func(o *app.ConnectionAddRequest) bool { return o.GetName() == c.GetName() }); j >= 0 {
			return fmt.Errorf("%s.name: %s is connections[%d]'s too, and a tenant's connections have a name each", key, quote.Sent(c.GetName()), j)
		}
	}

	if t.Config != nil {
		if _, err := configOf(t.Config); err != nil {
			return keyed(at, err)
		}
		if err := mayLinkRecovery(nil, t.Config); err != nil {
			return keyed(at, err)
		}
	}

	return nil
}

// claimed is the half of [Core.maySubject] that is about the value: a claim a
// front door reads as a subject.
func claimed(v string) error {
	switch v {
	case "", claimSub, claimOid:
		return nil
	}

	return pderr.Invalidf("subject_claim", "%s is not a claim a front door reads as a subject; `sub`, or `oid` for Entra", quote.Sent(v))
}

// whyOf is a refusal's words, as a status says them or as the error does.
func whyOf(err error) string {
	if v, ok := status.FromError(err); ok {
		return v.Message()
	}

	return err.Error()
}

// keyed is a refusal of a field, with the field named under `key`: as a
// configuration file names it, `tenant.templates.loft.connections[0].issuer`.
func keyed(key string, err error) error {
	if len(pderr.Violations(err)) > 0 {
		return errors.New(status.Convert(pderr.At(key, err)).Message())
	}

	return fmt.Errorf("%s: %s", key, whyOf(err))
}

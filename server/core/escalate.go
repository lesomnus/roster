package core

import (
	"bytes"
	"context"
	"slices"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/z"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/quote"
)

// Nobody may hand out what they do not hold.
//
// # The hole this closes
//
// Being allowed to call `Binding.Add` was, until this, being allowed
// **everything**:
//
//	Alice may call Binding.Add and nothing else.
//	Alice writes a Role holding Holder.Erase, and binds it to herself.
//	Alice may now erase anybody.
//
// Two RPCs and one round trip, from a permission an administrator would grant
// without hesitating -- "Alice manages who is in what". The permission system
// was a formality that anybody inside it could step over.
//
// # The rule
//
// Kubernetes calls it escalation prevention, and it is one sentence: **what you
// grant must be a subset of what you hold.** It applies to writing a `Role`
// as well as to binding one, because a role nobody may bind is only a delayed
// version of the same move.
//
// # Held through a binding, and not through a team
//
// What counts is what a caller holds **wide** -- through a `Binding`, which is
// the tenant or a site. A role they hold in one team does not let them write a
// tenant-wide binding of it, because that would be widening a scope rather than
// passing on a permission.
//
// Conservative on purpose. The failure it produces is somebody being told they
// cannot grant something they arguably could, which is a conversation. The
// other direction is silent.
//
// # And through a team, which the gate cannot narrow
//
// The paragraph above is about what a caller may **hand out**. What they may
// hand out *with* is the other half, and it was missing: `TeamMembership.Add`
// names a role, and `policy.of` unions the methods of a role somebody holds in
// a team into the set the gate answers from -- deliberately, because the gate
// is outermost and never sees which team a call is about. So attaching a role
// **is** granting its methods, and the same three lines that guard
// `Binding.Add` guard it now.
//
// The scope it is granted at is the team's **site**, which is where a team
// sits; a team with no site answers the tenant. Both are scopes this rule
// already compares, which is why the check fits without inventing a third one.
//
// # What counts as held, and why the direction matters
//
// A binding reaches somebody by naming them or by naming a group they are in,
// and both count in both answers -- [Granted] and [Holding] walk the same rows
// the gate walks.
//
// Missing one is not symmetric. In [Core.mayGrant] it reads what the *caller*
// holds, so a path not walked only refuses a grant they could have made: the
// conversation above. In [Core.mayReach] it reads what the *target* holds and
// allows the write when that is nothing, so a path not walked is an
// administrator who reads as holding nothing and can be reset by anybody. That
// was true of a group binding until it was written down here.
//
// # At one app
//
// A method is a name, and two apps may both serve one. So what is held is
// held at an app -- the one the role names (`Role.app`), and none is roster's
// own -- and the rule is asked there: a method is covered only by what the
// caller holds at that app. What somebody holds at roster hands out nothing at
// an app, and the other way round. Read as one list of names, somebody holding
// all of one app handed out a role of another's naming the same methods, and
// whoever held them anywhere handed them out everywhere they were read.
//
// [Core.mayReach] is not: what keeps an account is roster's, and it compares
// what the two hold at roster alone.
//
// # And for one app
//
// A role of roster's bound for an app (`Binding.app`) is held for that app:
// roster's verbs over its rows and nothing else (`forapp.go`). So what is
// held across the tenant is handed out across it or for any app, and what is
// held for one app is handed out **for that app**, and no wider: an app's
// first administrator makes a second, and makes nobody anything at another
// app or across the tenant. Taking away is the mirror.
//
// # Where it is applied, and the one place it is not
//
// Every write that changes what the gate will answer for somebody:
// `Role.Add` and `Role.Patch`, `Binding.Add`, `TeamMembership.Add`,
// `TeamMembership.Patch` and `TeamMembership.Promote`, `GroupMembership.Add`, and `ApiKey.Add` and
// `ApiKey.Patch`. The last two of those name no role and hand over as much as
// one, which is what took three goes to see; see D40. `Role.Widen` is on the
// wire and is not in that list because it is not a write of its own: it is a
// `Role.Patch` this layer makes, and meets the rule there (`widen.go`).
//
// Taking away is not a grant, and the writes that do it are not held to this.
// They are held to its mirror -- nobody takes away what they could not have
// given, [Core.mayTakeAway] -- because what somebody holds is also what keeps
// them out of [Core.mayReach]: stripped below the caller, an administrator is
// somebody the caller may become. `Role.Narrow` (`narrow.go`), and an erased
// binding, role, group, or place in a group or a team, and a manager of a
// team stood down (`takeaway.go`).
// Suspending somebody takes no row away and is not (D26).
//
// The `Patch`es are checked **here as well**, and that is worth being exact
// about because this paragraph was wrong twice.
//
// `/Patch` and `/Apply` are not on the wire: no port serves a general write,
// whatever a configuration says (`closed`, `cmd/serve.go`). That is not the
// same as being guarded: the transport is one road and the layer is what every
// other one goes through -- the servers' own writes, and an RPC that composes
// writes. A role that can grow methods after it was written is a role whose
// first version says nothing.
//
// `Apply` is the one standing on the transport alone. It carries a patch
// document rather than named fields, so refusing it here means reading the
// document to find out what it sets, which is work nothing has needed -- and
// it was the reason the setting that opened general writes is gone rather than
// guarded entity by entity: with it on, `RoleService/Apply` wrote a caller's
// own role to everything (#278).

// Granted is every pattern somebody holds through a binding, and therefore may
// pass on.
//
// Patterns rather than methods, so "everything" is a value in this list rather
// than a second return beside it. It briefly was one, while the widest grant
// was a boolean on the row; `frame.Covers` made the boolean unnecessary and
// says four useful things between one method and all of them besides.
type Granted func(ctx context.Context, who pdid.Id) ([]Grant, error)

// Joining is what somebody takes on by being put into a group.
//
// A group is a subject of a binding exactly as a person is -- that is what a
// group is for, and `cmd/policy.go` counts a binding that names one as held by
// everybody in it. So putting somebody into a group hands them every binding
// that names it, and the person doing the putting is handing out something.
//
// A separate answer from [Granted] rather than the same one asked about a
// group, because the two questions are asked of different things: `Granted`
// takes a holder and this takes a group, and a binding names one or the other.
// One function taking either would be a function whose caller has to say which
// kind of identifier it just handed over, which is the thing an identifier
// already says and a signature should not have to repeat.
type Joining func(ctx context.Context, group pdid.Id) ([]Grant, error)

// Holding is everything somebody holds, by any path -- which is a different
// question from [Granted] and has to be answered separately.
//
// `Granted` is *what may be passed on*, and it is bindings only on purpose: a
// role held in one team is not a role to bind across the tenant, because that
// would widen a scope rather than pass a permission on. Missing a path there
// only refuses a grant somebody could have made, which is the conversation
// `escalate.go` says it is willing to have.
//
// [Core.mayReach] asks the opposite question -- *what does this person hold,
// so that I know whether writing their credential makes me them* -- and there
// a missing path **allows**. An administrator provisioned through a team read
// as holding nothing, and anybody who could reset a password could become
// them. The same silence a group binding left, one edge along.
//
// So this is `policy.of` expressed as grants: bindings written to them,
// bindings written to a group they are in, the roles they hold in a team or
// in a group, and what an appointment on a team gives ([TeamManaging]). The
// last three are reported at [pdid.Nil] -- the whole tenant --
// because that is what the gate will actually let them call: it is outermost
// and cannot know which team or group a call is about, and the only things that
// narrow such a role back down are `core.mayChangeTeam` and
// `core.mayChangeGroup`, which guard the membership writes and nothing else.
type Holding func(ctx context.Context, who pdid.Id) ([]Grant, error)

// Grant is a set of patterns, where they are held, and at which app.
//
// `Site` is `pdid.Nil` for a binding made across the tenant, and otherwise the
// site it was made in. Keeping the two together is the whole of what lets a
// site administrator delegate inside their own site without being able to
// delegate outside it -- flattened into one list, the two are the same strings
// and the wider one wins.
//
// `App` is the app the role names the methods of (`Role.app`), and `pdid.Nil`
// is roster's own. Kept beside them for the same reason one level up: a
// method's name is no app's, and two apps may both serve one. Flattened, a
// role of Foo's naming `/x.Svc/Do` was held at Bar as well, and whoever held
// it at either handed it out at both.
//
// `For` is what a grant of roster's is for: the app a binding of a role of
// roster's names (`Binding.app`), whose rows alone it reaches, and `pdid.Nil`
// for the tenant's whole. Its `Methods` are then what it counts for, the
// verbs that reach an app's rows ([HeldForAnApp]).
type Grant struct {
	Methods []string
	Site    pdid.Id
	App     pdid.Id
	For     pdid.Id
}

// mayGrant refuses a caller handing out a method they do not hold.
//
// A request with no frame is the deployment's own work through an unwalled
// server: `init`, the key command, a migration. There is nobody to refuse, and
// that door is a line of wiring a reader can find rather than a privilege
// anybody holds.
// `at` is the scope being written to: `pdid.Nil` for the whole tenant, and
// otherwise the site. What somebody holds tenant-wide they may hand out
// anywhere; what they hold in a site they may hand out **in that site**.
//
// That asymmetry is the rule rather than a special case. Narrowing a permission
// is free and widening one is what needs permission, so a grant made in Seoul
// covers a grant being made in Seoul and covers nothing wider.
//
// `of` is the app the methods are handed out at: the role's (`Role.app`), and
// `pdid.Nil` for roster's own. Only what the caller holds at that app counts.
// What somebody holds at roster hands out nothing at an app, and the other way
// round: a method is a name, and the same name at two apps is two grants.
//
// `to` is what a grant of roster's is being handed out for: an app
// (`Binding.app`), or `pdid.Nil` for the tenant's whole. What the caller
// holds across the tenant covers either; what they hold for one app covers
// that app alone.
func (s Core) mayGrant(ctx context.Context, field string, methods []string, at, of, to pdid.Id) error {
	f, ok := frame.From(ctx)
	if !ok {
		return nil
	}
	if len(methods) == 0 {
		return nil
	}
	if s.rules.Granted == nil {
		return status.Error(codes.PermissionDenied,
			"this server cannot say what you hold, so it will not let you grant anything")
	}

	held, err := s.rules.Granted(ctx, f.Actor)
	if err != nil {
		return err
	}

	reaches := reachingAt(held, at, of, to)
	for _, m := range methods {
		// One of theirs has to cover it **on its own**. Asking whether the
		// union covers it would let somebody holding every service of a package
		// hand out the package -- true today and wrong the moment a service is
		// added, which is the widening this exists to refuse. See
		// `frame.Covers`.
		if !slices.ContainsFunc(reaches, func(v string) bool { return frame.Covers(v, m) }) {
			return status.Errorf(codes.PermissionDenied,
				"%s: you do not hold %s %s, so you may not grant it", field, quote.Sent(m), s.whereHeld(ctx, of, to))
		}
	}

	return nil
}

// reachingAt is what of somebody's grants reaches the scope `at` at the app
// `of`: every one made across the tenant, which reaches everywhere, and every
// one made in that site, which reaches that site alone -- of the roles of that
// app, and of no other's. And for `to`: a grant held for the tenant's whole
// reaches what is for any app, and one held for an app reaches that app's
// alone.
func reachingAt(held []Grant, at, of, to pdid.Id) []string {
	var reaches []string
	for _, g := range held {
		if g.App != of || (g.For != pdid.Nil && g.For != to) {
			continue
		}
		if g.Site == pdid.Nil || g.Site == at {
			reaches = append(reaches, g.Methods...)
		}
	}

	return reaches
}

// whereHeld is where a refusal of the hold rule says the method is not held:
// `here` at roster, as it always said, at an app by the holder it is answered
// as, `at @acme/loft`, and for one, `for @acme/loft`.
//
// Read through this stack, as the caller reads the holder; one they cannot see
// is named by its identifier, which is what they wrote or what the role says.
func (s Core) whereHeld(ctx context.Context, of, to pdid.Id) string {
	switch {
	case of != pdid.Nil:
		return "at " + s.appNamed(ctx, of)
	case to != pdid.Nil:
		return "for " + s.appNamed(ctx, to)
	}

	return "here"
}

// appNamed is how a refusal names an app: `@tenant/alias`, the holder it is
// answered as, and its identifier where the caller cannot read that holder.
func (s Core) appNamed(ctx context.Context, of pdid.Id) string {
	v, err := s.Next().Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Id: of.Bytes()}.Build(),
		Select: app.HolderSelect_builder{
			Alias:  z.Ptr(true),
			Tenant: app.TenantSelect_builder{Alias: z.Ptr(true)}.Build(),
		}.Build(),
	}.Build())
	if err != nil || v.GetAlias() == "" || v.GetTenant().GetAlias() == "" {
		return of.String()
	}

	return "@" + v.GetTenant().GetAlias() + "/" + v.GetAlias()
}

// mayJoin refuses putting somebody into a group that holds more than the
// caller does.
//
// # It is the same act as binding, one service along
//
// `Binding.Add` asks [Core.mayGrant] because writing a binding hands out its
// role's methods. A binding to a **group** is handed out to everybody in that
// group -- which is what a group is -- so the membership is the other half of
// the same write, and it was asked nothing.
//
// What that cost is the shape `escalate.go` opens with, for the third time:
//
//	Alice may call GroupMembership.Add and nothing else.
//	Alice puts herself in the group the deployment binds its admin role to.
//	Alice may now erase anybody.
//
// Two RPCs, from "Alice manages who is in what group" -- which is a permission
// an administrator grants without hesitating, and is the same sentence that
// made `Binding.Add` and `TeamMembership.Add` dangerous.
//
// # Every binding, each at its own scope
//
// A group may be bound more than once, and the bindings need not agree about
// where: one across the tenant, one in a site. Each is checked at the scope it
// was made in, which is what keeps a site administrator able to add somebody to
// a group bound inside their own site and unable to add them to one bound
// across the tenant.
//
// # And removing somebody is not this
//
// Taking a permission away is a denial of service rather than an escalation,
// which is where D26 left `Disable` and for the same reason: somebody who can
// remove an administrator from a group cannot become them.
func (s Core) mayJoin(ctx context.Context, ref *app.GroupRef) error {
	if _, ok := frame.From(ctx); !ok {
		// The deployment's own work through an unwalled server, as everywhere
		// else in this file: `init` puts the first operator in a group before
		// there is anybody to refuse.
		return nil
	}
	if ref == nil {
		// A membership of no group hands out nothing. The generated Add
		// refuses it for its own reasons.
		return nil
	}
	if s.rules.Joining == nil {
		return status.Error(codes.PermissionDenied,
			"this server cannot say what a group holds, so it will not put anybody into one")
	}

	k, err := s.groupOf(ctx, ref)
	if err != nil {
		return err
	}

	vs, err := s.rules.Joining(ctx, k)
	if err != nil {
		return err
	}

	for _, v := range vs {
		if err := s.mayGrant(ctx, "group", v.Methods, v.Site, v.App, v.For); err != nil {
			return err
		}
	}

	return nil
}

// mayWriteAWayIn refuses somebody adding a way to sign in to an account that
// holds more than theirs.
//
// # It is [Core.mayReach], said about the other half of a sign-in
//
// That rule guards the **secret**: you may write somebody's credential only if
// their permissions are a subset of yours, because resetting a password is a
// way to become them. A way in is the other half of the same act, and it is the
// half nothing was asking about:
//
//	Alice may call Identity.Add and Email.Add, and nothing else.
//	Alice links her own GitHub account to the administrator's row.
//	Alice signs in with GitHub and is served as the administrator.
//
// Two RPCs, no password guessed, no method she did not already hold -- from
// "Alice keeps people's contact details up to date". The mailbox is the same
// move one door along: an `Email` of hers on his row, then `Vouch.Link` at that
// address, then a link she reads.
//
// `vouch.Enrol` has said this for as long as it has existed -- *adding a way in
// for somebody is not quite writing their credential, and it is close enough:
// an operator who could enrol a factor on an administrator's account would hold
// one of the two things that person signs in with*. It was written about a
// second factor and is true of a first.
//
// # Adding your own is not this
//
// [Core.mayReach] passes when the target is the caller, which is what keeps a
// person able to link their own account and add their own address. The rule is
// about writing one onto **somebody else**.
func (s Core) mayWriteAWayIn(ctx context.Context, field string, ref *app.HolderRef) error {
	if ref == nil {
		return nil
	}

	k, err := s.holderOf(ctx, ref)
	if err != nil {
		return err
	}

	return s.mayReach(ctx, field, k)
}

// holderOf is the identifier a `HolderRef` names. Through `Next()`, so a caller
// who cannot see the person cannot write a way into their account either.
//
// # Read, even when it was an identifier
//
// It took an identifier at its word and read only an alias or an address. But
// what is asked next is the reach rule, which answers in the words that say
// what the person holds -- and asked of an identifier nobody had read, it said
// so of **another tenant's** person, where somebody who is nobody is
// `NotFound`: whether an identifier is anybody's, and what they may call, to
// a caller the wall shows neither (#274). So the person is read as the caller
// reads them first, and one they cannot see is nobody, whoever they are.
//
// A call with no frame has no wall to be read through and is asked nothing by
// the rules this feeds, so its identifier is still its word: what refuses one
// that names no person there is the write, where the row it hangs off is
// resolved (`TestAnIdentifierNamesOnlyItsOwnKind`).
func (s Core) holderOf(ctx context.Context, ref *app.HolderRef) (pdid.Id, error) {
	if b := ref.GetId(); len(b) > 0 {
		if _, framed := frame.From(ctx); !framed {
			return sentId(b)
		}
	}

	v, err := s.Next().Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref:    ref,
		Select: app.HolderSelect_builder{}.Build(),
	}.Build())
	if err != nil {
		return pdid.Nil, err
	}

	return pdid.From(v.GetId())
}

// sentId is the identifier a caller sent in a reference, read where it is
// used as it is, without a read of the row it names.
//
// One that does not read is the caller's mistake and is said as one, in the
// words a generated read says it in: as the error [pdid.From] returns, which
// carries no status, it was answered `Unknown`, a server's fault to every
// monitor and every page.
func sentId(b []byte) (pdid.Id, error) {
	if len(b) != len(pdid.Nil) {
		return pdid.Nil, pderr.Invalidf("id", "got %d bytes, want %d", len(b), len(pdid.Nil))
	}

	k, err := pdid.From(b)
	if err != nil {
		return pdid.Nil, pderr.Invalidf("id", "%s", err)
	}

	return k, nil
}

// groupOf is the identifier a `GroupRef` names, read when it named something
// else -- the same shape as [Core.teamOf], and read through `Next()` so that a
// caller who cannot see the group cannot join it either.
func (s Core) groupOf(ctx context.Context, ref *app.GroupRef) (pdid.Id, error) {
	if b := ref.GetId(); len(b) > 0 {
		return sentId(b)
	}

	v, err := s.Next().Group().Get(ctx, app.GroupGetRequest_builder{Ref: ref}.Build())
	if err != nil {
		return pdid.Nil, err
	}

	return pdid.From(v.GetId())
}

// bindableIn refuses a binding that would put a role somewhere it does not
// belong.
//
// # The rule the schema states and nothing enforced
//
// `Role.site` is where a role may be **bound**, and `role.proto` says what it
// is for: *a role in a site may only be bound in that site -- Kubernetes' rule,
// and it is the whole of what keeps somebody who administers one site from
// writing a rule that lands outside it.* It was written down and never
// checked.
//
// What that cost, found by writing it: somebody bound to a Seoul role, in
// Seoul, could bind that same role to themselves with **no site**. The second
// axis then answered "every site" for them and they held the tenant. Two RPCs,
// no method they did not already hold, and nothing refused or logged.
//
// # Why it is not the tenant check
//
// `tenantsAgree` already runs over the same four references and passes: every
// row here belongs to one tenant, which is exactly the case this is about. The
// tenant is the wall and the site is the axis inside it, and agreeing about one
// says nothing about the other.
//
// # A role with no site
//
// Bindable anywhere in its tenant -- it is this schema's `ClusterRole`, and
// writing one is the tenant operator's to do. That asymmetry is the rule, not a
// gap in it: narrowing is free and widening is what needs permission.
func (s Core) bindableIn(ctx context.Context, role *app.RoleRef, at *app.SiteRef) error {
	if role == nil {
		return nil
	}

	v, err := s.Next().Role().Get(ctx, app.RoleGetRequest_builder{
		Ref:    role,
		Select: app.RoleSelect_builder{Site: app.SiteSelect_builder{}.Build()}.Build(),
	}.Build())
	if err != nil {
		return err
	}

	where := v.GetSite().GetId()
	if len(where) == 0 {
		return nil
	}

	if at == nil {
		return status.Error(codes.PermissionDenied,
			"site: this role belongs to a site, so it may only be bound in that site -- and this binding names none, which is the whole tenant")
	}

	to, err := s.siteOf(ctx, at)
	if err != nil {
		return err
	}

	k, err := pdid.From(where)
	if err != nil {
		return err
	}
	if k != to {
		return status.Error(codes.PermissionDenied,
			"site: this role belongs to another site, and a role is bound only where it belongs")
	}

	return nil
}

// siteOf is which site a reference names, read through this stack.
func (s Core) siteOf(ctx context.Context, ref *app.SiteRef) (pdid.Id, error) {
	if ref == nil {
		return pdid.Nil, nil
	}

	v, err := s.Next().Site().Get(ctx, app.SiteGetRequest_builder{Ref: ref}.Build())
	if err != nil {
		return pdid.Nil, err
	}

	return pdid.From(v.GetId())
}

// siteOfRole is where a role belongs, and the app it names the methods of
// ([pdid.Nil] for roster's), read off the row.
//
// Separate from [Core.siteOf] because a patch names the role and not the site:
// `Role.site` and `Role.app` are immutable, so the request has no say in
// them, and asking the request would be asking the caller which rules to hold
// them to.
func (s Core) siteOfRole(ctx context.Context, ref *app.RoleRef) (site, of pdid.Id, err error) {
	if ref == nil {
		return pdid.Nil, pdid.Nil, nil
	}

	v, err := s.Next().Role().Get(ctx, app.RoleGetRequest_builder{
		Ref:    ref,
		Select: app.RoleSelect_builder{Site: app.SiteSelect_builder{}.Build(), App: app.HolderSelect_builder{}.Build()}.Build(),
	}.Build())
	if err != nil {
		return pdid.Nil, pdid.Nil, err
	}

	if site, err = idOr(v.GetSite().GetId()); err != nil {
		return pdid.Nil, pdid.Nil, err
	}
	if of, err = idOr(v.GetApp().GetId()); err != nil {
		return pdid.Nil, pdid.Nil, err
	}

	return site, of, nil
}

// siteOfTeam is the site a team is in, which is the scope a role attached
// there is granted at.
//
// A team is inside a site and a site is inside the tenant, so a role attached
// in a team is a grant made in that site: [Core.mayGrant] then counts the
// caller's tenant-wide grants and the ones made in that same site, and nothing
// from a site next door. A team with no site is the tenant's own, and answers
// [pdid.Nil] -- which `mayGrant` reads as the widest scope, so only a
// tenant-wide grant of the caller's covers it.
func (s Core) siteOfTeam(ctx context.Context, ref *app.TeamRef) (pdid.Id, error) {
	if ref == nil {
		return pdid.Nil, nil
	}

	v, err := s.Next().Team().Get(ctx, app.TeamGetRequest_builder{
		Ref:    ref,
		Select: app.TeamSelect_builder{Site: app.SiteSelect_builder{}.Build()}.Build(),
	}.Build())
	if err != nil {
		return pdid.Nil, err
	}

	if b := v.GetSite().GetId(); len(b) > 0 {
		return pdid.From(b)
	}

	return pdid.Nil, nil
}

// methodsOf is what a role allows, read through this stack so that a caller who
// cannot see the role cannot bind it either.
//
// What comes back are patterns, and the widest role in a deployment is one of
// them rather than an empty column beside a flag. That is the whole gain: a
// caller checking `methods` cannot find nothing to refuse and hand out
// everything, because "everything" is in the list it is checking.
//
// And the app it names them of (`Role.app`), [pdid.Nil] for roster's: what it
// allows is allowed there and nowhere else, which is where handing it out is
// asked.
func (s Core) methodsOf(ctx context.Context, ref *app.RoleRef) ([]string, pdid.Id, error) {
	if ref == nil {
		return nil, pdid.Nil, nil
	}

	v, err := s.Next().Role().Get(ctx, app.RoleGetRequest_builder{
		Ref:    ref,
		Select: app.RoleSelect_builder{Methods: z.Ptr(true), App: app.HolderSelect_builder{}.Build()}.Build(),
	}.Build())
	if err != nil {
		return nil, pdid.Nil, err
	}

	of, err := idOr(v.GetApp().GetId())
	if err != nil {
		return nil, pdid.Nil, err
	}

	return v.GetMethods(), of, nil
}

// mayReach refuses somebody writing a credential for a person who holds more
// than they do.
//
// # Why it is here and not obvious
//
// Resetting a password is a way to **become** somebody. So an operator who may
// reset anybody in their tenant effectively holds every permission in it --
// two operations, and it is exactly the shape [Core.mayGrant] exists to close,
// arriving through a door nobody had put a lock on because the door did not
// exist yet.
//
// It went in **before** the surface did, which is the order the twelve
// subjects (docs/roadmap.md) insisted on and the only pair in that list where
// the order is a correctness question rather than a convenience.
//
// # The rule, and the one it is not
//
// **You may only write the credential of somebody whose permissions are a
// subset of yours.** Not *whose permissions you may grant* -- the same
// comparison, in the other direction: [Core.mayGrant] asks whether the caller
// covers what they are handing out, and this asks whether they cover what the
// person they are becoming already holds.
//
// It is conservative on purpose, for `mayGrant`'s stated reason: the failure it
// produces is somebody being told they may not, which is a conversation, and
// the other direction is silent.
//
// # The alternative, named because it is defensible
//
// Accept it, and say plainly that a tenant operator is a tenant administrator.
// That is honest and it is what most deployments would find true anyway -- and
// it makes "operator" a smaller word than the permission it carries, which is
// the thing that gets forgotten when somebody hands the role out.
//
// # Whose side is read how
//
// The two sides of the comparison are not read by one function, because being
// wrong about each costs the opposite thing.
//
// The **target** is read by [Holding]: everything, by any path, a role on a
// team or in a group counted across the tenant. Counting more there refuses
// more, and missing a path allowed -- an administrator provisioned through a
// team read as holding nothing.
//
// The **caller** is read by [Granted]: bindings, each where it was made, which
// is what `mayGrant` reads for what somebody may pass on. It was `Holding`
// too, and there counting more **allows**. A site's administrator, refused
// the tenant administrator's password, put themselves on a team of their own
// site carrying their own role -- which they may, holding it there -- and was
// then counted as holding it across the tenant: the password was theirs to
// write, and the tenant with it (#274). Somebody only ever given a role on a
// team reached it in one call.
//
// A role held on a team is not a role to wield across the tenant, for the
// reason it is not one to bind across it. What this costs is somebody whose
// whole standing is a team's being told they may not write a way in for
// anybody who holds something -- which is a conversation, and a binding ends
// it.
//
// # Of roster's roles
//
// What the two hold is compared at roster, and a role of an app's makes
// nobody wider and nobody narrower. An account's ways in are roster's, and
// counted app by app, everybody who held any role of an app's was wider than
// a tenant's administrator who holds nothing there -- so nobody could reset
// the password of somebody who merely uses an app. What follows is said where
// the rule is told: whoever may write a way into an account may act as that
// person at an app. What is roster's still counts wherever it is held, so an
// app's own holder is wider than a caller who does not hold its role at
// roster.
//
// And a verb held for one app is roster's, held for that app: an app's
// administrator is wider than somebody who holds no such verb, and no wider
// than somebody who holds it across the tenant, or for that app.
//
// # What is not covered
//
// Suspending somebody (D26) is a denial of service rather than an escalation,
// and is not here. Somebody who may `Disable` an administrator cannot become
// them; they can only stop them. That is a real gap and it is a different one.
func (s Core) mayReach(ctx context.Context, field string, target pdid.Id) error {
	f, ok := frame.From(ctx)
	if !ok {
		// The deployment's own work through an unwalled server -- `init`, a
		// migration, the sandbox. There is nobody to refuse, and that door is a
		// line of wiring a reader can find rather than a privilege anybody
		// holds. Same reading as `mayGrant`.
		return nil
	}
	if target == f.Actor {
		// Changing your own credential is not becoming somebody else. Without
		// this, nobody could change their own password unless they held every
		// permission they held, which is true and is a strange way to write it
		// -- and is false the moment the union is computed in a different
		// order.
		return nil
	}
	if s.rules.holding() == nil {
		return status.Error(codes.PermissionDenied,
			"this server cannot say what anybody holds, so it will not let you write their credential")
	}

	theirs, err := s.rules.holding()(ctx, target)
	if err != nil {
		return err
	}
	if len(theirs) == 0 {
		// Somebody with no binding holds nothing, so there is nothing to
		// escalate to. This is the common case and it is worth not paying for
		// the second read.
		return nil
	}

	// What the caller holds is asked the other way round from what the target
	// holds, and by the other function: see "# Whose side is read how".
	if s.rules.Granted == nil {
		return status.Error(codes.PermissionDenied,
			"this server cannot say what you hold, so it will not let you write their credential")
	}
	mine, err := s.rules.Granted(ctx, f.Actor)
	if err != nil {
		return err
	}

	// At roster, of both: see "# Of roster's roles".
	for _, g := range theirs {
		if g.App != pdid.Nil {
			continue
		}
		for _, m := range g.Methods {
			if !holdsAt(mine, g.Site, pdid.Nil, g.For, m) {
				return status.Errorf(codes.PermissionDenied,
					"%s: they hold %s and you do not, so you may not write their credential", field, m)
			}
		}
	}

	return nil
}

// mayReadOf is who reads what ways in somebody has -- their keys, where they
// are signed in, how they sign in: **they do, and whoever holds
// `HolderService/SignsIn` across the tenant.**
//
// # Why it is not the reach rule
//
// It was. A read of somebody's keys asked what a write of one asks -- the
// caller holds everything the person holds ([Core.mayReach]) -- on the
// reasoning that a list of where somebody is signed in is about their
// credentials too. Three things were wrong with that, and the third is what
// found the other two (#274):
//
//   - **It let strangers through.** Somebody who holds nothing is a subset of
//     anybody, so two people with no role between them read each other's.
//   - **It kept the reader out.** An auditor holds the reads and nothing else,
//     which is less than an administrator holds, and so could not read an
//     administrator's.
//   - **It was asked only where a request said whose.** A list that named
//     nobody was asked nothing, and answered every key of the tenant.
//
// A read hands nothing out, so there is nothing to compare. What is asked is
// whether this is the caller's own, or the caller is somebody told to read
// how everybody signs in.
//
// # Why that is `SignsIn`, and not the read itself
//
// Because the read itself is what somebody is given to see **their own**. A
// tenant that lets its people mint and end their own keys binds them
// `ApiKey.List`, across the tenant, all of them -- and if holding that were
// being told to read everybody's, each would read every key there is, the
// administrator's among them. There has to be a second thing to hold, and
// there is one already: `HolderService/SignsIn` takes a person and answers how
// they sign in, their keys by name with it. It is the same fact about the same
// person, so it is one permission, and whoever holds it reads a key's row as
// they read that answer.
//
// Across the tenant, as every verb on a person's row is: held in a site or on
// a team it is not being told about everybody ([Core.acrossTheTenant]).
//
// Ending a key is still a write, and still [Core.mayReach].
//
// `whose` is [pdid.Nil] for what is nobody's, which is asked nothing.
func (s Core) mayReadOf(ctx context.Context, field string, whose pdid.Id) error {
	mine, err := s.onlyMine(ctx)
	if err != nil || mine == nil || whose == pdid.Nil {
		return err
	}
	if bytes.Equal(mine.GetId(), whose.Bytes()) {
		return nil
	}

	return status.Errorf(codes.PermissionDenied,
		"%s: that is somebody else's, and how somebody else signs in is read by whoever holds %s across the tenant",
		field, app.HolderService_SignsIn_FullMethodName)
}

// onlyMine is the caller, where what they may read of anybody's ways in is
// their own and no more; and nil where it is everybody's -- they hold
// `HolderService/SignsIn` across the tenant, or are the deployment.
func (s Core) onlyMine(ctx context.Context) (*app.HolderRef, error) {
	if s.deployment(ctx) {
		return nil, nil
	}
	f, _ := frame.From(ctx)
	if s.rules.Everywhere == nil {
		return nil, status.Error(codes.PermissionDenied,
			"this server cannot say what you hold across the tenant, so it will not show you anybody's")
	}

	held, err := s.rules.Everywhere(ctx, f.Actor, pdid.Nil)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(held, func(m string) bool { return frame.Covers(m, app.HolderService_SignsIn_FullMethodName) }) {
		return nil, nil
	}

	return app.HolderRef_builder{Id: f.Actor.Bytes()}.Build(), nil
}

// mayTakeAWayIn refuses erasing a way into the account of somebody who holds
// more than the caller: an address, a number, an identity.
//
// # Why an erase is asked what a write is
//
// [Core.mayWriteAWayIn] guards the row arriving. The row leaving was asked
// nothing, and it is the same account from the other side: an address erased
// is the mail-borne way back gone, and -- an address being one person's in a
// tenant -- free to be written onto another row, which the erasing caller's own
// is and which no rule refuses. So somebody holding `Email.Erase` and nothing
// else took the administrator's address and put it on their own account
// (#274). A key and a delegation were already erased by whoever reaches their
// holder (`coreApiKey.reaches`); this is that, for the ways in that had no
// layer over their erase.
//
// It passes for the caller's own, as [Core.mayReach] does: somebody removes
// their own address whatever they hold. Being let call the method at all is
// the gate's.
//
// # What it is not
//
// Suspending somebody, which stops them and is not held to this (D26):
// somebody on call suspends an account wider than they are, and that is the
// way a way in somebody else has taken over is cut.
//
// `holder` is the row's own, read through the wall by the caller; empty is a
// row that names nobody, and nothing to compare.
func (s Core) mayTakeAWayIn(ctx context.Context, field string, holder []byte) error {
	if len(holder) == 0 {
		return nil
	}

	k, err := pdid.From(holder)
	if err != nil {
		return err
	}

	return s.mayReach(ctx, field, k)
}

// holdsAt is whether one of `mine` covers `m` where `at` is held, at the app
// `of`.
//
// A grant made across the tenant reaches everywhere and one made in a site
// reaches that site, which is `mayGrant`'s asymmetry unchanged -- and one of
// them has to cover it **on its own**, for `mayGrant`'s reason: asking whether
// the union covers it would let somebody holding every service of a package
// stand in for the package, which is true today and wrong the moment a service
// is added. And it is one of that app's: a method held at roster is not held
// at an app, whatever it is called. And held for what `to` is for: across the
// tenant, or for that app.
func holdsAt(mine []Grant, at, of, to pdid.Id, m string) bool {
	for _, h := range mine {
		if h.App != of || (h.For != pdid.Nil && h.For != to) {
			continue
		}
		if h.Site != pdid.Nil && h.Site != at {
			continue
		}
		if slices.ContainsFunc(h.Methods, func(v string) bool { return frame.Covers(v, m) }) {
			return true
		}
	}

	return false
}

// Package me answers what a caller is, in one round trip.
//
// # Why the join is roster's and not a page's
//
// Every part of the answer is readable on its own. What is not is the
// **union**: which RPCs somebody effectively holds is bindings, plus the groups
// carrying bindings, plus a role held in a team, and an app that added those up
// from the parts would be a second implementation of `gate.Policy` -- one that
// decides what to show, drifting from the one that decides what is allowed.
//
// So this asks the same function the gate asks, and the two cannot disagree.
//
// # It reads unwalled, and that is not a hole
//
// The rows it returns are the caller's own, selected by the frame's actor. A
// read through the wall would answer the same thing for a person and would
// still need the unwalled path for the union, since working out what somebody
// may do cannot itself require permission.
//
// What keeps it honest is that there is **nothing to ask for**: `MeGetRequest`
// is empty. It cannot be pointed at somebody else, so there is no narrowing for
// the wall to do that the absence of a subject has not already done.
package me

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"uuid"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"

	"github.com/protobuf-orm/ent/dialect"
	"github.com/protobuf-orm/protoc-gen-orm-ent/runtime/enttx"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/apikey"
	"github.com/lesomnus/roster/internal/ent/connection"
	"github.com/lesomnus/roster/internal/ent/credential"
	"github.com/lesomnus/roster/internal/ent/email"
	"github.com/lesomnus/roster/internal/ent/group"
	"github.com/lesomnus/roster/internal/ent/groupexposure"
	"github.com/lesomnus/roster/internal/ent/groupmembership"
	"github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/ent/identity"
	"github.com/lesomnus/roster/internal/ent/profileprovider"
	"github.com/lesomnus/roster/internal/ent/role"
	"github.com/lesomnus/roster/internal/ent/team"
	"github.com/lesomnus/roster/internal/ent/teammembership"
	"github.com/lesomnus/roster/internal/ent/tenant"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/vouch"
)

// Held is the union `gate.Policy` enforces, asked here so that what a page
// shows and what the server allows come from one place.
//
// Given rather than computed, for the reason `server/core`'s rules are: `cmd`
// already reads it, and a second implementation of one question is two that
// drift.
//
// The methods are in the order of their spelling. The sites, and the apps a
// binding of roster's that reaches them is for (`Binding.app`), are each said
// once, in the order of their identifiers, which is the order they were made
// in.
type Held func(ctx context.Context, who pdid.Id) (methods []string, sites, apps []pdid.Id, every bool, err error)

// Own is what somebody may call about their own account and nobody else's:
// what the gate lets through for everybody of their tenant, by its
// `self-service` role. Given, as [Held] is.
type Own func(ctx context.Context, tenant pdid.Id) ([]string, error)

type Server struct {
	app.UnimplementedMeServiceServer

	db            *ent.Client
	held          Held
	own           Own
	profiles      app.ProfileProviderServiceServer
	connectedApps bool

	// walled is the stack the writes go through: `SignOutEverywhere` and
	// `Leave`, the waived ones. What a person does beyond those is the
	// entity's verb with their own reference, and not this service's.
	//
	// The reads here go to ent because the missing subject has already narrowed
	// them and there is nothing left for a wall to do. A write is different: the
	// rules that make one safe live in a layer, and going around them would be
	// a button that does what no rule allowed.
	//
	// Nil is a server that answers and does not write, which is what `cmd`
	// hands the admin port and what a caller gets `Unimplemented` from.
	walled app.Server

	// forgetAfter is the deployment's `holder.forget_after`, for `Leave` to say
	// when somebody who left will be forgotten. Zero is a deployment that
	// forgets nobody on a clock.
	forgetAfter time.Duration
}

func New(db *ent.Client, held Held, opts ...Option) *Server {
	s := &Server{db: db, held: held}
	for _, opt := range opts {
		opt(s)
	}

	return s
}

// Option is how a deployment says what this service may do.
type Option func(*Server)

// WithConnectedApps advertises the integration without reading any grants.
func WithConnectedApps(enabled bool) Option {
	return func(s *Server) { s.connectedApps = enabled }
}

// WithWrites gives the service the stack its writes go through.
func WithWrites(v app.Server) Option { return func(s *Server) { s.walled = v } }

// WithProfiles supplies the same resolver used for previews. Get can only
// request the holder identified by the authenticated frame.
func WithProfiles(v app.ProfileProviderServiceServer) Option {
	return func(s *Server) { s.profiles = v }
}

// WithOwn says what somebody may do to their own account, for `Get` to answer
// with. Without it `Get` answers none, which is a plane that has no such role.
func WithOwn(v Own) Option { return func(s *Server) { s.own = v } }

// WithForgetAfter is how long after an erase the deployment forgets somebody,
// which `Leave` tells the person who asked.
func WithForgetAfter(d time.Duration) Option { return func(s *Server) { s.forgetAfter = d } }

// Get answers about the caller, and takes nothing.
func (s *Server) Get(ctx context.Context, _ *app.MeGetRequest) (*app.MeGetResponse, error) {
	f, ok := frame.From(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "who is asking?")
	}
	if f.Actor.Domain() == pd.ApiKeyDomain {
		// A deployment's key is answered as the key itself, and is nobody's
		// row of a tenant until a request names one and the tenant's
		// nominee answers for it. Said as what it is: it was answered the
		// sentence below, written for somebody erased between two lines, to
		// every deployment key there is.
		return nil, status.Error(codes.NotFound,
			"this credential is a deployment's key, and is nobody of a tenant until it names one")
	}

	// What this answers of their row and their tenant's, and nothing else:
	// a holder's row carries the app's `data` and a portrait besides.
	v, err := s.db.Holder.Query().
		Where(holder.IdEQ(f.Actor.Uuid())).
		Select(holder.FieldAlias, holder.FieldName, holder.FieldProfile, holder.FieldProfileProvider, holder.FieldTenantId,
			holder.FieldDateStarted, holder.FieldDateExpired, holder.FieldDateUpdated).
		WithTenant(func(q *ent.TenantQuery) { q.Select(tenant.FieldId, tenant.FieldConfig) }).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			// The credential resolved a moment ago and the row is gone, which
			// is somebody erased between the interceptor and here. Not found is
			// the truthful answer and re-authenticating will not help.
			return nil, status.Error(codes.NotFound, "there is no such person any more")
		}

		return nil, err
	}

	res := app.MeGetResponse_builder{
		ConnectedAppsEnabled: s.connectedApps,
		Id:                   f.Actor.Bytes(),
		Tenant:               f.Tenant.Bytes(),
		Alias:                v.Alias,
		Name:                 called(v.Profile, v.Name),
		DateUpdated:          timestamppb.New(v.DateUpdated),
	}
	if v.DateStarted != nil {
		res.DateStarted = timestamppb.New(*v.DateStarted)
	}
	if v.DateExpired != nil {
		res.DateExpired = timestamppb.New(*v.DateExpired)
	}

	if res.Emails, err = s.emails(ctx, f.Actor); err != nil {
		return nil, err
	}
	if res.Teams, err = s.teams(ctx, f.Actor); err != nil {
		return nil, err
	}
	if res.Groups, err = s.groups(ctx, f.Actor); err != nil {
		return nil, err
	}
	if res.Identities, err = s.identities(ctx, f.Actor); err != nil {
		return nil, err
	}
	if res.Credentials, err = s.credentials(ctx, f.Actor); err != nil {
		return nil, err
	}
	if res.Keys, err = s.keys(ctx, f.Actor); err != nil {
		return nil, err
	}
	if v.Edges.Tenant != nil {
		if s.profiles != nil {
			p := v.Edges.Tenant.Config.GetProfile()
			active := v.ProfileProvider != "" || p.GetDefaultProvider() != "" ||
				len(p.GetEnforced()) > 0 || len(p.GetPersonalTypes()) > 0
			if !active {
				// A shared provider can be selected even if the tenant
				// leaves its default at the built-in profile.
				active, err = s.db.ProfileProvider.Query().Where(
					profileprovider.TenantIdEQ(v.Edges.Tenant.Id),
					profileprovider.DateErasedIsNil(),
					profileprovider.OwnerIdIsNil(),
				).Exist(ctx)
				if err != nil {
					return nil, err
				}
			}
			if active {
				res.EffectiveProfile, err = s.profiles.Resolve(ctx, app.ProfileProviderResolveRequest_builder{
					Holder: app.HolderRef_builder{Id: f.Actor.Bytes()}.Build(),
				}.Build())
				if err != nil {
					return nil, err
				}
				res.Name = res.EffectiveProfile.GetValues().GetDisplayName()
			}
		}
		if res.ProvisionedThrough, err = s.directoryOf(ctx, v.Edges.Tenant.Id, v.Id); err != nil {
			return nil, err
		}
	}

	if s.held != nil {
		ms, sites, apps, every, err := s.held(ctx, f.Actor)
		if err != nil {
			return nil, err
		}

		// Narrowed to what this **credential** may do, not only to what the
		// person may.
		//
		// The field is here so that *what a page shows and what it is allowed
		// to do cannot drift*, and a caller reached through a delegation or an
		// api key can call less than its holder: the row's `methods` are an
		// attenuation the gate applies on every call. Answering with the
		// person's whole union would draw buttons that are refused when
		// pressed -- the drift this exists to prevent, in the other direction.
		//
		// `frame.Whole` allows everything, so somebody signing in the ordinary
		// way sees no difference.
		//
		// As the credential named it ([keys.Named]): a key may end itself
		// whatever its list says, and that is not something it holds.
		grant := keys.Named(f)
		res.Methods = meet(ms, grant)

		// And what is theirs to do to their own account, said apart: it
		// reaches nobody else, and `methods` is what does.
		if s.own != nil {
			theirs, err := s.own(ctx, f.Tenant)
			if err != nil {
				return nil, err
			}
			res.Own = meet(theirs, grant)
		}

		// Each site once, in the order of their identifiers: [Held] says it
		// so, for this and for `HolderService.Reaches`.
		res.EverySite = every
		for _, k := range sites {
			res.Sites = append(res.Sites, k.Bytes())
		}

		// And which apps what of `methods` is held for one app is for: over
		// that app's rows alone (`Binding.app`).
		for _, k := range apps {
			res.Apps = append(res.Apps, k.Bytes())
		}
	}

	return res.Build(), nil
}

// called is what somebody is called now.
//
// A holder carries three things that look like a name
// (`holder_svc.ext.proto`): the alias; `name`, which is set when the row is
// added and which nothing may change; and the profile's display name, which is
// what every write that renames somebody writes -- `HolderService/Update`, a
// tenant's profile setting filling a blank, a directory. This answered the
// second, and a front door fills a token's `name` from here: somebody renamed
// went on being called what they were added as, and somebody added by their
// alias alone was called nothing however their profile was filled since.
//
// So it is the display name where there is one, and what they were added as
// where there is none -- which is how a directory is answered the same
// question (`scim/user.go`).
func called(profile *app.Profile, name string) string {
	if n := profile.GetDisplayName(); n != "" {
		return n
	}

	return name
}

// emails is every address roster holds for them, verified or not: the ones
// somebody proved in the order they were proved, and then the rest in the
// order they were written.
//
// Unverified ones are included rather than filtered: "we have this and nobody
// has confirmed it" is a different fact from not having it, and a page that
// wants to prompt somebody needs the difference.
//
// # Why there is an order
//
// The first proved address here is the one a front door says is theirs --
// `email` in a token (`login/claims.go`) -- and a relying party keys accounts
// on that. No order was asked for, so it was whichever the store returned
// first, which on SQLite is the one that sorts first: proving a second address
// could change the claim under a product that had an account by the first.
//
// *Proved first* is a rule that stays where it was put. Proving another
// address never moves it, and it is the next one proved only once the first is
// erased. Two proved at one instant are in the order of their rows'
// identifiers, which is the order they were written in, so that there is one
// answer. What is read is `date_verified`, and a second proof of an address
// leaves that as it was -- a link confirmed again, a directory vouching at each
// sign-in (`server/core`, `Email.Confirm` and `Email.Attest`) -- so proving
// the first one again does not move it either. An address erased and written
// again is another row, and its proof a new one.
//
// Sorted here rather than by the query, because where a null sorts is the
// database's to say and SQLite and PostgreSQL say opposite things.
func (s *Server) emails(ctx context.Context, who pdid.Id) ([]*app.MeEmail, error) {
	vs, err := s.db.Email.Query().
		Where(email.DateErasedIsNil(), email.HasHolderWith(holder.IdEQ(who.Uuid()))).
		All(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(vs, func(a, b *ent.Email) int {
		switch {
		case a.DateVerified != nil && b.DateVerified != nil:
			if c := a.DateVerified.Compare(*b.DateVerified); c != 0 {
				return c
			}
		case a.DateVerified != nil:
			return -1
		case b.DateVerified != nil:
			return 1
		}

		return bytes.Compare(a.Id[:], b.Id[:])
	})

	out := make([]*app.MeEmail, 0, len(vs))
	for _, v := range vs {
		e := app.MeEmail_builder{Address: v.Address}
		if v.DateVerified != nil {
			e.DateVerified = timestamppb.New(*v.DateVerified)
		}

		out = append(out, e.Build())
	}

	return out, nil
}

// teams is the teams they are in, each with the site it is in, in the order of
// their sites' aliases and then of their own.
//
// The site travels with the team because a team's name is unique within one and
// means nothing without it: a page showing "operators" for somebody in two
// sites would be showing one word for two different groups of people.
//
// And in one order, as `groups` and `emails` are. None was asked for, so each
// reader got the store's -- the order somebody's places were written in, on
// SQLite -- and one that wanted the same answer twice sorted for itself, as a
// front door does for a token. A team of no site comes before the ones that
// have one, and a team's identifier settles what is left.
func (s *Server) teams(ctx context.Context, who pdid.Id) ([]*app.MeTeam, error) {
	vs, err := s.db.TeamMembership.Query().
		Where(
			teammembership.DateErasedIsNil(),
			teammembership.HasHolderWith(holder.IdEQ(who.Uuid())),
			// A team that was erased is no team they are on, as the gate
			// reads it: the membership's row outlives its team.
			teammembership.HasTeamWith(team.DateErasedIsNil()),
		).
		// A role that was erased is no role they hold, as the gate reads it.
		WithRole(func(q *ent.RoleQuery) { q.Where(role.DateErasedIsNil()) }).
		WithTeam(func(q *ent.TeamQuery) { q.WithSite() }).
		All(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]*app.MeTeam, 0, len(vs))
	for _, v := range vs {
		t := v.Edges.Team
		if t == nil {
			continue
		}

		m := app.MeTeam_builder{
			Id:    t.Id[:],
			Alias: t.Alias,
			Name:  t.Name,
		}
		if t.Edges.Site != nil {
			m.Site = t.Edges.Site.Id[:]
			m.SiteAlias = t.Edges.Site.Alias
		}
		if v.Edges.Role != nil {
			m.Role = v.Edges.Role.Alias
		}
		if v.DateAppointed != nil {
			m.DateAppointed = timestamppb.New(*v.DateAppointed)
		}

		out = append(out, m.Build())
	}
	slices.SortFunc(out, func(a, b *app.MeTeam) int {
		return cmp.Or(
			strings.Compare(a.GetSiteAlias(), b.GetSiteAlias()),
			strings.Compare(a.GetAlias(), b.GetAlias()),
			bytes.Compare(a.GetId(), b.GetId()),
		)
	})

	return out, nil
}

// groups is the groups they are in, each with the clients it is shown to and
// the role they hold in it, in the order of their aliases.
func (s *Server) groups(ctx context.Context, who pdid.Id) ([]*app.MeGroup, error) {
	vs, err := s.db.GroupMembership.Query().
		Where(
			groupmembership.DateErasedIsNil(),
			groupmembership.HasHolderWith(holder.IdEQ(who.Uuid())),
			groupmembership.HasGroupWith(group.DateErasedIsNil()),
		).
		// A role that was erased is no role they hold, as the gate reads it.
		WithRole(func(q *ent.RoleQuery) { q.Where(role.DateErasedIsNil()) }).
		WithGroup().
		All(ctx)
	if err != nil {
		return nil, err
	}

	ids := make([]uuid.UUID, 0, len(vs))
	for _, v := range vs {
		if v.Edges.Group != nil {
			ids = append(ids, v.Edges.Group.Id)
		}
	}
	es, err := s.db.GroupExposure.Query().
		Where(
			groupexposure.DateErasedIsNil(),
			groupexposure.HasGroupWith(group.IdIn(ids...)),
		).
		WithGroup().
		All(ctx)
	if err != nil {
		return nil, err
	}
	shown := map[uuid.UUID][]string{}
	for _, e := range es {
		if e.Edges.Group != nil {
			shown[e.Edges.Group.Id] = append(shown[e.Edges.Group.Id], e.Client)
		}
	}

	out := make([]*app.MeGroup, 0, len(vs))
	for _, v := range vs {
		g := v.Edges.Group
		if g == nil {
			continue
		}

		clients := shown[g.Id]
		slices.Sort(clients)
		m := app.MeGroup_builder{
			Id:      g.Id[:],
			Alias:   g.Alias,
			Name:    g.Name,
			Clients: clients,
		}
		if v.Edges.Role != nil {
			m.Role = v.Edges.Role.Alias
		}

		out = append(out, m.Build())
	}
	slices.SortFunc(out, func(a, b *app.MeGroup) int { return strings.Compare(a.GetAlias(), b.GetAlias()) })

	return out, nil
}

// identities is how they arrive from outside, and it is here because it cannot
// be anywhere else.
//
// `IdentityService` narrows by the tenant, so a person reading their own
// through it reads their whole tenant's and filters -- the leak D17 named and
// D23 exists to remove. This one takes no subject, so there is nothing to point
// at anybody else.
//
// In the order they were made, and by identifier where two were made in one
// instant: the order `HolderService.SignsIn` answers an administrator in,
// which is every list's. None was asked for, so it was the store's, where
// [Server.teams] and [Server.emails] each say theirs (#279). The same for
// [Server.credentials] and [Server.keys].
func (s *Server) identities(ctx context.Context, who pdid.Id) ([]*app.SignInIdentity, error) {
	vs, err := s.db.Identity.Query().
		Where(identity.DateErasedIsNil(), identity.HasHolderWith(holder.IdEQ(who.Uuid()))).
		Order(identity.ByDateCreated(), identity.ById()).
		All(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]*app.SignInIdentity, 0, len(vs))
	for _, v := range vs {
		out = append(out, app.SignInIdentity_builder{
			Id:          v.Id[:],
			Provider:    v.Provider,
			Subject:     v.Subject,
			DateCreated: timestamppb.New(v.DateCreated),
		}.Build())
	}

	return out, nil
}

// credentials is what roster holds for them, and never what it holds.
//
// The fields are written out, so `secret` is absent rather than deselected --
// there is no `Select` here to get wrong, and nothing downstream that could ask
// for one. `CredentialService`'s generated reads are shut for the same fact,
// and this is the read that replaces them for the one case that is safe:
// somebody's own.
func (s *Server) credentials(ctx context.Context, who pdid.Id) ([]*app.SignInCredential, error) {
	vs, err := s.db.Credential.Query().
		Where(credential.DateErasedIsNil(), credential.HasHolderWith(holder.IdEQ(who.Uuid()))).
		Order(credential.ByDateCreated(), credential.ById()).
		All(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]*app.SignInCredential, 0, len(vs))
	for _, v := range vs {
		// Unconfirmed by the rule a sign-in asks by, and not by one of this
		// read's own: what somebody is told they have is what they are asked
		// for (`vouch.Unconfirmed`).
		c := app.SignInCredential_builder{Kind: v.Kind, Name: v.Name, Unconfirmed: vouch.Unconfirmed(v.Kind, v.LastStep)}
		if v.DateRotated != nil {
			c.DateRotated = timestamppb.New(*v.DateRotated)
		}
		if v.DateUnlocked != nil && v.DateUnlocked.After(time.Now()) {
			// Only while it is closed. A stamp left over from a lockout that
			// has expired would put "locked until" on a page for an account
			// somebody can sign into right now.
			c.DateUnlocked = timestamppb.New(*v.DateUnlocked)
		}

		out = append(out, c.Build())
	}

	return out, nil
}

// keys is what acts as them, and never what verifies one.
//
// Written out like `credentials` above and for the identical reason: `secret`
// is absent rather than deselected, and there is no `Select` here that could
// ask for it. `ApiKeyService`'s generated reads are shut for that fact, and
// this is the read that replaces them for the one case that is safe.
//
// The operator's version of this answer is `HolderService.SignsIn`, which is
// the same message filled in the same order -- two shapes saying one thing is
// two that drift, and the drift would be between what a person sees about
// themselves and what an operator sees about them.
func (s *Server) keys(ctx context.Context, who pdid.Id) ([]*app.SignInKey, error) {
	vs, err := s.db.ApiKey.Query().
		Where(apikey.DateErasedIsNil(), apikey.HasHolderWith(holder.IdEQ(who.Uuid()))).
		WithApp(func(q *ent.HolderQuery) { q.Select(holder.FieldAlias) }).
		WithHolder(func(q *ent.HolderQuery) { q.Select(holder.FieldDateInvalidated) }).
		Order(apikey.ByDateCreated(), apikey.ById()).
		All(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]*app.SignInKey, 0, len(vs))
	for _, v := range vs {
		k := app.SignInKey_builder{
			Id:      v.Id[:],
			Alias:   v.Alias,
			Name:    v.Name,
			Methods: v.Methods,
			SignIn:  v.SignIn,
		}
		if v.DateExpired != nil {
			k.DateExpired = timestamppb.New(*v.DateExpired)
		}
		if v.DateRevoked != nil {
			k.DateRevoked = timestamppb.New(*v.DateRevoked)
		} else if h := v.Edges.Holder; h != nil && keys.Voided(v.SignIn, v.DateCreated, h.DateInvalidated) {
			k.DateRevoked = timestamppb.New(*h.DateInvalidated)
		}
		if v.DateUsed != nil {
			k.DateUsed = timestamppb.New(*v.DateUsed)
		}
		if v.AppId != uuid.Nil() {
			// The app it is spent at (`ApiKey.app`), and none for roster's.
			k.App = v.AppId[:]
			if a := v.Edges.App; a != nil {
				k.AppAlias = a.Alias
			}

			// And the app's word about it, as it was given (`ApiKey.scope`).
			k.Scope = v.Scope
		}

		out = append(out, k.Build())
	}

	return out, nil
}

// SignOutEverywhere voids everything issued to the caller before now.
//
// The self-service half of D26: `HolderService.Invalidate` takes a subject and
// is an operator's, and this takes nothing and is the person's own.
//
// It does not end the session the caller is holding, and cannot: that session
// belongs to whatever app they are talking to and roster does not know it
// exists. The app that draws the button ends its own cookie beside this call.
func (s *Server) SignOutEverywhere(ctx context.Context, _ *app.MeSignOutEverywhereRequest) (*app.MeSignOutEverywhereResponse, error) {
	f, ok := frame.From(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "who is asking?")
	}
	if s.walled == nil {
		return nil, status.Error(codes.Unimplemented, "this server cannot write")
	}

	v, err := s.walled.Holder().Invalidate(ctx, app.HolderInvalidateRequest_builder{
		Ref: app.HolderRef_builder{Id: f.Actor.Bytes()}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	return app.MeSignOutEverywhereResponse_builder{
		DateInvalidated: v.GetDateInvalidated(),
	}.Build(), nil
}

// LeaveWithin is how recently the person a [Server.Leave] is about has to have
// proved who they are, by the sign-in the credential it arrived on carries:
// that recently, it is somebody at a keyboard.
//
// Shorter than a delegation lives ([keys.DelegateFor]), so that a page open
// since the morning signs in again before it deletes anything; longer than the
// walk from a sign-in form to a confirmation, so that doing it at once never
// has to.
//
// # A sign-in, and not a credential minted since
//
// It was when the credential was **minted**, and minting is what a credential
// does: a key whose role names `ApiKey.Issue` issued a fresh one, a session a
// quarter of an hour old did the same, and an administrator minted one for
// somebody narrower and called this as them -- each new, and none of them
// anybody proving anything, the last recorded as the person erasing
// themselves. What is read is `date_authenticated`, which a sign-in stamps and
// whatever is minted from it inherits ([keys.Authenticated]).
const LeaveWithin = 5 * time.Minute

// Leave deletes the caller's own account. See `me.proto` for the rules and
// their order; this is them in that order.
func (s *Server) Leave(ctx context.Context, req *app.MeLeaveRequest) (*app.MeLeaveResponse, error) {
	f, ok := frame.From(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "who is asking?")
	}
	if s.walled == nil {
		return nil, status.Error(codes.Unimplemented, "this server cannot write")
	}

	me, err := s.leaver(ctx, f.Actor)
	if err != nil {
		return nil, err
	}

	since, err := keys.Authenticated(ctx, s.walled, f.Actor)
	if err != nil {
		return nil, err
	}
	switch ago := time.Since(since); {
	case since.IsZero():
		return nil, status.Error(codes.FailedPrecondition,
			"deleting an account takes a sign-in of yours that says when you proved who you are -- the account page's, "+
				"or a key a terminal was handed from it -- and this call came with neither: a key somebody else "+
				"minted for you, or a directory that did not say when it last asked you")
	case ago > LeaveWithin:
		return nil, status.Errorf(codes.FailedPrecondition,
			"you proved who you are %s ago; sign in again to delete your account, within %s of doing so",
			ago.Truncate(time.Minute), LeaveWithin)
	}

	if err := meant(me, req.GetConfirm()); err != nil {
		return nil, err
	}

	return s.erase(ctx, me)
}

// MayLeave says whether somebody could leave here, by every rule [Server.Leave]
// asks that is about them and not about how they proved who they are: their
// tenant offers it, its directory does not provision them, and no file declares
// them. What `Vouch.LeaveLink` asks before it mints a link anybody would mail.
func (s *Server) MayLeave(ctx context.Context, who pdid.Id) error {
	me, err := s.leaver(ctx, who)
	if err != nil {
		return err
	}

	return declared(me)
}

// Depart is [Server.Leave] for somebody who proved who they are by something
// other than the sign-in the call came with -- a link mailed to them, spent by
// `Vouch.Leave` -- and it is Leave's rules and Leave's erase with that one rule
// taken out and `proved` put in its place.
//
// `ctx` is the person's own, as Leave's is: the erase goes through the stack
// as them, so it is the erase an operator's is and the trail says who. And
// `proved` is the proof itself, asked after every rule and before anything is
// written -- so a refusal, a mistyped alias among them, leaves the proof
// unspent, and a proof that is spent elsewhere first writes nothing here.
func (s *Server) Depart(ctx context.Context, confirm string, proved func(context.Context) error) (*app.MeLeaveResponse, error) {
	f, ok := frame.From(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "who is asking?")
	}
	if s.walled == nil {
		return nil, status.Error(codes.Unimplemented, "this server cannot write")
	}

	me, err := s.leaver(ctx, f.Actor)
	if err != nil {
		return nil, err
	}
	if err := meant(me, confirm); err != nil {
		return nil, err
	}
	if err := proved(ctx); err != nil {
		return nil, err
	}

	return s.erase(ctx, me)
}

// leaving is what the rules of leaving read of somebody and their tenant,
// and all that is read: [Server.leaver] fetches these columns and no others.
type leaving struct {
	id     uuid.UUID
	alias  string
	labels map[string]string

	// Whether their tenant is held, which stops the forget clock (#105).
	held bool
}

// leaver is somebody about to leave, read, once their tenant has said it lets
// them -- the first two of [Server.Leave]'s rules, which are about the person
// and their tenant and not about the call.
func (s *Server) leaver(ctx context.Context, who pdid.Id) (leaving, error) {
	me, err := s.db.Holder.Query().
		Where(holder.IdEQ(who.Uuid()), holder.DateErasedIsNil()).
		Select(holder.FieldAlias, holder.FieldLabels, holder.FieldTenantId).
		WithTenant(func(q *ent.TenantQuery) { q.Select(tenant.FieldConfig, tenant.FieldDateHeld) }).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return leaving{}, status.Error(codes.NotFound, "there is no such person any more")
		}

		return leaving{}, err
	}

	// The tenant's to offer, and off unless it said so: a directory a company
	// provisions is the company's to empty. See `TenantConfig.leave`.
	t := me.Edges.Tenant
	if t == nil || !t.Config.GetLeave() {
		return leaving{}, status.Error(codes.PermissionDenied,
			"your organisation does not let its people delete their own account here; whoever runs it can")
	}

	// And not to the people its directory provisions, wherever it does: the
	// directory says when they leave. One who erased themselves would be
	// somebody it can neither find nor make again until they are forgotten --
	// and then makes again, with nothing of theirs.
	by, err := s.directoryOf(ctx, t.Id, me.Id)
	if err != nil {
		return leaving{}, err
	}
	if by != "" {
		return leaving{}, status.Errorf(codes.PermissionDenied,
			"your organisation's directory keeps your account, through %s, and says when you leave; whoever runs it can", by)
	}

	return leaving{id: me.Id, alias: me.Alias, labels: me.Labels, held: t.DateHeld != nil}, nil
}

// meant is the last two of the rules: the alias typed, so that nothing does
// this by accident, and no file declaring the row.
func meant(me leaving, confirm string) error {
	if confirm != me.alias {
		return pderr.Invalidf("confirm", "your alias, %q, as it is: that this is meant", me.alias)
	}

	return declared(me)
}

// declared refuses a row a file owns: it is removed from the file, which is
// `HolderService.Erase`'s rule -- asked here first, among the rules about the
// person, so that it is said before a proof is spent on a leaving that will
// be refused ([Server.Depart], [Server.MayLeave]).
func declared(me leaving) error {
	if by, ok := me.labels[declaredBy]; ok {
		return status.Errorf(codes.FailedPrecondition,
			"this account is declared in %s and is removed from there, not here", by)
	}

	return nil
}

// erase is what leaving is, once everything has been asked: signed out
// everywhere, then erased, through the stack and as whoever `ctx` is -- the
// person themselves.
//
// # Both, or neither
//
// The two writes are one transaction. The erase is where the stack asks what
// it asks of any erase, and one of those is a count nothing here can take
// first: a tenant keeps somebody administering it
// (`server/core/administered.go`). Made one after the other, the last
// administrator who asked to leave was refused there -- *give it to somebody
// else first* -- after the first write had signed them out of everything, the
// sign-in the call came with included; and they are who has to give it to
// somebody else. A refusal at the erase, that one or any other, now leaves
// them as they were.
func (s *Server) erase(ctx context.Context, me leaving) (*app.MeLeaveResponse, error) {
	ref := app.HolderRef_builder{Id: pdid.Id(me.id).Bytes()}.Build()

	// The stack again, on a transaction of this call's own, which is what an
	// RPC that writes several rows as one does (`cmd/init.go`): every rule the
	// two writes meet is the one they met apart.
	drv, tx, err := dialect.BeginTx(ctx, s.db.Driver())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	both, err := enttx.Rebind(s.walled, drv)
	if err != nil {
		return nil, err
	}

	// Void first, so that a restore brings the account back and none of the
	// sign-ins it had: a delegation lives for minutes, and one an operator's
	// restore found still alive would be a session the person ended, as a
	// terminal's key would (`ApiKey.sign_in`). Any other key is not voided by
	// this and is not meant to be (`date_invalidated`); an erase stops it, and
	// a restore is the operator's decision to start it.
	if _, err := both.Holder().Invalidate(ctx, app.HolderInvalidateRequest_builder{Ref: ref}.Build()); err != nil {
		return nil, err
	}

	// Then the erase, through the stack and as them, so it is the same erase
	// an operator's is: the trail says who, the sync stream carries it, and a
	// declared holder is refused by the rule that refuses an operator.
	v, err := both.Holder().Erase(ctx, ref)
	if err != nil {
		return nil, err
	}
	if !v.GetErased() {
		// Somebody else erased them between the read above and this.
		return nil, status.Error(codes.NotFound, "there is no such person any more")
	}

	// When the erase stamped them, read in its transaction: an erase answers
	// whether it erased and not when, and the moment this call came back to
	// was a later one than the row keeps, by as long as the two writes took.
	// What they are told is what a read of them gives, and what the forget
	// clock is counted from (`forget.Due`).
	erased, err := ent.NewClient(ent.Driver(drv)).Holder.Query().
		Where(holder.IdEQ(me.id)).
		Select(holder.FieldDateErased).
		Only(ctx)
	if err != nil {
		return nil, err
	}
	if erased.DateErased == nil {
		return nil, status.Error(codes.NotFound, "there is no such person any more")
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	at := *erased.DateErased
	out := app.MeLeaveResponse_builder{DateErased: timestamppb.New(at)}.Build()
	// A hold on the tenant stops the forget clock for its people (#105), so a
	// date said now would be a promise the hold is there to break.
	if s.forgetAfter > 0 && !me.held {
		out.SetDateForgotten(timestamppb.New(at.Add(s.forgetAfter)))
	}

	return out, nil
}

// directoryOf is the connection the directory of tenant `of` provisions
// somebody of it, `who`, through, and empty when it provisions nobody or not
// them. The people a
// directory speaks for are the ones who sign in through that connection
// (`server/core/directory.go`), whether it made them or found them there.
func (s *Server) directoryOf(ctx context.Context, of, who uuid.UUID) (string, error) {
	names, err := s.db.Connection.Query().
		Where(
			connection.HasTenantWith(tenant.IdEQ(of)),
			connection.Provisions(true),
			connection.DateErasedIsNil(),
		).
		Select(connection.FieldName).
		Strings(ctx)
	if err != nil || len(names) == 0 {
		return "", err
	}

	v, err := s.db.Identity.Query().
		Where(
			identity.HasHolderWith(holder.IdEQ(who)),
			identity.ProviderIn(names...),
			identity.DateErasedIsNil(),
		).
		First(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	return v.Provider, nil
}

// declaredBy is the label a provisioner writes on a row it owns -- `cmd.Declared`
// by name, and `server/core/declared.go` the rule. Spelled out for core's
// reason: `server` may not import `cmd`.
const declaredBy = "roster.declared"

// meet is what a person holds, narrowed to what the credential in hand allows:
// the patterns the grants answer, met with the actions the credential names.
//
// Both sides are patterns, and neither is the other's subset by name. A person
// holding `/roster.*/*` reached through a delegation naming twenty methods
// holds those twenty -- asking whether the credential allows the *pattern*
// answers no, which was this function's first shape, and it told everybody
// with a wildcard role that the account page could do nothing. So each pair
// is asked both ways: the narrower of the two is what is held.
func meet(held []string, g frame.Grant) []string {
	if g.AnyAction() {
		return held
	}

	out := make([]string, 0, len(held))
	seen := map[string]struct{}{}
	add := func(m string) {
		if _, ok := seen[m]; ok {
			return
		}
		seen[m] = struct{}{}
		out = append(out, m)
	}
	for _, m := range held {
		for _, a := range g.Actions() {
			switch {
			case frame.Covers(m, a):
				add(a)
			case frame.Covers(a, m):
				add(m)
			}
		}
	}

	return out
}

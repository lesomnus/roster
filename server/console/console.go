// Package console is what a console asks that no entity answers.
//
// One service now: `AuthService`, which makes a session and ends one. It is
// here because a session belongs to no entity's rows and because the credential
// it makes is a **response header** -- `set-cookie` as response metadata, which
// `web.Transcode` hands to a browser -- and no generated verb can answer with
// one.
//
// `IssueService` was the other, and it made a key or a password and answered
// once. Both are verbs on the rows they write: `ApiKey.Issue` and
// `Credential.Issue`. What was left here after the first moved was a password
// written through the generated `Credential` verbs, which is to say written
// with none of the rules `server/core` puts on that column.
//
// Everything else a console does is an ordinary entity RPC, which is why there
// is so little here.
//
// # Where these are served
//
// The control plane's listener, over the control plane's own rows. An operator
// is a holder of that plane, and so is a service that calls this deployment.
package console

import (
	"context"
	"errors"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/ent"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/vouch"
	"google.golang.org/protobuf/proto"
)

// Auth is `AuthService` over this plane's holders.
//
// `s` has no wall on it, for the reason `cmd.Resolver` and `vouch.Verify` read
// one: this runs before anybody has been resolved, which is the whole of what
// it is for.
//
// # Which tenant somebody is signing in to
//
// The control plane has one, so nothing has to say: [Auth] with no option
// takes the tenant it finds. A plane with many needs telling, and that is
// [WithTenant] -- a function of the request, because on the data plane the
// answer is the name a browser arrived at and there is nowhere else it could
// come from. A resolver that refuses is a sign-in refused, which is the right
// direction: one that carried on with no tenant would look somebody up in
// whichever one it happened to reach, the failure `front.WhoseHost` names.
func Auth(s app.Server, db *ent.Client, sessions *authsession.Sessions, opts ...Option) app.AuthServiceServer {
	a := authed{s: s, db: db, sessions: sessions}
	for _, opt := range opts {
		opt(&a)
	}

	// Built last, from what it was told: see [WithVouch].
	a.v = vouch.New(s, s, a.vouch...)

	return a
}

// Option is what [Auth] is told beyond the three things it is built on.
type Option func(*authed)

// WithVouch is what the verifier behind this door is built with: the
// deployment's lockout, and the keyring a second factor's seed is read with.
//
// This door checks a password with a `vouch.Server` of its own, since the one
// on the wire reads behind the wall and nobody here has been resolved yet. It
// built that server with nothing, and so counted wrong answers by the default
// -- ten, and fifteen minutes -- whatever `vouch.lockout` said: a deployment
// that asked for an account to close at the third wrong password had it close
// there for every app that asks roster, and at the tenth at the one sign-in
// anybody with a browser reaches (#275). What a deployment says of checking a
// secret is said once, and every server that checks one is handed it.
func WithVouch(opts ...vouch.Option) Option {
	return func(a *authed) { a.vouch = append(a.vouch, opts...) }
}

// WithTenant is which tenant a sign-in is about, by alias, from the request.
func WithTenant(fn func(ctx context.Context) (string, error)) Option {
	return func(a *authed) { a.tenant = fn }
}

// WithArrival is the name the request arrived at, beside the tenant it names.
//
// For the one sign-in that is bound to a name rather than to a secret: a link
// a front door handed the browser is spent at the name it was minted for
// (`Link.at`), so the user console compares the name and not only the tenant.
// Two of a tenant's names are two doors, and a link for one is not a link for
// the other. `cmd.ArrivedAt` is it on a served deployment; the sandbox
// supplies the name it made up, the way it does for [WithTenant].
func WithArrival(fn func(ctx context.Context) string) Option {
	return func(a *authed) { a.arrival = fn }
}

type authed struct {
	app.UnimplementedAuthServiceServer

	s        app.Server
	db       *ent.Client
	sessions *authsession.Sessions
	v        *vouch.Server

	// vouch is [WithVouch], and none is `server/vouch`'s own defaults.
	vouch []vouch.Option

	// tenant is [WithTenant], and nil is the one this plane has.
	tenant func(ctx context.Context) (string, error)

	// arrival is [WithArrival], and nil is a plane nothing arrives at by name.
	arrival func(ctx context.Context) string
}

func (a authed) SignIn(ctx context.Context, req *app.AuthSignInRequest) (*app.AuthSignInResponse, error) {
	link, attempt := req.GetLink(), req.GetContinuation()
	alias, address := req.GetAlias(), req.GetAddress()
	named := alias != "" || address != ""
	// `secret` is what is proved at whichever step this is: the password
	// beside an alias or an address, the second factor beside a continuation. So one request
	// cannot carry both, and the step is told by `continuation` alone.
	secret := len(req.GetSecret()) != 0
	factor := req.GetKind() != "" || req.GetName() != ""

	// Exactly one way of asking, refused rather than resolved in some order
	// this comment would then have to define.
	switch {
	case link != "":
		if named || attempt != "" || secret || factor {
			return nil, status.Error(codes.InvalidArgument, "a link, or an alias and a password; not both")
		}

		return a.handed(ctx, link)

	case attempt != "":
		if named {
			return nil, status.Error(codes.InvalidArgument,
				"an attempt and its next proof, or an alias and a password; not both")
		}
		if !secret {
			return nil, status.Error(codes.InvalidArgument, "secret: what continues the attempt")
		}

		return a.proceed(ctx, req)

	case factor:
		return nil, status.Error(codes.InvalidArgument,
			"continuation: a proof continues an attempt, and this names none")
	}

	if alias != "" && address != "" {
		return nil, status.Error(codes.InvalidArgument, "who: an alias, or an address; not both")
	}
	if !named || !secret {
		return nil, status.Error(codes.InvalidArgument, "both an alias or an address, and a password, as secret")
	}

	// Which tenant, by the identifier `door` has just read: `VouchWho` takes
	// either, as a `TenantRef` does.
	door, t, err := a.doorOf(ctx)
	if err != nil {
		return nil, err
	}

	// An address whose people sign in through their domain's connection only,
	// where the tenant says they do: no secret is checked, and the refusal says
	// where they sign in, in the words `Vouch.Accept` refuses another
	// connection with. What was typed is an address where it came as one, and
	// where it came as an alias holding an `@`, which no alias does -- a page
	// from before `address`. It is about the domain and nobody at it -- one read
	// of a mail domain, the same for every address of it, before anybody is
	// looked for -- and under that setting such an address signs nobody in by
	// a secret, whoever holds it (`vouch.Routed`). A tenant that has not said
	// it is asked nothing more: the setting is on the row `doorOf` read.
	field, typed := "address", address
	if typed == "" {
		field, typed = "alias", alias
	}
	if vouch.RoutedOnly(t) && strings.Contains(typed, "@") {
		to, err := vouch.RoutesTo(ctx, a.s, t.GetId(), typed)
		if err != nil {
			return nil, err
		}
		if to != "" {
			said := vouch.Route{Domains: []string{front.Domain(typed)}, Connections: []string{to}}.Said()

			return nil, status.Error(codes.FailedPrecondition, field+": "+said)
		}
	}

	// By address as the front doors' forms are: `vouch.byAddress`, a proved
	// address only, and for anything else the answer a wrong secret gets.
	res, err := a.v.VerifyAt(ctx, door, app.VouchVerifyRequest_builder{
		Who: app.VouchWho_builder{
			Tenant:  app.VouchTenant_builder{Id: door.Bytes()}.Build(),
			Alias:   alias,
			Address: address,
		}.Build(),
		Secret: req.GetSecret(),
	}.Build())
	if err != nil {
		return nil, err
	}

	return a.answered(ctx, res)
}

// proceed is the second call: the attempt a first answer left open, and the
// next proof. `AuthSignInRequest.continuation` is the why.
func (a authed) proceed(ctx context.Context, req *app.AuthSignInRequest) (*app.AuthSignInResponse, error) {
	door, err := a.door(ctx)
	if err != nil {
		return nil, err
	}

	res, err := a.v.ContinueAt(ctx, door, app.VouchContinueRequest_builder{
		Continuation: req.GetContinuation(),
		Kind:         req.GetKind(),
		Name:         req.GetName(),
		Secret:       req.GetSecret(),
	}.Build())
	if err != nil {
		return nil, err
	}

	return a.answered(ctx, res)
}

// answered is what either call ends in, read off what the verifier said: the
// session, what is left to prove, or no.
//
// `ok` and a continuation are never both set (`vouch.proto`), and that is what
// this rests on: a session is minted on `ok` and on nothing else, and `ok` is
// set only when nothing is left. It was minted on the `ok` of a verifier asked
// by nobody, which answered it to a first factor; [vouch.Server.VerifyAt] is
// this door saying who it is, so that there is somebody to withhold it from.
func (a authed) answered(ctx context.Context, res *app.VouchVerifyResponse) (*app.AuthSignInResponse, error) {
	switch {
	case res.GetOk():
		return a.admit(ctx, res)

	case res.GetContinuation() != "":
		// Right so far, and not the whole of it. No cookie: what the page
		// draws the second form from, and what the second call carries.
		// And what may be set up to finish it, where the tenant asks for a
		// second factor and nothing is available: [authed.Enrol] takes the
		// continuation beside it.
		return app.AuthSignInResponse_builder{
			Available:    res.GetAvailable(),
			Continuation: res.GetContinuation(),
			Enrol:        res.GetEnrol(),
		}.Build(), nil
	}

	// One answer however it was wrong. Which of "no such person", "wrong
	// password", "wrong code" and "locked" it was is an oracle, and the
	// lockout in `server/vouch` is what makes guessing expensive rather than
	// this.
	return nil, status.Error(codes.Unauthenticated, "no")
}

// Enrol sets an authenticator app up as a step of an attempt [authed.SignIn]
// answered `enrol`: `Vouch.Enrol`, at this door. `proto/app/auth.proto` says
// why it is a method and why it is public.
//
// The attempt is spent at the door it was begun at, and by nothing else: the
// door is this name's tenant, read here ([authed.doorOf]), and an attempt
// issued to another -- another tenant's name, a key -- is the `no` every dead
// one gets. What `Vouch.Enrol` refuses is refused by the same answers: its
// `no` is [authed.answered]'s, and a kind it does not take, or a deployment
// with no key to wrap a seed with, passes as it is.
//
// What the app shows in its list is the tenant's name, or its alias where it
// has none: the row the door was read from. The recovery codes `Vouch.Enrol`
// made beside the app, where the tenant lets its people keep a set, are
// passed on as they were answered, and kept nowhere here.
func (a authed) Enrol(ctx context.Context, req *app.AuthEnrolRequest) (*app.AuthEnrolResponse, error) {
	door, t, err := a.doorOf(ctx)
	if err != nil {
		return nil, err
	}

	issuer := t.GetName()
	if issuer == "" {
		issuer = t.GetAlias()
	}

	res, err := a.v.EnrolAt(ctx, door, app.VouchEnrolRequest_builder{
		Continuation: req.GetContinuation(),
		Kind:         req.GetKind(),
		Issuer:       issuer,
	}.Build())
	if err != nil {
		return nil, err
	}
	if res.GetSeed() == "" || res.GetVerified().GetContinuation() == "" {
		// Spent, issued elsewhere, not this rule's, somebody with a factor of
		// their own: one answer, for [authed.answered]'s reason.
		return nil, status.Error(codes.Unauthenticated, "no")
	}

	return app.AuthEnrolResponse_builder{
		Seed:         res.GetSeed(),
		Uri:          res.GetUri(),
		Available:    res.GetVerified().GetAvailable(),
		Continuation: res.GetVerified().GetContinuation(),
		Codes:        res.GetCodes(),
	}.Build(), nil
}

// door is the tenant this sign-in is about, as what an attempt begun here is
// issued to.
//
// The tenant's own identifier is the door. An attempt is spent by whoever it
// was issued to and nobody else; a key's actor is a row of another kind and
// never equals it, and another tenant's name is another tenant's door.
func (a authed) door(ctx context.Context) (pdid.Id, error) {
	id, _, err := a.doorOf(ctx)

	return id, err
}

// doorOf is [authed.door] with the tenant's row it was read from, config and
// all, for the first form, which asks one setting of it, and for
// [authed.Enrol], which names the app by its name.
func (a authed) doorOf(ctx context.Context) (pdid.Id, *app.Tenant, error) {
	tenant, err := a.whose(ctx)
	if err != nil {
		return pdid.Nil, nil, err
	}

	t, err := a.s.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref: app.TenantRef_builder{Alias: &tenant}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			// A name whose tenant has gone since it was resolved: nobody signs
			// in there, and it is answered as nobody.
			return pdid.Nil, nil, status.Error(codes.Unauthenticated, "no")
		}

		return pdid.Nil, nil, err
	}

	id, err := pdid.From(t.GetId())
	if err != nil {
		return pdid.Nil, nil, err
	}

	return id, t, nil
}

// handed is a sign-in by a link a front door handed the browser: the person
// was checked at the tenant's own directory, `Vouch.Accept` minted a link for
// this name, and this spends it. `AuthSignInRequest.link` is the why.
//
// Only where a name decides the tenant. The control plane's door has no
// [WithArrival], and a link presented there is refused before it is looked up:
// nothing arrives at a name there, so nothing was ever minted for it.
func (a authed) handed(ctx context.Context, link string) (*app.AuthSignInResponse, error) {
	if a.tenant == nil || a.arrival == nil {
		return nil, status.Error(codes.Unimplemented,
			"a link is spent at the name it was minted for, and nothing arrives at a name here")
	}

	tenant, err := a.whose(ctx)
	if err != nil {
		return nil, err
	}

	res, err := a.v.SpendAt(ctx, link, a.arrival(ctx), tenant)
	if err != nil {
		return nil, err
	}
	if !res.GetOk() {
		// One answer, as above: a link that was never one, one already spent,
		// one for another name. Told apart, this would say whether a string
		// was ever a real link.
		return nil, status.Error(codes.Unauthenticated, "no")
	}

	return a.admit(ctx, res)
}

// admit is the session a finished sign-in ends in, whichever way the person
// was proved: one function, so that a password and a link cannot come to two
// answers about what a session is.
func (a authed) admit(ctx context.Context, res *app.VouchVerifyResponse) (*app.AuthSignInResponse, error) {
	k, err := pdid.From(res.GetHolder())
	if err != nil {
		return nil, err
	}
	t, err := pdid.From(res.GetTenant())
	if err != nil {
		return nil, err
	}

	_, c, err := a.sessions.Mint(ctx, authsession.Session{
		Id:       k.String(),
		TenantId: t.String(),

		// Whatever this operator may do, which their bindings decide on every
		// call. A session is not the place to narrow it: a grant here would be
		// a second answer to a question the policy already answers, frozen at
		// the moment somebody signed in.
		Grant: frame.Whole(),

		// When they proved who they are, which is now: this is the last step
		// of the sign-in, the second factor's where one was asked, and the
		// session keeps it as payday says a store does (`Session.
		// date_authenticated`). Whatever asks how recent a sign-in is reads
		// it from the frame.
		DateAuthenticated: time.Now().UTC(),
	})
	if err != nil {
		return nil, err
	}

	// The line the whole arrangement rests on. A cookie is an HTTP response
	// header and this handler has no response writer -- but `set-cookie` as
	// response metadata reaches the browser through `web.Transcode` as a header
	// like any other. See payday's `authsession.Mint`.
	// Best effort, deliberately. The cookie is how a browser holds the
	// session, and over HTTP this never fails. What can fail is the transport
	// having nowhere to put a header at all -- a message port, which is what
	// the sandbox calls over (`wasm/main.go`), where there is no cookie jar
	// for it to reach anyway and `auth.Plain` stands behind it. A sign-in
	// refused for that reason read as a wrong password on the sandbox's form.
	_ = grpc.SetHeader(ctx, metadata.Pairs("set-cookie", c.String()))

	return &app.AuthSignInResponse{}, nil
}

// whose is the tenant this sign-in is about.
//
// The plane's only one where nothing was said, which is the control plane and
// is why `AuthSignInRequest` has no tenant field: asking would be asking a
// question with a single answer.
// Offers is what this name lets somebody in with; `proto/app/auth.proto` says
// why a page has to ask and why this is a method rather than a route.
//
// Read with `a.s`, which has no wall on it -- the same reason [Auth]'s doc gives
// for `SignIn`: this runs before anybody has been resolved. What keeps it narrow
// is not a frame but the subject, which is `whose` and cannot be pointed
// anywhere else.
func (a authed) Offers(ctx context.Context, _ *app.AuthOffersRequest) (*app.AuthOffersResponse, error) {
	tenant, err := a.whose(ctx)
	if err != nil {
		return nil, err
	}

	t, err := a.s.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    app.TenantRef_builder{Alias: &tenant}.Build(),
		Select: app.TenantSelect_builder{Config: proto.Bool(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	// The directories, by name and issuer and nothing else off the row --
	// the same two fields `GET /providers` answers, read here with the same
	// unwalled server for the same reason as the tenant above.
	cs, err := a.s.Connection().List(ctx, app.ConnectionListRequest_builder{
		Filters: []*app.ConnectionFilter{
			app.ConnectionFilter_builder{Tenant: app.TenantRef_builder{Id: t.GetId()}.Build()}.Build(),
		},
		Size: 100,
	}.Build())
	if err != nil {
		return nil, err
	}
	providers := make([]*app.AuthOffersProvider, 0, len(cs.GetItems()))
	for _, c := range cs.GetItems() {
		providers = append(providers, app.AuthOffersProvider_builder{
			Name:   c.GetName(),
			Issuer: c.GetIssuer(),
		}.Build())
	}

	// `vouch.Offers` and not the field, so the two places that answer this
	// question answer it the same way -- including *unset is yes*, which is what
	// a tenant that has never said relies on.
	return app.AuthOffersResponse_builder{
		Password:  vouch.Offers(t, vouch.KindPassword),
		Providers: providers,
		FrontDoor: t.GetConfig().GetFrontDoor(),
	}.Build(), nil
}

func (a authed) whose(ctx context.Context) (string, error) {
	if a.tenant != nil {
		return a.tenant(ctx)
	}

	v, err := a.db.Tenant.Query().First(ctx)
	if err != nil {
		return "", status.Error(codes.Unimplemented, "this deployment has no owner")
	}

	return v.Alias, nil
}

// Which names the session the call's cookie names, for a page's store: the
// name its query layer says on every call, which the session handler serves
// only as that session. See `auth.proto`.
//
// Read from the cookie and not from the frame, though both name the same
// session: the name is `authsession.IdentityOf` of the session itself, which
// is what the handler compares a call against, and a name made of anything
// else is one that could come to differ from it -- after which every call the
// page made would be refused, with nothing anywhere saying why.
func (a authed) Which(ctx context.Context, _ *app.AuthWhichRequest) (*app.AuthWhichResponse, error) {
	none := &app.AuthWhichResponse{}

	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return none, nil
	}
	key := a.sessions.KeyOf(md.Get("cookie"))
	if key == "" {
		return none, nil
	}
	v, err := a.sessions.Read(ctx, key)
	if err != nil {
		if errors.Is(err, authsession.ErrNoSession) {
			// Ended, idled out or forgotten: no session, which is a sign-in
			// form and not a failure.
			return none, nil
		}

		return nil, err
	}

	return app.AuthWhichResponse_builder{Identity: authsession.IdentityOf(v)}.Build(), nil
}

func (a authed) SignOut(ctx context.Context, req *app.AuthSignOutRequest) (*app.AuthSignOutResponse, error) {
	var was string
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		was = a.sessions.KeyOf(md.Get("cookie"))
	}

	// Best effort, as above; the row is ended either way, which is the half
	// that matters.
	_ = grpc.SetHeader(ctx, metadata.Pairs("set-cookie", a.sessions.End(ctx, was).String()))

	return &app.AuthSignOutResponse{}, nil
}

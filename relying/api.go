package relying

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/rstr/wire"
	"github.com/lesomnus/roster/standing"
)

// ApiMethods is what an app's role at roster holds for [Api]: whose a key is
// and whether somebody is in good standing. The first is payday's, so
// `/roster.*/*` does not name it. An app that follows roster's stream holds
// `standing.Methods` as well.
var ApiMethods = []string{
	pdpb.TokenService_Introspect_FullMethodName,
	rstr.HolderService_Get_FullMethodName,
}

const (
	// KeyTtl is the default lifetime of a key lookup, successful or refused.
	KeyTtl = bearer.Ttl

	// KeyRetry is how long a roster that could not be asked about a key is not
	// asked about it again.
	KeyRetry = bearer.Retry

	// KeyWait is how long roster has to answer about a key.
	KeyWait = standing.HeldWait
)

// Domain is the `google.rpc.ErrorInfo.domain` of the reasons this package
// refuses with. `pderr.UnknownToken` is payday's and in payday's domain.
const Domain = "roster"

const (
	// ReasonSignedOut is a token from before its person signed out everywhere:
	// signing in again is what helps.
	ReasonSignedOut = "SIGNED_OUT"

	// ReasonNotAdmitted is a person roster lets in nowhere just now:
	// suspended, erased, outside their access period, of a tenant that is
	// closed, or nobody this app serves. Signing in again does not help.
	ReasonNotAdmitted = "NOT_ADMITTED"
)

// KeyCache is shared with the HTTP reader. Set Success, Refused and Retry
// independently. A zero duration in an explicit policy keeps no such result.
type KeyCache = bearer.KeyCache

// ApiConfig is what an app's server says to be called with roster's
// credentials.
type ApiConfig struct {
	// Conn is roster's data plane, and As a context whose calls it answers as
	// the app: `standing.Config`'s two. A key is answered to the app it was
	// made for and to nobody else, so As is that app.
	Conn grpc.ClientConnInterface
	As   func(ctx context.Context) (context.Context, error)

	// Accounts is who asks about people, and nil is one of [Api]'s own. An app
	// that follows roster's stream gives the one it follows with, so that a
	// suspension is refused when the stream says it and not within
	// `standing.HeldTtl`.
	Accounts *standing.Accounts

	// KeyCache controls rt_ introspection. Nil uses [KeyTtl] and [KeyRetry].
	// &KeyCache{} asks roster on every call. Accounts has its own clock.
	KeyCache *KeyCache

	// Delegations accepts rd_ tokens issued to the app named by As.
	// Introspect verifies the receiver on each call. Delegations never
	// enter the key cache and never grant a person's whole sign-in.
	Delegations bool

	// Issuer is roster's issuer, whose access tokens are taken, and Audience
	// what this API is called there. Set both or leave both out for a
	// deployment that accepts only roster credentials.
	//
	// Audience is an identifier such as `urn:example:widget:api`, and never
	// the client id a page or a terminal of the app signs in as. Hydra, which
	// is the issuer roster's Login App is written for, types its access tokens
	// `JWT` as it does its ID tokens, so the audience is what tells them apart
	// (`authoidc.Config.UntypedAccessToken`).
	Issuer   string
	Audience string

	// ClientIDs names the OAuth clients this API accepts access tokens
	// for. A terminal-only API can name just its terminal's client. A
	// deployment that trusts the issuer to choose every client for this
	// audience opts into AnyClient instead. With an issuer, choose one.
	ClientIDs []string
	AnyClient bool

	// Now is the clock what is kept is aged by. Nil is `time.Now`.
	Now func() time.Time
}

// Api reads bearer credentials at an app's server. It takes the credentials
// a terminal can sign in with, app keys and optionally delegations.
//
//	h, err := relying.Api(ctx, relying.ApiConfig{Conn: roster, As: as, Accounts: accounts, Issuer: issuer, Audience: "urn:example:widget:api", ClientIDs: []string{"widget-cli"}})
//	...
//	auth.InterceptorUnary(pd.App, auth.Seq(h, relying.Held(sessions.Handler(), accounts, sessions)), resolver, public)
//
// # Credentials
//
//   - An access token of the issuer's: its signature, issuer, audience, client and end
//     are checked here, and then roster is asked about its `sub`. It is refused
//     where its person is suspended, erased, of a closed tenant or nobody, and
//     where they signed out everywhere since its `iat`, as
//     `bearer.Callers.Subject` reads it: an `iat` is whole seconds, so one
//     issued in the second of a sign-out is refused with those before it.
//
//   - A key of roster's for the app, an `rt_`: whose it is and what it names is
//     `TokenService/Introspect`'s to say, kept by [ApiConfig.KeyCache] under the hash of the
//     token, and its person is asked about as well.
//
//   - With [ApiConfig.Delegations], a delegation issued to this app. Its
//     holder can be a person or the app that asked for an exchange. The
//     result keeps its limited grant, credential ID and expiry.
//
// All answer the holder and their tenant. [Withdrawn] is not needed around it.
//
// # What a key allows
//
// A key that names methods is held to them. One that is a sign-in
// (`ApiKey.sign_in`) and names none is its person: an app whose methods roster
// does not know has no list to put in it, and the person signed in. Any other
// key that names none allows nothing, since whoever made it for a script and
// gave it nothing meant that. Which of them it is, only roster says, and it
// says it of a key its own person was signed in to make.
//
// What the **person** may do at the app is the app's gate's, as with a session.
//
// # What refuses
//
// `Unauthenticated`, with the reason in `ErrorInfo` where one is worth telling:
// [ReasonSignedOut], [ReasonNotAdmitted], and payday's `UNKNOWN_TOKEN` for a
// key that has ended or was never one, which roster does not tell apart. A
// bearer of any other kind -- the deployment's own `rk_`, a delegation when
// support is off, a token of an issuer nobody named -- is `UNKNOWN_TOKEN` too, and roster is not handed
// it. `Unavailable` is a roster or an issuer that could not be asked, which is
// not the caller's doing. A call with no bearer is `auth.ErrNoCredential`, so
// that the next handler of `auth.Seq` is asked.
//
// # Why it is here
//
// [Withdrawn] is, and it is the same join: payday reads the token and roster is
// asked about whose it is. `bearer` is the two roads over HTTP with the
// standard library alone, for an app that does not dial roster, and cannot
// import payday's handlers without ending that.
func Api(ctx context.Context, c ApiConfig) (auth.Handler, error) {
	switch {
	case c.Conn == nil:
		return nil, errors.New("relying: Conn: which roster to ask")
	case c.As == nil:
		return nil, errors.New("relying: As: who this app is at roster")
	case (c.Issuer == "") != (c.Audience == ""):
		return nil, errors.New("relying: Issuer and Audience: an issuer's tokens are taken for an audience, so say both or neither")
	case c.Issuer == "" && (len(c.ClientIDs) != 0 || c.AnyClient):
		return nil, errors.New("relying: ClientIDs and AnyClient require an issuer")
	case c.Issuer != "" && len(c.ClientIDs) == 0 && !c.AnyClient:
		return nil, errors.New("relying: specify ClientIDs or explicitly set AnyClient for this audience")
	case c.AnyClient && len(c.ClientIDs) != 0:
		return nil, errors.New("relying: choose either ClientIDs or AnyClient")
	}
	for _, client := range c.ClientIDs {
		if client == "" || strings.TrimSpace(client) != client || client == "*" || client == c.Audience {
			return nil, errors.New("relying: ClientIDs must name individual clients distinct from the API audience")
		}
	}

	cache, err := c.KeyCache.Effective()
	if err != nil {
		return nil, fmt.Errorf("relying: %w", err)
	}
	v := &api{
		conn: c.Conn, as: c.As, accounts: c.Accounts, now: c.Now,
		delegations: c.Delegations, keyCache: cache, keys: map[[sha256.Size]byte]keptKey{},
	}
	if v.now == nil {
		v.now = time.Now
	}
	if v.accounts == nil {
		if v.accounts, err = standing.New(standing.Config{Conn: c.Conn, As: c.As, Now: c.Now}); err != nil {
			return nil, err
		}
	}
	if c.Issuer != "" {
		v.clients = slices.Clone(c.ClientIDs)
		// Lazy, so that an app starts while its issuer is down, as it does
		// while roster is.
		h, err := authoidc.New(ctx, authoidc.Config{
			Issuer: c.Issuer, Audience: c.Audience,
			UntypedAccessToken: true, Lazy: true,
			Claims: v.subject,
		})
		if err != nil {
			return nil, err
		}
		v.tokens = h
	}

	return v, nil
}

type api struct {
	conn        grpc.ClientConnInterface
	as          func(context.Context) (context.Context, error)
	accounts    *standing.Accounts
	tokens      auth.Handler // nil where there is no issuer
	clients     []string     // empty with an issuer only for AnyClient
	now         func() time.Time
	keyCache    KeyCache
	delegations bool

	// What roster said of each key, by the hash of its token, so that a memory
	// read out of the process holds nobody's credential.
	mu   sync.Mutex
	keys map[[sha256.Size]byte]keptKey
}

func (v *api) Handle(ctx context.Context) (auth.Identity, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	for _, s := range md.Get(auth.Header) {
		raw, ok := strings.CutPrefix(s, auth.BearerScheme+" ")
		if !ok {
			continue
		}

		// The first bearer alone, which is the one payday's handlers read.
		raw = strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(raw, wire.PrefixTenant):
			return v.key(ctx, raw)
		case strings.HasPrefix(raw, wire.PrefixDelegation):
			if !v.delegations {
				return auth.Identity{}, auth.ErrUnknownToken
			}
			return v.delegation(ctx, raw)
		case v.tokens != nil && strings.Count(raw, ".") == 2:
			return v.tokens.Handle(ctx)
		default:
			return auth.Identity{}, fmt.Errorf("relying: a bearer this app takes none of: %w", auth.ErrUnknownToken)
		}
	}

	return auth.Identity{}, auth.ErrNoCredential
}

// subject is a verified access token as its person.
func (v *api) subject(ctx context.Context, t *oidc.IDToken) (auth.Identity, error) {
	// Payday has verified the access token and required a client_id.
	// Check the signed claim before asking roster about the subject.
	if len(v.clients) != 0 {
		var claims struct {
			ClientID string `json:"client_id"`
		}
		if err := t.Claims(&claims); err != nil || !slices.Contains(v.clients, claims.ClientID) {
			return auth.Identity{}, auth.ErrUnknownToken
		}
	}
	holder, err := pdid.Parse(t.Subject)
	if err != nil {
		return auth.Identity{}, refusal(ReasonNotAdmitted, "the token names nobody of roster's")
	}
	st, err := v.admitted(ctx, holder)
	if err != nil {
		return auth.Identity{}, err
	}
	if t.IssuedAt.Before(st.Invalidated) {
		return auth.Identity{}, refusal(ReasonSignedOut, "signed out everywhere since; sign in again")
	}

	return auth.Identity{Id: holder.String(), TenantId: st.Tenant.String(), Grant: frame.Whole()}, nil
}

// key is a key of roster's as its person.
func (v *api) key(ctx context.Context, token string) (auth.Identity, error) {
	id, err := v.introspected(ctx, token)
	if err != nil {
		return auth.Identity{}, err
	}
	if id.SignIn && !id.Grant.AnyAction() && len(id.Grant.Actions()) == 0 {
		id.Grant = frame.Whole()
	}
	return v.bearer(ctx, id)
}

// The app speaking through As is part of the delegation's authority.
// Recheck that binding and revocation with roster even when this handler
// has already seen the token. Only key may expand an empty sign-in grant.
func (v *api) delegation(ctx context.Context, token string) (auth.Identity, error) {
	id, err := v.introspect(ctx, token)
	if err != nil {
		return auth.Identity{}, err
	}
	if id.SignIn || id.DateExpired.IsZero() || id.TenantId == "" || len(id.CredentialId) == 0 ||
		id.Grant.AnyAction() || len(id.Grant.Actions()) == 0 {
		return auth.Identity{}, auth.ErrUnknownToken
	}
	return v.bearer(ctx, id)
}

func (v *api) bearer(ctx context.Context, id auth.Identity) (auth.Identity, error) {
	holder, err := pdid.Parse(id.Id)
	if err != nil {
		return auth.Identity{}, fmt.Errorf("%w: relying: roster answered a credential that names no holder: %w", auth.ErrUnavailable, err)
	}
	// Kept until it ends and no later.
	if !id.DateExpired.IsZero() && !v.now().Before(id.DateExpired) {
		return auth.Identity{}, auth.ErrUnknownToken
	}
	// Introspect has refused a person who is not admitted, as of when it was
	// asked; this is as of what the stream said since, and of their access
	// period now. Roster alone knows when the key or delegation was issued
	// and whether a sign-out invalidated it.
	st, err := v.admitted(ctx, holder)
	if err != nil {
		return auth.Identity{}, err
	}

	if id.TenantId != "" && id.TenantId != st.Tenant.String() {
		return auth.Identity{}, auth.ErrUnknownToken
	}
	id.TenantId = st.Tenant.String()
	id.Method = auth.MethodBearer

	return id, nil
}

// admitted is what roster says of somebody it lets in, whenever what they hold
// was issued.
func (v *api) admitted(ctx context.Context, holder pdid.Id) (standing.Standing, error) {
	st, err := v.accounts.Known(ctx, holder)
	switch {
	case errors.Is(err, standing.ErrNoPerson):
		return st, refusal(ReasonNotAdmitted, "this account is not one this app serves")
	case err != nil:
		return st, err
	case !v.accounts.CanSignIn(st):
		return st, refusal(ReasonNotAdmitted, "this account cannot be used just now")
	case st.Tenant.IsZero():
		// The answer has whose they are or is not one to serve anybody on.
		return st, fmt.Errorf("%w: relying: roster did not say which tenant %s is of", auth.ErrUnavailable, holder)
	}

	return st, nil
}

// refusal is `Unauthenticated` with a reason of this package's beside it.
func refusal(reason, says string) error {
	s := status.New(codes.Unauthenticated, says)
	if v, err := s.WithDetails(&errdetails.ErrorInfo{Reason: reason, Domain: Domain}); err == nil {
		s = v
	}

	return s.Err()
}

// keptKey is what roster said of a key and when to ask again.
type keptKey struct {
	id    auth.Identity
	err   error
	until time.Time
}

// maxKeys is how many answers are kept before those that say nothing are let
// go of: anybody may send a string that begins as a key does.
const maxKeys = 4096

// introspected is what roster says a key is, kept.
//
// `NotFound` is the one answer about the key, and [auth.ErrUnknownToken]. Every
// other failure is roster not being asked -- this app's own key refused and its
// role not naming the method among them -- and never that the caller's key is
// bad, which would send them to make another. A call that ended while roster
// was asked is the caller's doing, and nothing is kept of it.
func (v *api) introspected(ctx context.Context, token string) (auth.Identity, error) {
	if v.keyCache == (KeyCache{}) {
		return v.introspect(ctx, token)
	}
	now, sum := v.now(), sha256.Sum256([]byte(token))
	v.mu.Lock()
	k, ok := v.keys[sum]
	v.mu.Unlock()
	if ok && now.Before(k.until) {
		return k.id, k.err
	}

	k.id, k.err = v.introspect(ctx, token)
	ttl := v.keyCache.Success
	switch {
	case errors.Is(k.err, auth.ErrUnavailable):
		ttl = v.keyCache.Retry
	case errors.Is(k.err, auth.ErrUnknownToken):
		ttl = v.keyCache.Refused
	case k.err != nil:
		return k.id, k.err
	}
	if ttl == 0 || ctx.Err() != nil {
		return k.id, k.err
	}
	k.until = now.Add(ttl)

	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.keys) >= maxKeys {
		for u, w := range v.keys {
			if !now.Before(w.until) || w.err != nil {
				delete(v.keys, u)
			}
		}
	}
	if len(v.keys) < maxKeys {
		v.keys[sum] = k
	}

	return k.id, k.err
}

func (v *api) introspect(ctx context.Context, token string) (auth.Identity, error) {
	as, err := v.as(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return auth.Identity{}, status.FromContextError(ctx.Err()).Err()
		}
		return auth.Identity{}, fmt.Errorf("%w: relying: who this app is at roster: %w", auth.ErrUnavailable, err)
	}
	as, cancel := context.WithTimeout(as, KeyWait)
	defer cancel()

	res, err := pdpb.NewTokenServiceClient(v.conn).Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: token}.Build())
	if err != nil && ctx.Err() != nil {
		return auth.Identity{}, status.FromContextError(ctx.Err()).Err()
	}
	if status.Code(err) == codes.NotFound {
		return auth.Identity{}, auth.ErrUnknownToken
	}
	if err != nil {
		return auth.Identity{}, fmt.Errorf("%w: relying: roster could not be asked about a credential: %w", auth.ErrUnavailable, err)
	}
	id, err := auth.IdentityFrom(res)
	if err != nil {
		return auth.Identity{}, fmt.Errorf("%w: relying: %w", auth.ErrUnavailable, err)
	}

	return id, nil
}

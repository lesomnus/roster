package core

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"unicode"

	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/slug"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/quote"
	"github.com/lesomnus/roster/server/vouch"
)

// coreConnection is the layer over the generated `ConnectionService`, for its
// one overlay: `Update`, which `connection_svc.ext.proto` argues for.
type coreConnection struct {
	Core
	app.ConnectionServiceServer
}

func (s Core) Connection() app.ConnectionServiceServer {
	return coreConnection{s, s.Next().Connection()}
}

// A connection's secret is the deployment's, and goes to the connection's
// issuer.
//
// `secret_ref` names one of the deployment's secrets, and the front door sends
// what it names to the issuer, as the client secret of the code exchange. Both
// halves were a tenant's to write, so a tenant's administrator could name any
// secret the front door holds -- another tenant's client secret, the front
// door's own key -- beside an issuer of their own, start a sign-in through it,
// and be handed the secret by the front door.
//
// So the two writes that decide where a secret goes are the deployment's: a
// reference that is new, and a new issuer for a connection that has one. The
// deployment is the file it declares its tenants in, the CLI on its database,
// a key of its own, and its operators ([Core.deployment]). A tenant's
// administrator may keep the
// reference they were given or take it away, which hands nothing to anybody,
// may change everything else about the connection, and a connection with no
// secret -- a public client, which PKCE is for -- is entirely theirs.
//
// A shared Slack profile provider uses the same rule for its reference.
func (s Core) maySend(ctx context.Context, was *app.Connection, ref, issuer string) error {
	if ref == "" || s.deployment(ctx) {
		return nil
	}
	if ref != was.GetSecretRef() {
		return status.Error(codes.PermissionDenied,
			"secret_ref: names one of the deployment's secrets, which the deployment writes; a tenant may keep it or take it away")
	}
	if issuer != was.GetIssuer() {
		return status.Error(codes.PermissionDenied,
			"issuer: a connection with a secret sends it to its issuer, so moving it is the deployment's; take the secret away first, or ask the deployment")
	}

	return nil
}

// # A secret the connection keeps
//
// A tenant whose provider is its own -- an Okta, a Keycloak, an Entra
// registration of theirs -- and asks for a client secret could not be
// connected without whoever runs roster putting that secret where a
// `secret_ref` names it, so a portal whose customers each bring a provider
// stopped there (`docs/portal.md`). So a connection may keep the secret itself
// (`Connection.secret`), sealed under the keyring a TOTP seed and a badge's
// PIN are sealed under, and `secret_ref` says `roster:kept` beside it.
//
// It is the one secret roster answers with: roster still does no OIDC
// exchange, the front door does, so the secret has to reach it. Who writes one
// is whoever may write the connection -- a tenant's administrator, a
// deployment key narrowed to one -- since it is theirs and goes to the issuer
// they name; [Core.maySend] is not asked, because none of the deployment's is
// sent. Who reads it back is [coreConnection.Reveal]'s, and is a front door.
//
// The rules a write is held to, one for each way it was found or could go
// wrong:
//
//   - `secret` sent: sealed, and `secret_ref` becomes `roster:kept`. It may
//     come with a new issuer, and over a reference of the deployment's, which
//     a tenant could take away anyway.
//   - `secret` beside a reference of the deployment's: refused. One or the
//     other.
//   - `secret` sent empty, to `Update`: refused. `secret_ref` sent empty is
//     what takes a secret away, and one road for one thing.
//   - A reference in roster's own scheme, `roster:`, without `secret`:
//     refused, unless it is `roster:kept` and the row says so already -- a
//     form sent back whole, which changes nothing.
//   - `secret_ref` empty, or one of the deployment's, over a kept secret: the
//     secret goes in the same write. Who may name a reference is [maySend]'s.
//   - A new issuer over a secret that stays kept: refused to everybody, the
//     deployment included. It was given for the issuer it was given with, and
//     a tenant's administrator who does not know it could otherwise have it
//     sent to a server of their own. Sent again with the issuer, or taken away
//     first, it is somebody's word for where it goes.
//   - Its form ([clientSecret]), and a deployment with no key, which keeps
//     none ([Core.sealed]).

// ownScheme is the scheme of the references roster writes itself, and no
// caller does: today `roster:kept` ([app.SecretKept]) alone.
const ownScheme = "roster:"

// MaxClientSecret is the most bytes a client secret kept here may be: more
// than any provider issues, and few enough that a paste of the wrong thing --
// a certificate, a file -- is refused rather than kept.
const MaxClientSecret = 4096

// clientSecret holds a secret to what RFC 6749 says one is (appendix A.2,
// `client-secret = *VSCHAR`): printable ASCII, `%x20-7E`, and here neither
// beginning nor ending with a space, and at most [MaxClientSecret] bytes.
//
// A line end pasted with it is the mistake this is for: it is a secret the
// provider refuses at every exchange, found out by whoever signs in next. And
// no refusal repeats what was sent, since it is the secret.
func clientSecret(v []byte) error {
	switch {
	case len(v) == 0:
		return pderr.Invalidf("secret", "must not be empty: the client secret the provider issued")
	case len(v) > MaxClientSecret:
		return pderr.Invalidf("secret", "at most %d bytes, and this is %d; what was sent is not repeated, since it is the secret", MaxClientSecret, len(v))
	}
	for _, c := range v {
		if c < 0x20 || c > 0x7e {
			return pderr.Invalidf("secret",
				"holds a byte that is not printable ASCII, which a client secret is (RFC 6749, appendix A.2) -- "+
					"most often a line end pasted with it; what was sent is not repeated, since it is the secret")
		}
	}
	if v[0] == ' ' || v[len(v)-1] == ' ' {
		return pderr.Invalidf("secret",
			"begins or ends with a space, which a provider's secret does not -- most often pasted with it; "+
				"what was sent is not repeated, since it is the secret")
	}

	return nil
}

// sealed is a client secret held to its form and sealed with the current key,
// as it is stored. A deployment with no key keeps none, and says so as it says
// so of a second factor.
func (s Core) sealed(v []byte) ([]byte, error) {
	if s.keyring.Current == "" {
		return nil, status.Error(codes.FailedPrecondition,
			"secret: this deployment holds no key to seal a client secret with (vouch.keys), so it keeps none; "+
				"a connection may name one of the deployment's with secret_ref instead")
	}
	if err := clientSecret(v); err != nil {
		return nil, err
	}

	out, err := s.keyring.Wrap(v)
	if err != nil {
		return nil, status.Error(codes.Internal, "the secret cannot be kept just now")
	}

	return out, nil
}

// beside refuses a secret sent with a reference of the deployment's: a
// connection keeps its secret or names one, never both. `roster:kept` beside
// it is the form sent back whole, and empty is none.
func beside(ref string) error {
	if ref == "" || ref == app.SecretKept {
		return nil
	}

	return pderr.Invalidf("secret",
		"sent beside a secret_ref of the deployment's: a connection keeps its secret or names one of the deployment's, never both; send one")
}

// unowned refuses a reference in roster's own scheme from a caller, unless it
// is `roster:kept` on a row that says so already: what is written there is the
// server's, beside a secret a caller sends.
func unowned(ref string, wasKept bool) error {
	if !strings.HasPrefix(ref, ownScheme) || (ref == app.SecretKept && wasKept) {
		return nil
	}

	return pderr.Invalidf("secret_ref",
		"%s is roster's own scheme, which roster writes: to have a connection keep its secret, send it as secret", quote.Sent(ownScheme))
}

// unmoved refuses a new issuer under a secret that stays kept, to everybody:
// the secret was given for the issuer it was given with.
func unmoved(wasKept, staysKept bool, was, now string) error {
	if !wasKept || !staysKept || was == now {
		return nil
	}

	return status.Error(codes.FailedPrecondition,
		"issuer: this connection keeps a secret given for the issuer it names, and it is not sent to another; "+
			"send the secret again with the new issuer, or take it away first (secret_ref empty)")
}

// ReferencedInAFile is [Referenced] for a reference a file writes -- a
// resources file's, a template's -- which may not be in roster's own scheme
// either. A file knows no `secret`: a secret in a file is what a reference is
// for, and a reference is how a file names one.
func ReferencedInAFile(v string) error {
	if err := Referenced(v); err != nil {
		return err
	}
	if strings.HasPrefix(v, ownScheme) {
		return errors.New("is in roster's own scheme, which names a secret a connection keeps and which a file does not write: " +
			"a file names where the deployment keeps a secret, as env:NAME")
	}

	return nil
}

// A connection is held to a form: a name that is an alias, an issuer that is
// an address, and a client that is called something.
//
// None of it was. A second connection `Entra` was taken beside `entra`, and so
// were a name `a/b c?`, an issuer `not a url` and no `client_id` at all: rows
// that sign nobody in, found out at the door by whoever tried. And none of it
// can be asked for later -- a rule that comes after rows it would refuse
// breaks whoever wrote them -- so it is asked from the start, of the
// deployment as of a tenant, since what a row has to be to work is the same
// whoever wrote it.

// named holds what a provider is called to the grammar an alias is held to
// (`slug.Validate`): lower-case letters, digits and single hyphens, beginning
// with a letter.
//
// A connection's name is every one of its identities' `provider`, and a
// segment of the path its answer comes back to (`arrives.Trip`); both are
// compared as written. So one directory under two names that differ by a
// capital is one person twice.
//
// Refused and not folded, as an alias is ([spelled]) and for its reason: the
// name is written again wherever the provider is told its redirect, and a row
// called something other than what was typed is not found by it.
func named(field, v string) error {
	err := slug.Validate(v)
	if err == nil {
		return nil
	}

	var broke *slug.AliasError
	if errors.As(err, &broke) {
		return pderr.Invalidf(field, "%s", broke.Why)
	}

	return pderr.At(field, err)
}

// addressed holds a connection's issuer to being where a provider is asked: an
// absolute `https` or `http` address, with a host, and with neither a query
// nor a fragment -- which is what OpenID Connect says an issuer is, and what
// GitHub's is spelled as (`https://github.com`).
//
// And with nobody's name and password in it. An issuer is public -- it is
// answered to whoever reads the row -- and a front door would send what is
// written there with every request.
//
// The scheme and the host are written in small letters, as a provider
// publishes them. A front door finds a provider by comparing its issuer with
// the one a document or a token says, exactly, so another spelling is another
// issuer -- and two readers of one row must not differ about whose it is: this
// package knows GitHub's and Google's with the case folded ([spelt]), and a
// front door knows GitHub's as written (`arrives/github.go`), so
// `https://GitHub.com` was GitHub's to the rule about `provisions` and an
// OpenID provider that answers nothing to the door. A path is the provider's
// own to spell, capitals and all.
//
// # Plain `http` is not refused here
//
// Whether a provider may be asked in the clear depends on where it is: a
// directory on the premises often is, over a network its deployment trusts.
// Which hosts those are is said to a front door (`private_hosts`) and to
// nothing else, so it is the front door that refuses (`arrives/dial.go`).
func addressed(field, v string) error {
	if v == "" {
		return pderr.Invalidf(field, "must not be empty: where the provider publishes what it is, as `https://accounts.google.com`")
	}

	u, err := url.Parse(v)
	if err != nil ||
		!(strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "http://")) ||
		u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(v, "?#") || strings.ContainsFunc(v, unicode.IsSpace) {
		return pderr.Invalidf(field,
			"%s is not an issuer: an address written `https://` (or `http://`) with a host, and no query, fragment, password or space, "+
				"as the provider publishes it", quote.Sent(v))
	}
	if u.Host != strings.ToLower(u.Host) {
		return pderr.Invalidf(field,
			"%s names its host in capitals: an issuer is compared as it is written, so write the host in small letters, as %s",
			quote.Sent(v), quote.Sent(u.Scheme+"://"+strings.ToLower(u.Host)+u.EscapedPath()))
	}

	return nil
}

// Referenced holds a connection's `secret_ref` to being a reference:
// `<scheme>:<rest>`, a scheme of small letters (a letter first, then letters,
// digits, `+`, `.` or `-`), a colon, and something after it -- or empty, which
// is a provider that needs no secret.
//
// It was any string. #276 stopped a front door repeating in its log what it
// could not read as a reference; the row and the trail's patch still took it,
// from a file, from the box and over the wire -- and what is written where a
// reference belongs and is not one is, more often than anything else, the
// secret itself. So the refusal says the form and **does not repeat the
// value**.
//
// That is all this holds it to. What a reference means is the front door's
// that reads it (`connection.proto`): roster's own read `env:NAME`, and a
// deployment's own may read `file:` or a word of its own, which this does not
// know and does not pretend to. A secret that happens to be written `abc:def`
// passes; the rule is for the mistake people make, a bare secret where a
// reference belongs.
//
// Exported because a resources file is held to it as it is read, with its name
// and line, before anything is opened.
func Referenced(v string) error {
	if v == "" {
		return nil
	}
	scheme, rest, ok := strings.Cut(v, ":")
	if ok && rest != "" && schemed(scheme) {
		return nil
	}

	return errors.New("is not a reference: write where the deployment keeps the secret, as a scheme, a colon and the rest " +
		"-- env:NAME is what roster's own front doors read -- and never the secret itself. " +
		"what is written is not repeated, since it usually is the secret")
}

// schemed is whether `v` is a scheme as a URI's is spelled, in small letters.
func schemed(v string) bool {
	if v == "" || v[0] < 'a' || v[0] > 'z' {
		return false
	}
	for _, c := range v[1:] {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '.', c == '-':
		default:
			return false
		}
	}

	return true
}

// referenced is [Referenced] as a refusal of the field.
func referenced(field, v string) error {
	if err := Referenced(v); err != nil {
		return pderr.Invalidf(field, "%s", err.Error())
	}

	return nil
}

// referencedInAFile is [ReferencedInAFile] as a refusal of the field, for a
// template's connections, which are a file's.
func referencedInAFile(field, v string) error {
	if err := ReferencedInAFile(v); err != nil {
		return pderr.Invalidf(field, "%s", err.Error())
	}

	return nil
}

// called holds a connection to naming this app as its provider knows it. A
// connection with no `client_id` is a round trip the provider refuses.
func called(field, v string) error {
	if v == "" {
		return pderr.Invalidf(field, "must not be empty: what the provider calls this app")
	}

	return nil
}

// The claims a connection may name as a person's subject. `Connection` says
// why there are two: `sub` is the person to most providers, and Entra's is
// pairwise, so it names them as `oid`.
const (
	claimSub = "sub"
	claimOid = front.ClaimOid
)

// subjectClaimOf is the claim a connection names, with empty read as the `sub`
// it means.
func subjectClaimOf(v string) string {
	if v == "" {
		return claimSub
	}

	return v
}

// maySubject holds a connection's `subject_claim` to the claims a front door
// knows how to read, and its moves to the one direction a tenant may take.
//
// Forward is anybody's who may write the connection: everybody already signed
// in moves at their next sign-in, by the token that carries both claims
// (`IdentityService.Resubject`), and nobody is lost -- where the door issues
// the claim at all, which [mayNameBy] asks. Back is the deployment's:
// everybody already moved has an identity the old claim never names, and would
// be a stranger at their next sign-in -- refused, or enrolled a second time.
func (s Core) maySubject(ctx context.Context, was, now string) error {
	switch now {
	case "", claimSub, claimOid:
	default:
		return pderr.Invalidf("subject_claim", "%s is not a claim a front door reads as a subject; `sub`, or `oid` for Entra", quote.Sent(now))
	}
	if subjectClaimOf(now) == subjectClaimOf(was) || s.deployment(ctx) {
		return nil
	}
	if subjectClaimOf(was) == claimSub && now == claimOid {
		return nil
	}

	return status.Error(codes.PermissionDenied,
		"subject_claim: going back would leave everybody already moved unknown at their next sign-in, so it is the deployment's")
}

// mayNameBy refuses a connection that names its people by `oid` at a door
// known to issue none, whichever half of that a write moves: the claim, or the
// door under a claim already named. `field` is the half it moved.
//
// [Core.maySubject] read the claim and never the issuer, so `oid` was taken at
// GitHub's, which issues no ID token to carry a claim, and at Google's, whose
// tokens carry no `oid`. A front door then refuses every sign-in through the
// connection -- one person under two subjects is two people, so it does not
// fall back to `sub` -- and going back is the deployment's. A tenant's
// administrator could close a door of their tenant and not open it again.
//
// Refused to the deployment as well: it is as true of it. And only where the
// door is one of the two this can tell ([spelt]); a claim some other provider
// does not issue is found out at that provider's first sign-in, and a GitHub
// Enterprise Server is one only the front door knows (`arrives/github.go`).
func mayNameBy(field, claim, issuer string) error {
	if subjectClaimOf(claim) != claimOid {
		return nil
	}

	why := ""
	switch spelt(issuer) {
	case gitHubs:
		why = "GitHub issues no ID token, so its people are their account's id and no claim names them"
	case googles:
		why = "Google's ID token carries no `oid`"
	default:
		return nil
	}

	return pderr.Invalidf(field,
		"%s, and a connection at %s that named its people by `oid` would sign nobody in; `oid` is Entra's", why, quote.Sent(issuer))
}

// claimMoved is the half a write moved, for [mayNameBy] to name: the claim,
// when it says one, and otherwise the door.
func claimMoved(says bool) string {
	if says {
		return "subject_claim"
	}

	return "issuer"
}

// The two doors this layer knows by their issuer alone, as `arrives` reads
// them (`arrives/github.go`, `arrives/google.go`).
const (
	gitHubs = "https://github.com"
	googles = "https://accounts.google.com"
)

// spelt is an issuer as two spellings of it compare here: without the space
// around it or the slash after it, in small letters.
func spelt(issuer string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(issuer), "/"))
}

// oneProvisions refuses a second connection a tenant's directory provisions
// through. A directory names the people it makes once, so two would be two
// places the same person could be linked, and the second the wrong one.
//
// Asked through `next`, the server [Core.oneMarked] hands in: inside the
// transaction the write is made in, behind the tenant's lock.
func (s Core) oneProvisions(ctx context.Context, next app.Server, tenant []byte, self []byte) error {
	after := ""
	for {
		vs, err := next.Connection().List(ctx, app.ConnectionListRequest_builder{
			Filters: []*app.ConnectionFilter{app.ConnectionFilter_builder{
				Tenant: app.TenantRef_builder{Id: tenant}.Build(),
			}.Build()},
			After: after,
		}.Build())
		if err != nil {
			return err
		}
		for _, v := range vs.GetItems() {
			if v.GetProvisions() && !bytesEq(v.GetId(), self) {
				return status.Errorf(codes.FailedPrecondition,
					"provisions: %s already does for this tenant, and a directory provisions through one", v.GetName())
			}
		}

		after = vs.GetNext()
		if after == "" {
			return nil
		}
	}
}

// oneMarked makes `write`, which marks a connection of `tenant` as the one its
// directory provisions through when `marks`, and refuses it where another is
// marked already ([Core.oneProvisions]). Edits take this lock when removing
// a mark too, so that provider retirement and activation share the same lock.
//
// # Why behind the tenant's row
//
// It was a look and then a write: two connections marked at the same moment
// each found none marked, and both were -- after which roster took the first
// as the one and the endpoint the last, and every create by the directory was
// refused. A count of other rows is the case [Core.only] is for, and it is a
// tenant's rows, so the lock is the tenant's row, as whether anybody still
// administers it is ([Core.keepsAdministered]). The question and the write
// both go through the `next` the lock hands in, so whoever is second counts
// what the first wrote.
//
// Asked of every caller, the deployment's own work included: a declared
// connection is marked by what applies the file, and two of those are two
// callers as much as two administrators are.
//
// `write` is handed the server to write through: inside the transaction, the
// one under this layer bound to it.
func (s Core) oneMarked(ctx context.Context, tenant, self []byte, marks bool, write func(next app.Server) error) error {
	if !marks && len(self) == 0 {
		return write(s.Next())
	}

	return s.only(ctx, tenant, func(next app.Server, _ dialect.Driver) error {
		if marks {
			if err := s.oneProvisions(ctx, next, tenant, self); err != nil {
				return err
			}
		}

		return write(next)
	})
}

// A directory provisions the people of one organisation, linked at the door
// they sign in through. What lets a key a directory's cloud presents write that
// link (`HolderService.Provision`) is that it lets in nobody the organisation
// had not: a subject at the organisation's own issuer is an account the
// organisation made. At an issuer anybody can make an account at, the same
// write is a way in for whoever holds the account it names -- a key that leaked
// names its holder's own GitHub id, and they sign in as somebody new.
//
// openTo is who may hold an account at an issuer when that is anybody, and
// empty for one organisation's. The shapes are the ones `arrives` reads a
// provider off (`arrives/github.go`, `arrives/microsoft.go`); a door that lets
// anybody sign up of its own accord is the same, and cannot be told from here.
func openTo(issuer string) string {
	at := spelt(issuer)
	switch at {
	case gitHubs:
		return "anybody with a GitHub account"
	case googles:
		return "anybody with a Google account"
	}
	for _, v := range []struct{ path, who string }{
		{"/common/v2.0", "anybody with a Microsoft account"},
		{"/organizations/v2.0", "anybody with a work or school Microsoft account"},
		{"/consumers/v2.0", "anybody with a personal Microsoft account"},
		{"/" + personalAccounts + "/v2.0", "anybody with a personal Microsoft account"},
	} {
		if strings.HasSuffix(at, v.path) {
			return v.who
		}
	}

	return ""
}

// personalAccounts is the one directory every personal Microsoft account is in.
const personalAccounts = "9188040d-6c67-4c5b-b112-36a304b66dad"

// mayProvision refuses a connection that provisions at a door anybody can hold
// an account at, whichever half of that a write moves: marking such a door as
// the one, or moving the one to such a door. `field` is the half it moved.
//
// Refused to the deployment as well. Nothing about who is asking changes what
// the write would be: a way in for strangers, held by a key on the internet.
func mayProvision(field string, provisions bool, issuer string) error {
	if !provisions {
		return nil
	}
	who := openTo(issuer)
	if who == "" {
		return nil
	}

	return pderr.Invalidf(field,
		"%s signs in %s, so an identity a directory wrote there would be a way in for whoever holds the account it names; "+
			"a directory provisions through its own organisation's door", issuer, who)
}

// movedOf is the half a write moved, for [mayProvision] to name: the mark, when
// it sets one, and otherwise the door.
func movedOf(marks bool) string {
	if marks {
		return "provisions"
	}

	return "issuer"
}

// tenantOfConnection is the tenant a connection belongs to, through the wall.
func (s Core) tenantOfConnection(ctx context.Context, ref *app.ConnectionRef) ([]byte, []byte, error) {
	v, err := s.Next().Connection().Get(ctx, app.ConnectionGetRequest_builder{
		Ref:    ref,
		Select: app.ConnectionSelect_builder{Tenant: app.TenantSelect_builder{}.Build()}.Build(),
	}.Build())
	if err != nil {
		return nil, nil, err
	}

	return v.GetTenant().GetId(), v.GetId(), nil
}

// Add refuses a reference of the deployment's from a tenant, for [maySend]'s
// reason: a new connection is a new reference and a new issuer at once; and
// keeps a secret sent with it, sealed, whoever sends it (*A secret the
// connection keeps*). And a row that is not of the form a connection is held
// to ([named], [addressed], [called]).
func (s coreConnection) Add(ctx context.Context, req *app.ConnectionAddRequest) (*app.Connection, error) {
	if err := s.acrossTheTenant(ctx, app.ConnectionService_Add_FullMethodName); err != nil {
		return nil, err
	}
	if err := named("name", req.GetName()); err != nil {
		return nil, err
	}
	if err := addressed("issuer", req.GetIssuer()); err != nil {
		return nil, err
	}
	if err := called("client_id", req.GetClientId()); err != nil {
		return nil, err
	}
	if err := referenced("secret_ref", req.GetSecretRef()); err != nil {
		return nil, err
	}
	if len(req.GetSecret()) > 0 {
		if err := beside(req.GetSecretRef()); err != nil {
			return nil, err
		}
		sealed, err := s.sealed(req.GetSecret())
		if err != nil {
			return nil, err
		}
		req = proto.CloneOf(req)
		req.SetSecretRef(app.SecretKept)
		req.SetSecret(sealed)
	} else {
		if err := unowned(req.GetSecretRef(), false); err != nil {
			return nil, err
		}
		if err := s.maySend(ctx, nil, req.GetSecretRef(), req.GetIssuer()); err != nil {
			return nil, err
		}
	}
	if err := s.maySubject(ctx, "", req.GetSubjectClaim()); err != nil {
		return nil, err
	}
	if err := mayNameBy("subject_claim", req.GetSubjectClaim(), req.GetIssuer()); err != nil {
		return nil, err
	}
	if err := mayProvision("provisions", req.GetProvisions(), req.GetIssuer()); err != nil {
		return nil, err
	}
	var tenant []byte
	if req.GetProvisions() {
		t, err := s.Next().Tenant().Get(ctx, app.TenantGetRequest_builder{
			Ref: req.GetTenant(), Select: app.TenantSelect_builder{}.Build(),
		}.Build())
		if err != nil {
			return nil, err
		}
		tenant = t.GetId()
	}

	var out *app.Connection
	err := s.oneMarked(ctx, tenant, nil, req.GetProvisions(), func(next app.Server) error {
		var err error
		out, err = next.Connection().Add(ctx, req)
		if err == nil && out.GetProvisions() {
			_, err = EnsureSCIMProvider(ctx, next, out)
		}
		return err
	})
	if err != nil {
		return nil, err
	}

	return out, nil
}

// Patch is closed at the transport, and is what the deployment's own writers
// use -- `cmd/resources.go` declares a connection with it. So it is held only
// to what is true of a connection whoever wrote it: the form of one, the
// claims a front door can read, and where each may be named. Everything that
// reaches it is the deployment, which [Core.maySubject] lets move either way.
//
// It writes no client secret: the deployment's writers know none, a file
// being where a reference is written and a secret is not. What is true of a
// kept one whoever writes holds here as well: a reference in roster's own
// scheme is not written, one that replaces a kept secret takes it with it, and
// the issuer of one that stays kept does not move.
func (s coreConnection) Patch(ctx context.Context, req *app.ConnectionPatchRequest) (*app.Connection, error) {
	if err := s.acrossTheTenant(ctx, app.ConnectionService_Patch_FullMethodName); err != nil {
		return nil, err
	}
	if req.HasSecret() {
		return nil, pderr.Invalidf("secret",
			"is not written by a Patch, which is the deployment's own writers' and knows no secret; ConnectionService/Update keeps one")
	}
	if req.HasName() {
		if err := named("name", req.GetName()); err != nil {
			return nil, err
		}
	}
	if req.HasIssuer() {
		if err := addressed("issuer", req.GetIssuer()); err != nil {
			return nil, err
		}
	}
	if req.HasClientId() {
		if err := called("client_id", req.GetClientId()); err != nil {
			return nil, err
		}
	}
	if req.HasSecretRef() {
		if err := referenced("secret_ref", req.GetSecretRef()); err != nil {
			return nil, err
		}
	}
	if req.HasSubjectClaim() {
		if err := s.maySubject(ctx, req.GetSubjectClaim(), req.GetSubjectClaim()); err != nil {
			return nil, err
		}
	}
	if req.HasIssuer() || req.HasSubjectClaim() || req.GetProvisions() || req.HasSecretRef() {
		// Whichever half the patch moves, the other is what the row holds.
		was, err := s.ConnectionServiceServer.Get(ctx, app.ConnectionGetRequest_builder{
			Ref: req.GetRef(),
			Select: app.ConnectionSelect_builder{
				Issuer: z.Ptr(true), SubjectClaim: z.Ptr(true), Provisions: z.Ptr(true), SecretRef: z.Ptr(true),
			}.Build(),
		}.Build())
		if err != nil {
			return nil, err
		}
		wasKept := was.GetSecretRef() == app.SecretKept
		staysKept := wasKept && (!req.HasSecretRef() || req.GetSecretRef() == app.SecretKept)
		if req.HasSecretRef() {
			if err := unowned(req.GetSecretRef(), wasKept); err != nil {
				return nil, err
			}
		}
		if req.HasIssuer() {
			if err := unmoved(wasKept, staysKept, was.GetIssuer(), req.GetIssuer()); err != nil {
				return nil, err
			}
		}
		if wasKept && !staysKept {
			// The secret goes with the word that said it was kept.
			req = proto.CloneOf(req)
			req.SetSecret([]byte{})
		}
		issuer, claim, provisions := was.GetIssuer(), was.GetSubjectClaim(), was.GetProvisions()
		if req.HasIssuer() {
			issuer = req.GetIssuer()
		}
		if req.HasSubjectClaim() {
			claim = req.GetSubjectClaim()
		}
		if req.HasProvisions() {
			provisions = req.GetProvisions()
		}
		if req.HasIssuer() || req.HasSubjectClaim() {
			if err := mayNameBy(claimMoved(req.HasSubjectClaim()), claim, issuer); err != nil {
				return nil, err
			}
		}
		if req.HasIssuer() || req.GetProvisions() {
			if err := mayProvision(movedOf(req.GetProvisions()), provisions, issuer); err != nil {
				return nil, err
			}
		}
	}
	return s.patchConnection(ctx, req, false)
}

// Update is `Patch` with the name held back -- and refused outright on a row a
// file declared, which `declared.go` argues for -- where a reference of the
// deployment's goes held to [maySend], and a secret the connection keeps held
// to the rules *A secret the connection keeps* lists.
func (s coreConnection) Update(ctx context.Context, req *app.ConnectionUpdateRequest) (*app.Connection, error) {
	if err := s.acrossTheTenant(ctx, app.ConnectionService_Update_FullMethodName); err != nil {
		return nil, err
	}
	if req.HasSecret() && len(req.GetSecret()) == 0 {
		return nil, pderr.Invalidf("secret",
			"sent empty, which takes nothing away: send secret_ref empty to take a secret away, and secret only with one to keep")
	}
	got, err := s.ConnectionServiceServer.Get(ctx, app.ConnectionGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.ConnectionSelect_builder{
			Labels: z.Ptr(true), Issuer: z.Ptr(true), SecretRef: z.Ptr(true), SubjectClaim: z.Ptr(true),
			Provisions: z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	if err := s.mayWriteDeclared(ctx, "ref", got.GetLabels()); err != nil {
		return nil, err
	}

	ref, issuer := got.GetSecretRef(), got.GetIssuer()
	if req.HasSecretRef() {
		ref = req.GetSecretRef()
	}
	if req.HasIssuer() {
		issuer = req.GetIssuer()
	}
	if req.HasIssuer() {
		if err := addressed("issuer", issuer); err != nil {
			return nil, err
		}
	}
	if req.HasClientId() {
		if err := called("client_id", req.GetClientId()); err != nil {
			return nil, err
		}
	}
	if req.HasSecretRef() {
		if err := referenced("secret_ref", req.GetSecretRef()); err != nil {
			return nil, err
		}
	}
	wasKept := got.GetSecretRef() == app.SecretKept
	var sealed []byte
	if req.HasSecret() {
		// Theirs, to the issuer they name: [maySend] is not asked.
		if req.HasSecretRef() {
			if err := beside(req.GetSecretRef()); err != nil {
				return nil, err
			}
		}
		if sealed, err = s.sealed(req.GetSecret()); err != nil {
			return nil, err
		}
		ref = app.SecretKept
	} else {
		if req.HasSecretRef() {
			if err := unowned(req.GetSecretRef(), wasKept); err != nil {
				return nil, err
			}
		}
		if err := unmoved(wasKept, ref == app.SecretKept, got.GetIssuer(), issuer); err != nil {
			return nil, err
		}
		if err := s.maySend(ctx, got, ref, issuer); err != nil {
			return nil, err
		}
	}
	if req.HasSubjectClaim() {
		if err := s.maySubject(ctx, got.GetSubjectClaim(), req.GetSubjectClaim()); err != nil {
			return nil, err
		}
	}
	if req.HasSubjectClaim() || req.HasIssuer() {
		claim := got.GetSubjectClaim()
		if req.HasSubjectClaim() {
			claim = req.GetSubjectClaim()
		}
		if err := mayNameBy(claimMoved(req.HasSubjectClaim()), claim, issuer); err != nil {
			return nil, err
		}
	}
	if req.HasIssuer() || req.GetProvisions() {
		provisions := got.GetProvisions()
		if req.HasProvisions() {
			provisions = req.GetProvisions()
		}
		if err := mayProvision(movedOf(req.GetProvisions()), provisions, issuer); err != nil {
			return nil, err
		}
	}
	patch := app.ConnectionPatchRequest_builder{
		Ref:         req.GetRef(),
		DateUpdated: req.GetDateUpdated(),
	}
	if req.HasIssuer() {
		patch.Issuer = z.Ptr(req.GetIssuer())
	}
	if req.HasClientId() {
		patch.ClientId = z.Ptr(req.GetClientId())
	}
	// A list has no presence: given, it replaces; empty, it is left as it is.
	if len(req.GetScopes()) > 0 {
		patch.Scopes = req.GetScopes()
	}
	switch {
	case sealed != nil:
		patch.SecretRef = z.Ptr(app.SecretKept)
		patch.Secret = sealed
	case req.HasSecretRef():
		patch.SecretRef = z.Ptr(req.GetSecretRef())
		if wasKept && req.GetSecretRef() != app.SecretKept {
			// The secret goes with the word that said it was kept.
			patch.Secret = []byte{}
		}
	}
	if req.HasDesc() {
		patch.Desc = z.Ptr(req.GetDesc())
	}
	if req.HasSubjectClaim() {
		patch.SubjectClaim = z.Ptr(req.GetSubjectClaim())
	}
	if req.HasProvisions() {
		patch.Provisions = z.Ptr(req.GetProvisions())
	}

	// The generated one, not [coreConnection.Patch]: what that holds a patch to
	// is said above, against the row as read.
	return s.patchConnection(ctx, patch.Build(), true)
}

// Reveal answers the client secret a connection keeps, to a front door about
// to spend it at the exchange, and to nobody else.
//
// # Who may
//
// Said positively, as `FrontService/WhoseAddress` says its own: a deployment
// key narrowed to the tenant ([Core.mayReveal]), whose holder there holds this
// method across the tenant -- which the role a front door is installed with
// names (`cli.LoginMethods`, `account.Calls`). Everybody else is refused,
// whatever their role names: a tenant's administrator with `/roster.*/*`, a
// tenant's own key (one made for the front door's own holder among them), a
// delegation, an operator, a deployment key as itself, and a call with no
// frame.
//
// Why so narrow: whoever administers a tenant writes a secret and never reads
// one back, so a session somebody left open, or a portal's key, is not every
// customer's provider. And not a deployment key as itself: one told
// `login.tenants` holds nothing as itself, and narrowed it answers for one
// tenant that nominated it.
//
// # What it is held to
//
// The issuer the secret is about to be sent to, which has to be the one the
// connection names: a connection moved while a sign-in was under way would
// otherwise have its new secret sent to its old issuer. Another tenant's
// connection is not there, by the wall. And a secret whose key is gone is
// gone, and is sent again.
//
// # What it leaves
//
// Nothing: it is asked at every sign-in, and what it answers is nobody's
// personal data, so it is no row of the trail or of the access record.
func (s coreConnection) Reveal(ctx context.Context, req *app.ConnectionRevealRequest) (*app.ConnectionRevealResponse, error) {
	if err := s.mayReveal(ctx); err != nil {
		return nil, err
	}
	if err := s.acrossTheTenant(ctx, app.ConnectionService_Reveal_FullMethodName); err != nil {
		return nil, err
	}
	if req.GetIssuer() == "" {
		return nil, pderr.Invalidf("issuer", "must not be empty: the issuer the secret is about to be sent to")
	}

	v, err := s.ConnectionServiceServer.Get(ctx, app.ConnectionGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.ConnectionSelect_builder{
			Issuer: z.Ptr(true), SecretRef: z.Ptr(true), Secret: z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	if v.GetSecretRef() != app.SecretKept || len(v.GetSecret()) == 0 {
		return nil, status.Error(codes.FailedPrecondition,
			"this connection keeps no client secret: it names none, or one of the deployment's, which its secret_ref says")
	}
	if v.GetIssuer() != req.GetIssuer() {
		return nil, status.Error(codes.FailedPrecondition,
			"issuer: this connection names another issuer now, and its secret is not sent to the one asked; begin the sign-in again")
	}

	secret, err := s.keyring.Unwrap(v.GetSecret())
	switch {
	case errors.Is(err, vouch.ErrWrongKey):
		return nil, status.Error(codes.FailedPrecondition,
			"the key this connection's secret was sealed with is not in vouch.keys, so it cannot be opened; "+
				"the secret is sent again (ConnectionService/Update)")
	case err != nil:
		return nil, status.Error(codes.Internal, "the kept secret cannot be read")
	}

	return app.ConnectionRevealResponse_builder{Secret: secret}.Build(), nil
}

// mayReveal is who [coreConnection.Reveal] answers: a frame in a tenant, with
// no caller acting for somebody, held by no more than that tenant, whose
// credential is a live key of the control plane's ([Rules.Borrower] answers
// it) -- which is a deployment key narrowed to the tenant, and nothing else.
func (s Core) mayReveal(ctx context.Context) error {
	no := status.Error(codes.PermissionDenied,
		"ConnectionService/Reveal answers a connection's client secret to a front door about to spend it, "+
			"which is a deployment key narrowed to the tenant, and to nobody else: not a tenant's administrator or key, "+
			"a delegation, an operator, or a deployment key as itself")

	f, ok := frame.From(ctx)
	if !ok || f.Tenant.IsZero() || f.Caller != nil || f.Scope.All() || s.rules.Borrower == nil {
		return no
	}
	key, err := pdid.From(f.CredentialId())
	if err != nil {
		return no
	}
	if _, err := s.rules.Borrower(ctx, key); err != nil {
		switch status.Code(err) {
		case codes.NotFound, codes.Unimplemented:
			return no
		}

		return err
	}

	return nil
}

// Changes of issuer and subject meaning retire old directory observations,
// even if the connection keeps both its name and its provisioning mark.
func (s coreConnection) patchConnection(ctx context.Context, req *app.ConnectionPatchRequest, update bool) (*app.Connection, error) {
	// Only the store's version test is a stale update. A second marked
	// connection is a failed business precondition, even for Update.
	write := func(at app.ConnectionServiceServer, patch *app.ConnectionPatchRequest) (*app.Connection, error) {
		if update {
			return versioned(at.Patch(ctx, patch))
		}
		return at.Patch(ctx, patch)
	}
	if !req.HasProvisions() && !req.HasIssuer() && !req.HasSubjectClaim() && !req.HasName() {
		return write(s.ConnectionServiceServer, req)
	}
	return s.editConnection(ctx, req.GetRef(), req.GetProvisions(), func(next app.Server, old *app.Connection) (*app.Connection, error) {
		q := proto.CloneOf(req)
		q.SetRef(old.Ref())
		return write(next.Connection(), q)
	})
}

// The deployment uses Apply to clear a list of scopes. A general document
// may also affect the connection's provisioning settings. Check the resulting
// row inside the transaction before committing any part of the change.
func (s coreConnection) applyConnection(ctx context.Context, req *app.ConnectionApplyRequest) (*app.Connection, error) {
	return s.editConnection(ctx, req.GetRef(), false, func(next app.Server, old *app.Connection) (*app.Connection, error) {
		if err := s.mayWriteDeclared(ctx, "ref", old.GetLabels()); err != nil {
			return nil, err
		}
		q := proto.CloneOf(req)
		q.SetRef(old.Ref())
		v, err := next.Connection().Apply(ctx, q)
		if err != nil {
			return nil, err
		}
		if err := named("name", v.GetName()); err != nil {
			return nil, err
		}
		if err := addressed("issuer", v.GetIssuer()); err != nil {
			return nil, err
		}
		if err := called("client_id", v.GetClientId()); err != nil {
			return nil, err
		}
		if err := connected(v.GetIssuer(), v.GetClientId(), v.GetSecretRef(), v.GetScopes()); err != nil {
			return nil, err
		}
		if err := referenced("secret_ref", v.GetSecretRef()); err != nil {
			return nil, err
		}
		if !bytesEq(v.GetSecret(), old.GetSecret()) || v.GetSecretRef() != old.GetSecretRef() {
			return nil, pderr.Invalidf("secret", "change a connection's credential through Update")
		}
		if err := unmoved(old.GetSecretRef() == app.SecretKept, v.GetSecretRef() == app.SecretKept, old.GetIssuer(), v.GetIssuer()); err != nil {
			return nil, err
		}
		if err := s.maySend(ctx, old, v.GetSecretRef(), v.GetIssuer()); err != nil {
			return nil, err
		}
		if err := s.maySubject(ctx, old.GetSubjectClaim(), v.GetSubjectClaim()); err != nil {
			return nil, err
		}
		if err := mayNameBy("subject_claim", v.GetSubjectClaim(), v.GetIssuer()); err != nil {
			return nil, err
		}
		if err := mayProvision("provisions", v.GetProvisions(), v.GetIssuer()); err != nil {
			return nil, err
		}
		return v, nil
	})
}

func (s coreConnection) editConnection(ctx context.Context, ref *app.ConnectionRef, mark bool, write func(app.Server, *app.Connection) (*app.Connection, error)) (*app.Connection, error) {
	tenant, id, err := s.tenantOfConnection(ctx, ref)
	if err != nil {
		return nil, err
	}
	var out *app.Connection
	err = s.oneMarked(ctx, tenant, id, mark, func(next app.Server) error {
		old, err := next.Connection().Get(ctx, app.ConnectionGetById(id))
		if err != nil {
			return err
		}
		out, err = write(next, old)
		if err != nil {
			return err
		}
		if !old.GetProvisions() && !out.GetProvisions() {
			return nil
		}
		if !mark && !old.GetProvisions() && out.GetProvisions() {
			// Apply's resulting mark was not known before the write.
			if err := s.oneProvisions(ctx, next, tenant, id); err != nil {
				return err
			}
		}
		reset := old.GetIssuer() != out.GetIssuer() || subjectClaimOf(old.GetSubjectClaim()) != subjectClaimOf(out.GetSubjectClaim())
		_, err = setSCIMProvider(ctx, next, out, out.GetProvisions(), reset)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

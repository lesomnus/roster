// Package front answers the three questions asked before anybody is resolved
// to a tenant.
//
// Which tenant serves the name a browser arrived at, and where the people at an
// address authenticate -- both a front door's, at the moment nobody has been
// resolved to anybody, which is what decides everything about the shape below.
// And in which tenants somebody has an address ([Server.WhoseAddress]): a
// service above many tenants asks it, of every tenant at once, so that only
// what reads every tenant may.
//
// # It reads through no wall
//
// `vouch.Verify` does the same and says why: *working out who somebody is
// cannot require knowing who they are.* There is no frame to narrow by, because
// producing one is what the caller is trying to do.
//
// What keeps that honest is that no RPC answers with a **row**. One
// identifier, one provider name, or a tenant and a holder by identifier.
// There is no `Select` to get wrong, nothing that could be pointed at anything
// but a name somebody typed into DNS, and no shape for a field to be added to
// later without somebody noticing.
//
// # Neither half is public
//
// The person arriving has no credential -- that is what they are asking for --
// but they are not the caller. The caller is a front door holding a key, and
// roster is reached only by machines.
package front

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// Server answers what a front door asks first.
type Server struct {
	app.UnimplementedFrontServiceServer

	open      app.Server
	addressed Addressed
}

// New makes the service from the stack the wall was never installed on.
//
// One argument rather than two, unlike `vouch.New`: nothing here writes, so
// there is no second stack to get right.
func New(open app.Server, opts ...Option) *Server {
	s := &Server{open: open}
	for _, o := range opts {
		o(s)
	}

	return s
}

// Option is something [New] is told beside the stack.
type Option func(*Server)

// WithAddressed is how [Server.WhoseAddress] reads; without it that method
// answers `Unimplemented`.
func WithAddressed(v Addressed) Option { return func(s *Server) { s.addressed = v } }

// Addressed is one page of the rows that have `address`, in the order they
// were made: of people not erased, not suspended and of a tenant not closed,
// by rows not erased, and none an app's or a front door's own
// ([app.Holder.NoPerson]). `size` and `after` are the request's, as a List
// takes them; `next` is empty after the last page.
//
// A function and not a query here, as `rostersync.Erased` is handed to the
// sync service: it is one statement with its joins, and this package reads no
// database, since every consumer of roster imports it.
type Addressed func(ctx context.Context, address string, size int, after string) (items []Addressee, next string, err error)

// Addressee is one row [Addressed] answers.
type Addressee struct {
	Tenant pdid.Id
	Holder pdid.Id
	Proved bool
}

// HeaderAt is [app.HeaderAt], the name a request says it arrived at, defined
// there; what it is and what a caller writes in it is said there.
//
// It was here first, for one reason that was a rule rather than a preference:
// a consumer has to write this header, and a consumer may import no server
// package but this one (`scripts/test.sh`, *the consumers reach roster only
// over the wire*). `rstr` is the package every consumer imports anyway, so it
// is defined there now (#710), and this name stays for the server's own.
//
// This package is where the server's half belongs: `FrontService.WhoseHost`
// answers the same question from the other side, which is *whose is this
// name*. `keys.HeaderAt` is this constant as well, and `server/keys` is where
// what happens when a request carries it is written down.
const HeaderAt = app.HeaderAt

// AtTenant is [app.AtTenant], defined there.
func AtTenant(ref string) string { return app.AtTenant(ref) }

// TenantMark is [app.TenantMark], defined there: what a [HeaderAt] value
// naming a tenant begins with. `server/core` holds a `Host` to being a
// hostname, so no row is named with one.
const TenantMark = app.TenantMark

// Hostname is a host as this app stores and compares one: lowercased, with any
// port removed, an address literal unbracketed, and without the dot a fully
// qualified name ends in.
//
// Exported because both sides need it and neither may disagree. A row written
// as `Contoso.Example.com:8443` is a row that silently never matches, and the
// symptom is a sign-in page saying nobody is there.
//
// # The last dot is not part of the name
//
// `contoso.example.com.` is how DNS writes `contoso.example.com` when it means
// the whole of it, and a request that arrives at the first is looking for the
// row of the second. Left on, the dotted spelling was a name of its own: a
// second `Host` row, proved by the same TXT record as the first because the
// lookup trims the dot, and so one name two tenants each held (#277).
//
// One dot, after the port is off, because that is the side of the colon it is
// on. A second is an empty label rather than a spelling of anything, and it is
// left for `server/core` to refuse as one.
//
// # Why the splitting is not done by hand
//
// It was, and both halves of it were wrong for an address literal.
//
// The bracketed form kept its brackets, so `::1` and `[::1]` were two spellings
// of one name and each a fixed point of this function -- `Host.Add` accepted
// either, and an operator who wrote the bare one had a row no request could
// arrive as. The unbracketed form was cut at its last colon, because the guard
// meant to catch *too many colons* looked at the part **after** it, which the
// last colon guarantees has none: so it was true always, `::1` was stored as
// `:` and `fe80::1` as `fe80:`, and what the operator saw was `Host.Add`
// telling them so.
//
// [net.SplitHostPort] holds every one of those rules already, including that
// the brackets exist only to tell a colon in an address from the colon before a
// port -- which is why it takes them off with the port rather than leaving
// them. What it does not do is answer for a string with no port at all, which
// is most of what arrives here, so the error is read as "there was nothing to
// split" and the one case that leaves is finished off: a literal in brackets
// and no port.
func Hostname(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))

	if h, _, err := net.SplitHostPort(v); err == nil {
		v = h
	} else if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
		v = v[1 : len(v)-1]
	}

	return strings.TrimSuffix(v, ".")
}

// Address is an address as this app stores and compares one: lowercased and
// trimmed.
//
// Exported for [Hostname]'s reason, and it was learned the same way. The
// lookup that turns an address into a person -- `vouch.byAddress` -- lowers and
// trims what it is handed, and the write did neither. So the unique index on
// `(tenant_id, address)`, which is the whole of what makes an address name one
// person, was comparing strings the lookup would never compare:
// `Someone@Contoso.example` and `someone@contoso.example` are two rows to the index
// and one address to everything that reads it.
//
// What that cost is not a duplicate. It is that the second row wins: an address
// written as a provider sent it cannot sign in at all -- the lookup lowers and
// the column never was -- and anybody who may add an address can write the
// lowered spelling of somebody else's onto their own row, at which point the
// victim's address resolves to them. Their password stops working and the
// attacker's starts, and a link mailed to the victim's mailbox signs in
// whoever clicks it as the attacker.
//
// The local part is lowered as well as the domain. RFC 5321 lets a mail server
// treat the local part as case-sensitive and none do; more to the point,
// `byAddress` decided this already, and a store whose write and whose lookup
// disagree about a name has no unique index at all.
//
// This is the spelling and not the form. What somebody typed at a sign-in is
// folded by it and looked for; what is written is also held to being an
// address at all ([NotAddress]).
func Address(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

const (
	// MaxAddress is the longest an address may be, in bytes: what RFC 5321
	// lets a path be, less the two brackets a path is written between.
	MaxAddress = 254

	// MaxLocal is the longest the part before the `@` may be, in bytes
	// (RFC 5321 section 4.5.3.1.1).
	MaxLocal = 64
)

// NotAddress says why a string is not an address as this app keeps one, and
// nothing where it is. It is asked of an address already in the spelling
// [Address] answers, so a capital is not its to refuse.
//
// # One mailbox is one spelling
//
// [Address] made two spellings of one address one row. It left every other
// way of writing a mailbox twice, and of writing something that is no mailbox
// at all: `plain@contoso.example`, `<plain@contoso.example>` and
// `plain@contoso.example.` were three rows, three names in the index, for the
// one place a message to any of them is delivered; a name and an address in
// one string, a line break in the middle, and two words with no `@` were rows
// too. A row is what a link is mailed to and what a token says somebody's
// address is, so what a mail sender would make of a string is not left to the
// mail sender.
//
// So an address is the plain form and no other:
//
//   - **Before the `@`**, RFC 5321's dot-string: letters, digits and the marks
//     an address is written with, in runs with single dots between. No quoted
//     string, no comment, no space, nothing a line could be broken at.
//   - **One `@`**, which follows from the first: it is not one of the marks.
//   - **After it**, a hostname by [NotHostname], that is a name and not an
//     address literal, and with no dot after it -- the dot [Hostname] takes
//     off a host is here a second spelling, and refused as one.
//   - **254 bytes** at most, and 64 before the `@`, which are the protocol's.
//
// # Nothing outside ASCII before the `@`, for now
//
// A mailbox may be written in any script (RFC 6531), and then the same letter
// has more than one encoding: `á` is one code point or two, and the two were
// two rows. Keeping them would mean choosing a normal form and a case folding
// for every script, and whatever is chosen is what every row is compared by
// from then on. Refusing them can be undone without touching a row; taking
// them cannot. The name after the `@` has one answer already, its A-label.
func NotAddress(v string) string {
	if len(v) > MaxAddress {
		return fmt.Sprintf("an address is %d bytes at most", MaxAddress)
	}

	at := strings.LastIndexByte(v, '@')
	if at < 0 {
		return "there is no @ in it"
	}
	local, name := v[:at], v[at+1:]

	switch {
	case local == "":
		return "there is nothing before the @"
	case len(local) > MaxLocal:
		return fmt.Sprintf("what is before the @ is %d bytes at most", MaxLocal)
	}
	for _, part := range strings.Split(local, ".") {
		if part == "" {
			return "a dot begins or ends what is before the @, or two stand together"
		}
		for _, c := range []byte(part) {
			switch {
			case c >= utf8.RuneSelf:
				return "what is before the @ holds a character outside ASCII, and an address is kept in one spelling, which those do not have yet"
			case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9',
				strings.IndexByte("!#$%&'*+-/=?^_`{|}~", c) >= 0:
			default:
				return "what is before the @ holds something a plain address is not written with: " +
					"no quotation, no comment, no second @, no space and no line break; the address alone, as in someone@example.com"
			}
		}
	}

	switch {
	case name == "":
		return "there is nothing after the @"
	case strings.HasSuffix(name, "."):
		return "the name after the @ ends in a dot, which is a second spelling of the same name; write it without"
	}
	if _, err := netip.ParseAddr(strings.Trim(name, "[]")); err == nil {
		return "what is after the @ is an address literal, and a mailbox is kept at a name"
	}
	if why := NotHostname(name); why != "" {
		return "the name after the @ is not a hostname: " + why
	}

	return ""
}

// NotHostname says why a name is not one DNS could hold, and nothing where it
// is.
//
// Labels between dots, each of letters, digits and hyphens, with a hyphen at
// neither end, 63 bytes at most and 253 for the whole. That is RFC 1123's
// hostname and nothing further:
//
//   - **No dot is asked for.** `localhost` is where a deployment on one machine
//     is reached, and `scripts/e2e.sh` is one.
//   - **An address is a name too.** A request arrives at `127.0.0.1` or
//     `[::1]` as readily as at a name, and [Hostname] stores the second
//     without its brackets. Nothing can be proved about one, so it is a row an
//     operator writes.
//   - **An A-label is an ordinary label.** `xn--bcher-kva.example` is what a
//     browser sends and what a zone file has. The same name in its own letters
//     is refused, saying so: it is a spelling no request arrives as and no
//     server can be asked about.
//
// An underscore is refused with everything else that is not one of the three.
// It begins a name that is data rather than a host -- `_dmarc`,
// `prove.Record` itself -- and a front door is not reached at one.
//
// Here, beside [Hostname], and not in `server/core`, where it was: the part of
// an address after its `@` is held to it ([NotAddress]), and what an address is
// has to be one function for whoever writes one and whoever checks one.
func NotHostname(v string) string {
	if at, err := netip.ParseAddr(v); err == nil && at.Zone() == "" {
		return ""
	}
	if strings.IndexFunc(v, func(r rune) bool { return r >= utf8.RuneSelf }) >= 0 {
		return "write its A-label, the \"xn--\" form a browser sends, because DNS holds no character outside ASCII"
	}
	if len(v) > 253 {
		return "a name is 253 bytes at most"
	}

	for _, label := range strings.Split(v, ".") {
		switch {
		case label == "":
			return "a label between its dots is empty"
		case len(label) > 63:
			return "a label is 63 bytes at most"
		case label[0] == '-' || label[len(label)-1] == '-':
			return "a label neither begins nor ends with a hyphen"
		}

		for _, c := range []byte(label) {
			switch {
			case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '-':
			default:
				return "a label holds something other than a letter, a digit or a hyphen"
			}
		}
	}

	return ""
}

// Alias is an alias as somebody typed one, in the spelling every alias is kept
// in: lowercased and trimmed.
//
// It is not what a write does to one. A row's alias is written in this
// spelling or refused (`server/core`, `spelled`): `Add` used to fold what it
// was handed and say nothing, a reference compares an alias as it is sent,
// and so a row added as `ACME` was `acme` and was not found by the name its
// caller had just written.
//
// It is what a **sign-in** does, and whatever else takes a name from a person
// rather than from a program: the alias and the tenant typed into a form are
// folded and then looked for, as an address is ([Address]), since every row
// they could mean is in small letters. Exported for [Hostname]'s reason: a
// front door that takes a name from somebody -- what a terminal is to be
// called -- says it to roster in the spelling it will be kept in.
func Alias(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

// Domain is the part of an address that is looked up, from either an address or
// a bare domain.
func Domain(v string) string {
	v = Address(v)
	if i := strings.LastIndex(v, "@"); i >= 0 {
		v = v[i+1:]
	}

	return v
}

// ClaimOid is the claim a connection names its people by where their subject
// is a GUID (`Connection.subject_claim`): Entra's `oid`.
const ClaimOid = "oid"

// Subject is a subject as this app stores and compares one, at a connection
// that names its people by `claim`: a GUID in small letters where the claim is
// `oid`, and what the provider said, untouched, anywhere else.
//
// Exported for [Address]'s reason. A GUID is the same one in capitals and in
// small letters, and nothing made it one spelling: `server/core` kept an `oid`
// as it was written, and every lookup compared it as written. So the same
// `oid` in capitals on one person and in small letters on another was two
// rows, each spelling a different person, and a row typed in the spelling a
// token does not use was one no sign-in found (#278).
//
// Small letters, because that is how Entra writes one in a token and how its
// directory says an `objectId`.
//
// # Only where the connection says so
//
// What makes a subject a GUID is its connection's word that it is one. A
// provider that names people by `sub` may hand out something GUID-shaped whose
// case it means -- OpenID Connect says a `sub` is compared exactly -- and so
// may a provider no connection fronts. Theirs are kept as they said them.
//
// And only a GUID. A connection that came to name `oid` still has rows keyed by
// the `sub` people signed in by before, which a sign-in finds once to move
// (`IdentityService.Resubject`), and that is base64 whose case is the whole of
// it.
func Subject(claim, v string) string {
	if claim == ClaimOid && GUID(v) {
		return strings.ToLower(v)
	}

	return v
}

// GUID is whether a string has the shape `oid` takes: 8-4-4-4-12 hexadecimal
// digits, in either case.
func GUID(v string) bool {
	if len(v) != 36 {
		return false
	}
	for i, r := range v {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !('0' <= r && r <= '9' || 'a' <= r && r <= 'f' || 'A' <= r && r <= 'F') {
				return false
			}
		}
	}

	return true
}

// Unstable is why a string is nobody's subject at any provider, and empty for
// one that may be: what `IdentityService/Add` refuses a subject for on its
// form, before it asks anything of the row.
//
// `server/core/identity.go` says why each is refused, and refuses in these
// words. It is here, exported, for [Address]'s reason from the other side of a
// write. Under `enrolling` a front door makes somebody and then links their
// account, in two calls (`arrives.Enrolling`), so a subject the link is
// refused for was a person made and left with no way in, and another at every
// try (#279). What can be known of a subject before anybody is made is asked
// before anybody is made -- of the function the write asks, so that the two
// cannot come to differ. The other half of a subject's form is its
// connection's claim, which [GUID] and [ClaimOid] say.
func Unstable(v string) string {
	switch {
	case v == "":
		return "must not be empty"
	case v != strings.TrimSpace(v):
		return "has a space before or after it; a subject is compared as it is written, so write it as the provider says it"
	case strings.Contains(v, "@"):
		return "looks like an address; it must be the identifier the provider treats as immutable, " +
			"because an address is reassigned and whoever gets it next would be served as this person"
	}

	return ""
}

// WhoseHost answers which tenant serves a name.
func (s *Server) WhoseHost(ctx context.Context, req *app.FrontWhoseHostRequest) (*app.FrontWhoseHostResponse, error) {
	name := Hostname(req.GetHost())
	if name == "" {
		return nil, status.Error(codes.InvalidArgument, "host: which name did they arrive at")
	}

	v, err := s.open.Host().Get(ctx, app.HostGetRequest_builder{
		Ref: app.HostRef_builder{Name: &name}.Build(),
		Select: app.HostSelect_builder{
			Tenant: app.TenantSelect_builder{DateClosed: ptr(true)}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		// `NotFound` unchanged, which is the answer a front door needs: one
		// that carried on with no tenant would look somebody up in whichever
		// one it happened to reach.
		return nil, err
	}

	k, err := pdid.From(v.GetTenant().GetId())
	if err != nil {
		return nil, err
	}

	// A caller of a tenant asks about its own names, for the reason
	// `WhereFrom` below gives: the row is read through no wall, so a caller
	// inside one tenant whose role named this method was answered which tenant
	// claims **any** name, and whether that tenant is closed. Answered in the
	// words of a name nobody claims, and before the closing, which is the
	// other tenant's fact too. A caller held by no tenant is a deployment's
	// key calling as itself, whose list is what it may ask, and is answered
	// about every name as before. The Login App serving the tenants it is told
	// (`login.tenants`) asks as its nominee in each, and is this caller.
	if f, ok := frame.From(ctx); ok && f.Tenant != pdid.Nil && f.Tenant != k {
		return nil, status.Error(codes.NotFound, "Host not found")
	}

	if v.GetTenant().GetDateClosed() != nil {
		// Said rather than hidden. Its people arrive at this name with
		// bookmarks and mail, and *this organisation is closed* is the answer
		// they need -- not a sign-in form that refuses every password, which
		// reads as their own mistake. Nothing past this name answers anyway.
		return nil, status.Error(codes.FailedPrecondition, "this tenant is closed")
	}

	return app.FrontWhoseHostResponse_builder{Tenant: k.Bytes()}.Build(), nil
}

// WhereFrom answers where the people at an address authenticate.
//
// A domain nobody has said anything about answers with an empty provider rather
// than `NotFound`, and that is the opposite of the choice above on purpose:
// there is nothing here a caller could carry on wrongly with, and a front door
// that learns nothing offers whatever it offers everybody. It is also what
// stops this from answering *does this domain exist here*.
func (s *Server) WhereFrom(ctx context.Context, req *app.FrontWhereFromRequest) (*app.FrontWhereFromResponse, error) {
	name := Domain(req.GetAddress())
	if name == "" {
		return nil, status.Error(codes.InvalidArgument, "address: an address, or the domain from one")
	}

	tenant, err := pdid.From(req.GetTenant())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "tenant: %s", err)
	}

	// A caller of a tenant asks about its own. The row is read through no
	// wall, since a front door asks this before anybody is resolved to a
	// person, and the tenant is the request's to say -- so a caller inside one
	// tenant, whose role named this method, was answered how another tenant's
	// people sign in: the row `MailDomain.Get` refuses the same caller (#277).
	// Answered as a domain nobody has said anything about is, and for its
	// reason. A caller held by no tenant is a deployment's key calling as
	// itself, whose list is what it may ask.
	if f, ok := frame.From(ctx); ok && f.Tenant != pdid.Nil && f.Tenant != tenant {
		return app.FrontWhereFromResponse_builder{}.Build(), nil
	}

	v, err := s.open.MailDomain().Get(ctx, app.MailDomainGetRequest_builder{
		Ref: app.MailDomainRef_builder{
			At: app.MailDomainRefByAt_builder{
				Tenant: app.TenantRef_builder{Id: tenant.Bytes()}.Build(),
				Name:   &name,
			}.Build(),
		}.Build(),
		Select: app.MailDomainSelect_builder{Provider: ptr(true)}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return app.FrontWhereFromResponse_builder{}.Build(), nil
		}

		return nil, err
	}

	return app.FrontWhereFromResponse_builder{Provider: v.GetProvider()}.Build(), nil
}

// WhoseAddress is every tenant somebody has this address in, and who they are
// there; `front.proto` says what it is for and what it is not.
//
// # Who may ask
//
// Said positively: a deployment's key as itself -- the frame's actor an
// `ApiKey` and held by no tenant -- or the deployment's own work in process,
// with no frame at all. Not "anybody held by no tenant", which is a rule a
// caller of a kind nobody thought of passes. Everybody else is refused: a
// tenant's key or person, and a deployment key narrowed with `roster-at`,
// which is answered as a holder of one tenant. `admin.addr` serves no
// `FrontService`, so an operator's session never reaches this.
//
// # And recorded
//
// Each holder answered is a row of the access record under their tenant,
// naming whoever asked: an address asked about and answered is a read of
// somebody's, and nothing the schema declares personal is in the answer for
// the record to find by itself. The row keeps no address (`cmd`'s `wordless`
// takes every string out of a request it keeps).
func (s *Server) WhoseAddress(ctx context.Context, req *app.FrontWhoseAddressRequest) (*app.FrontWhoseAddressResponse, error) {
	if f, ok := frame.From(ctx); ok && !deploymentKey(f) {
		return nil, status.Error(codes.PermissionDenied,
			"FrontService/WhoseAddress spans every tenant, so it is answered to a deployment's key as itself and to "+
				"nobody held by a tenant: not a tenant's key or person, and not a deployment key narrowed to one")
	}
	if s.addressed == nil {
		return nil, status.Error(codes.Unimplemented, "this server reads no address across tenants")
	}

	address := Address(req.GetAddress())
	if address == "" {
		return nil, status.Error(codes.InvalidArgument, "address: which address")
	}

	vs, next, err := s.addressed(ctx, address, int(req.GetSize()), req.GetAfter())
	if err != nil {
		return nil, err
	}

	res := app.FrontWhoseAddressResponse_builder{
		Items: make([]*app.FrontAddressee, 0, len(vs)),
		Next:  next,
	}
	for _, v := range vs {
		access.Saw(ctx, access.Subject{Id: v.Holder, Tenant: v.Tenant})
		res.Items = append(res.Items, app.FrontAddressee_builder{
			Tenant: v.Tenant.Bytes(),
			Holder: v.Holder.Bytes(),
			Proved: v.Proved,
		}.Build())
	}

	return res.Build(), nil
}

// deploymentKey is whether a frame is a deployment's key calling as itself:
// its actor is an `ApiKey`'s row and it is held by no tenant. The domain is
// read from the registry by the message's name, since the constant is in a
// generated package this one may not import; where nothing registered it,
// nobody is one.
func deploymentKey(f *frame.Frame) bool {
	d, ok := pdid.Lookup(string((&app.ApiKey{}).ProtoReflect().Descriptor().FullName()))

	return ok && f.Tenant.IsZero() && !f.Actor.IsZero() && f.Actor.Domain() == d
}

func ptr[T any](v T) *T { return &v }

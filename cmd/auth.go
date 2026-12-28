package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/lesomnus/z"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/grpcx"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/pd"
)

// Resolver turns a claim into the frame a request is served in.
//
// It is the app's and not payday's, and this is the whole of why: looking
// somebody up is a query against servers generated from this app's schema, and
// payday has no name for them. What payday supplies is the interface and the
// interceptor that uses it -- and the rule that what comes back is a row read
// from the database rather than one the caller described.
//
// It reads through the server the wall was never installed on. Working out who
// is calling happens **before** there is anybody to be walled by, so a resolver
// behind the wall would be asking a question whose answer it needs in order to
// ask it.
// `keyrows` is the control plane, or nil for a deployment that has none. It is
// what makes an api-key identifier a **row that exists** rather than a shape a
// caller can write down; see [keyed].
func Resolver(s app.Server, keyrows app.Server) auth.Resolver {
	return auth.ResolverFunc(func(ctx context.Context, id auth.Identity) (*frame.Frame, error) {
		f, ok, err := keyed(ctx, keyrows, id)
		if err != nil {
			return nil, err
		}
		if ok {
			return f, nil
		}

		ref, err := refOf(id)
		if err != nil {
			return nil, err
		}

		v, err := s.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: ref,
			// The tenant travels with the actor, since almost every rule about
			// a request is about the tenant it is from.
			Select: app.HolderSelect_builder{
				All:    z.Ptr(true),
				Tenant: app.TenantSelect_builder{All: z.Ptr(true)}.Build(),
			}.Build(),
		}.Build())
		if err != nil {
			if status.Code(err) == codes.NotFound {
				// A credential that names nobody who is here is a **bad**
				// credential and not a missing one, which is what
				// `auth.Resolver` asks for -- and the difference is what a
				// client is told to do about it. NotFound is a client that
				// retries the same call and keeps failing; Unauthenticated is
				// one that goes and authenticates again, which is right,
				// because a session held by somebody who has since been erased
				// is exactly this case.
				return nil, fmt.Errorf("%w: %s", auth.ErrNoCredential, err)
			}

			return nil, err
		}

		if v.GetDateDisabled() != nil {
			// Somebody who is not to sign in is somebody whose credential from
			// yesterday does not work either, and this is the one place that
			// covers both -- a session, a tenant key and a delegation all
			// arrive here, because each of them resolves to a holder.
			//
			// Answered as `ErrNoCredential`, which is the same answer an erased
			// holder gets and for the same reason: the client that hears it
			// goes and authenticates again rather than retrying, and a person
			// who has been suspended will find out from the thing that refuses
			// to sign them in.
			return nil, fmt.Errorf("%w: this holder is disabled", auth.ErrNoCredential)
		}
		if !v.InWindow(time.Now()) {
			return nil, fmt.Errorf("%w: outside this holder's access period", auth.ErrNoCredential)
		}
		if v.GetTenant().GetDateClosed() != nil {
			// The same refusal one level up, and for the same reason it is
			// here: a session, a tenant key, a delegation and a nomination into
			// the tenant all resolve to one of its people, so this is the one
			// place that shuts every one of them when the tenant closes.
			return nil, fmt.Errorf("%w: this tenant is closed", auth.ErrNoCredential)
		}

		actor, err := pdid.From(v.GetId())
		if err != nil {
			return nil, err
		}
		tenant, err := pdid.From(v.GetTenant().GetId())
		if err != nil {
			return nil, err
		}

		// A call made through a delegation carries the delegation as its row,
		// and the person inside it: see [delegated].
		var row proto.Message = v
		var by *frame.Principal
		var methods []string
		through, ok := keys.Through(id)
		if ok {
			d, err := delegated(ctx, s, through, v)
			if err != nil {
				return nil, err
			}
			row = d
			methods = d.GetMethods()
			if by, err = presenter(ctx, s, d); err != nil {
				return nil, err
			}
		}

		// The grant is not set here. The interceptor takes it from the
		// credential rather than from whatever a resolver felt like answering,
		// so a resolver cannot widen a token by forgetting.
		served := frame.New(actor, tenant, frame.Grant{}).WithRow(row)
		if by != nil {
			// Both parties, and the delegation between them, which is what the
			// trail writes of the call: the person as the actor, whoever
			// presented the delegation as the caller, and the delegation as the
			// reference (`caller_id`, `caller_tenant_id`, `presence`).
			//
			// **Recorded and not asked** (`Delegated`, payday#285). The caller
			// is a front door or an app given nothing of its own for the
			// person on purpose: what it may do for them is the delegation,
			// and `keys.Acting` has already held the call to it -- issued to
			// this caller, these methods, this end -- before anything here was
			// asked. Asked as a second party it would have to hold everything
			// its people do through it, and who may do what is the person's,
			// as it was before the caller was on the frame.
			served.Caller = by
			served.Presence = "roster-as:" + through.String()
			served.Delegated = true

			// And what the delegation covers, which payday holds every
			// method it decides for a delegated call to (`gate.Covered`):
			// the one gRPC dispatched, unary or stream. Its own list, as the
			// row holds it, by the rule the credential's grant reads it by
			// (`frame.Covers`) -- so this says what `keys.Acting` already
			// narrowed the grant to, and a delegated call is answered as it
			// was. Left unset, payday refuses every delegated call.
			served.Covers = covers(methods)
		}

		return served, nil
	})
}

// untilHolderExpires follows auth.InterceptorStream. That interceptor
// limits a stream to its credential. The holder's end is independent and
// may come first, even on a call made with a certificate or a cookie.
// Resolver has already read the row. AskedAgain covers a later change.
func untilHolderExpires(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	var h *app.Holder
	if f, ok := frame.From(ss.Context()); ok {
		switch v := f.Row.(type) {
		case *app.Holder:
			h = v
		case *app.Delegation:
			h = v.GetHolder()
		}
	}
	end := h.GetDateExpired()
	if end == nil {
		return next(srv, ss)
	}

	remaining := time.Until(end.AsTime())
	if remaining <= 0 {
		return pderr.Refusef(pderr.CredentialExpired, "%s", auth.ErrExpired)
	}
	ctx, cancel := context.WithCancelCause(ss.Context())
	defer cancel(nil)
	timer := time.AfterFunc(remaining, func() { cancel(auth.ErrExpired) })
	defer timer.Stop()
	err := next(srv, grpcx.StreamWithContext(ss, ctx))
	if errors.Is(context.Cause(ctx), auth.ErrExpired) {
		return pderr.Refusef(pderr.CredentialExpired, "%s", auth.ErrExpired)
	}
	return err
}

// delegated is the row of a call made through a delegation: the delegation,
// as the database holds it, with `who` -- the person it is about, as just read
// -- as its holder.
//
// # Why a rule needs it
//
// A delegation is a front door acting for somebody, and one verb is taken only
// that way: `IdentityService/Attest`, which writes what the front door saw a
// provider say, on the word of an app that holds the verb across the tenant
// (`server/core`, `identity.go`). So a rule has to be told that a call came
// through a delegation and whom it was issued to. The frame says who the call
// is about; `frame.Frame.Row` is the one thing on it that is the app's to
// fill and payday's to leave alone, so the delegation is put there, and a row
// that is a person's is still reachable as its holder.
//
// Which delegation is [keys.Through]'s to say, and it says what `keys.Acting`
// checked: nothing a caller writes reaches it. It is read here rather than
// carried, as the person is, so a delegation erased since is nobody's, and one
// about somebody other than who the call resolved to is refused rather than
// believed.
func delegated(ctx context.Context, s app.Server, through pdid.Id, who *app.Holder) (*app.Delegation, error) {
	v, err := s.Delegation().Get(ctx, app.DelegationGetRequest_builder{
		Ref: app.DelegationRef_builder{Id: through.Bytes()}.Build(),
		Select: app.DelegationSelect_builder{
			IssuedTo: z.Ptr(true),
			Methods:  z.Ptr(true),
			Holder:   app.HolderSelect_builder{}.Build(),
		}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return nil, fmt.Errorf("%w: no such delegation", auth.ErrNoCredential)
	}
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(v.GetHolder().GetId(), who.GetId()) {
		return nil, fmt.Errorf("%w: a delegation of somebody else", auth.ErrNoCredential)
	}

	v.SetHolder(who)

	return v, nil
}

// covers is `frame.Frame.Covers` for a delegation listing `methods`: a method
// one of them covers (`frame.Covers`), each entry a name or a pattern. An empty
// list covers nothing, as it allows nothing in the grant.
//
// The list is cloned, so what the frame answers is the delegation as it was
// read, whatever later holds the slice.
func covers(methods []string) func(string) bool {
	methods = slices.Clone(methods)
	return func(method string) bool {
		return slices.ContainsFunc(methods, func(m string) bool { return frame.Covers(m, method) })
	}
}

// presenter is the caller a delegation was presented by: the holder, or the
// deployment key, it was issued to -- which `keys.Acting` compared with whoever
// presented it, so `issued_to` is that caller and no claim of the request's.
//
// A holder is read with its tenant, past the wall as the person is. A
// deployment key presenting as itself is no holder of any tenant (`keyed`
// frames one with none), and is named by the key's row; one narrowed with
// `roster-at` presents as the holder its tenant nominated, which is that
// holder here.
func presenter(ctx context.Context, s app.Server, d *app.Delegation) (*frame.Principal, error) {
	who, err := pdid.From(d.GetIssuedTo())
	if err != nil {
		return nil, fmt.Errorf("%w: a delegation issued to nobody", auth.ErrNoCredential)
	}
	if who.Domain() == pd.ApiKeyDomain {
		return &frame.Principal{Actor: who}, nil
	}

	h, err := s.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Id: who.Bytes()}.Build(),
		Select: app.HolderSelect_builder{
			Tenant:      app.TenantSelect_builder{}.Build(),
			DateStarted: z.Ptr(true), DateExpired: z.Ptr(true),
		}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return nil, fmt.Errorf("%w: the caller a delegation was issued to is nobody here", auth.ErrNoCredential)
	}
	if err != nil {
		return nil, err
	}
	if !h.InWindow(time.Now()) {
		return nil, fmt.Errorf("%w: the caller is outside its access period", auth.ErrNoCredential)
	}
	at, err := pdid.From(h.GetTenant().GetId())
	if err != nil {
		return nil, err
	}

	return &frame.Principal{Actor: who, Tenant: at, Name: h.GetAlias()}, nil
}

// refOf is the claim as a reference: an identifier when the credential named
// one, and otherwise the pair that names a holder inside a tenant.
func refOf(id auth.Identity) (*app.HolderRef, error) {
	if id.Id != "" {
		k, err := pdid.Parse(id.Id)
		if err != nil {
			return nil, fmt.Errorf("%w: %s", auth.ErrNoCredential, err)
		}

		return app.HolderRef_builder{Id: k.Bytes()}.Build(), nil
	}
	if id.Tenant == "" || id.Alias == "" {
		return nil, fmt.Errorf("names nobody: %w", auth.ErrNoCredential)
	}

	return app.HolderRef_builder{
		Slug: app.HolderRefBySlug_builder{
			Alias:  z.Ptr(id.Alias),
			Tenant: app.TenantRef_builder{Alias: z.Ptr(id.Tenant)}.Build(),
		}.Build(),
	}.Build(), nil
}

// keyed is the frame of a caller that is an **API key** rather than a person,
// and false for one that is not.
//
// # It reads the row, and it used to not
//
// A `pdid` carries its domain, so an identifier says what kind of thing it
// names -- and for a while that was the whole of the test. It was wrong, and
// the way it was wrong is worth leaving written down.
//
// What the policy does with a key is hand it `frame.Everything`: a key belongs
// to the deployment and the deployment is every tenant in it. So "this is a
// key" was a claim worth more than any other a credential could make, and it
// was the one claim nothing checked -- an identifier is sixteen bytes, its
// domain is one of them, and under `auth.Plain` a caller writes their own. A
// forged one named no row in any database, was minted by nobody, could be
// revoked by nobody, and read every tenant. Found by writing it; nothing
// refused, nothing logged.
//
// It is the case `ApiKey`'s own comment warns about -- *a privilege held by
// being a particular row can be neither revoked nor narrowed* -- one step
// worse, because there was no row.
//
// So a key is a row that exists or it is not a key. `keys` is the control
// plane, and a deployment without one has no keys at all: there is nothing an
// api-key identifier could name, so it names nobody rather than naming the
// deployment.
//
// # What it costs
//
// A second read of a row `keys.Store` looked up moments earlier, on the key
// path only. It is paid rather than avoided because the alternatives are worse:
// a field on `auth.Identity` saying "the store vouched for this" is a field
// some handler could one day fill from what a caller sent, and whether the
// one that answered a request was that handler is a fact about how the chain
// happened to be wired. Reading the row is the only answer that does not
// depend on it. (`Authority` is such a field and is read for one thing, by
// [delegated]: which delegation a call came through, which only `keys.Acting`
// says, and whose row is read here all the same.)
//
// # What the frame says
//
//   - the **actor is the key**, not the service it hangs off. So the trail
//     names which key asked, revoking it is a delete, and no person-row grants
//     anything -- which is the case `frame.Everything` warns about, where a
//     privilege held by being a particular row can be neither revoked nor
//     narrowed.
//   - **no tenant**, because there is not one. A key belongs to the deployment
//     and the deployment is every tenant in it.
//   - and **no scope**, because a resolver does not decide one. `gate.Decide`
//     overwrites whatever is here with what the policy answers -- see
//     [Policy], which is where a key's `frame.Everything` actually comes from.
//
// Setting it here looked right and was silently discarded: without a policy the
// gate answers `frame.Only(f.Tenant)`, and this frame's tenant is nil, so the
// scope became one tenant that does not exist and every read found nothing.
// `frame.Frame.Scope` says as much -- *worked out by whatever holds the rules
// about who may see whom, which runs after this*.
//
// What narrows a key is the **grant** in any case: the list of methods on its
// row, applied by the interceptor, which a resolver cannot widen.
func keyed(ctx context.Context, keys app.Server, id auth.Identity) (*frame.Frame, bool, error) {
	if id.Id == "" {
		return nil, false, nil
	}

	k, err := pdid.Parse(id.Id)
	if err != nil || k.Domain() != pd.ApiKeyDomain {
		return nil, false, nil
	}

	if keys == nil {
		// No control plane, so no keys. Refused rather than passed over: the
		// caller named something, and letting it fall through would resolve an
		// api-key identifier against the holders, where it finds nobody and
		// says so in a way that reads as a missing person.
		return nil, false, fmt.Errorf("%w: this deployment has no keys", auth.ErrNoCredential)
	}

	// A key can be the actor even when the identity did not come from
	// keys.Store. Its owner must still be in the access period.
	key, err := keys.ApiKey().Get(ctx, app.ApiKeyGetRequest_builder{
		Ref: app.ApiKeyRef_builder{Id: k.Bytes()}.Build(),
		Select: app.ApiKeySelect_builder{
			Holder: app.HolderSelect_builder{DateStarted: z.Ptr(true), DateExpired: z.Ptr(true)}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, false, fmt.Errorf("%w: no such key", auth.ErrNoCredential)
		}

		return nil, false, err
	}

	if !key.GetHolder().InWindow(time.Now()) {
		return nil, false, fmt.Errorf("%w: no such key", auth.ErrNoCredential)
	}

	// The grant is deliberately not set here. `auth.Interceptor` takes it from
	// the credential rather than from whatever a resolver felt like answering,
	// which is what stops a resolver widening a key by being generous.
	return frame.New(k, pdid.Nil, frame.Grant{}), true, nil
}

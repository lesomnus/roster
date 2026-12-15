package keys

import (
	"context"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/frame"

	app "github.com/lesomnus/roster/rstr"
)

// Renounce is the one method a key may call whatever its list names: ending
// itself (`ApiKeyService/Renounce`).
//
// # The one exception to *a credential narrows and never widens*
//
// A key calls what its list names of what its holder holds, and payday
// refuses a method its grant does not name before the gate is asked. So a
// terminal handed a key at its sign-in could not end that key at its sign-out
// unless the key had been minted naming a verb that ends keys -- and then it
// named the key by an identifier, which is a verb that could be pointed at
// another of the person's keys. Ending yourself hands nobody anything: what a
// key loses by it is itself, and the request names nobody. So [Store] puts
// this method beside the key's own in the grant it answers, and `cmd.Policy`
// waives a binding for it, as it does for `AuthService/SignOut`; those are the
// two places it is made.
//
// # And it shows nowhere else
//
// The grant is read for more than whether a call may be made: what a key is
// shown as holding (`MeService/Get`), and what it may hand on in a delegation
// it mints. A key that does not name this method holds it there no more than
// before, and its stored `methods` do not change. Each of those reads the
// grant through [Named], which takes the exception off again.
const Renounce = app.ApiKeyService_Renounce_FullMethodName

// grantOfKey is what a key presented to roster may call: what its list names,
// and [Renounce] after it, last, where [Named] finds it.
//
// Put there even where the list names it already, so that taking the last one
// off always leaves what the list said.
func grantOfKey(methods []string) frame.Grant {
	vs := make([]string, 0, len(methods)+1)
	vs = append(vs, methods...)

	return frame.Whole().To(append(vs, Renounce)...)
}

// Named is a frame's grant as its credential named it: a key's ([Store]'s,
// read as the bearer) without the [Renounce] that [grantOfKey] put beside its
// list, and anything else's as it is.
//
// Everything that reads the grant to say what a credential holds or may hand
// on reads it here; only payday's own check of the call reads it whole.
func Named(f *frame.Frame) frame.Grant {
	if f == nil {
		return frame.Grant{}
	}

	g := f.Grant
	if f.Caller != nil || f.Authentication.Method != auth.MethodBearer || g.AnyAction() {
		return g
	}

	vs := g.Actions()
	if n := len(vs); n > 0 && vs[n-1] == Renounce {
		return g.To(vs[:n-1]...)
	}

	return g
}

// Renounced is the key a call of [Renounce] ends: the row of the tenant's key
// (`rt_`) presented as the bearer, which the frame names
// (`frame.Frame.CredentialId`).
//
// # Read off the headers, as [Authenticated] reads them
//
// The frame names the credential's row and not its kind: an `rt_`, an `rk_`
// as itself or answered as a nominated holder (`roster-at`), and the key
// beside a delegation each answer the identifier of a key's row. So which
// kind the call came with is read again from what it carried, in the order
// the chain reads it: `roster-as` first ([Acting]), then the one key in
// `authorization` ([bearerOf]), and a session's cookie after both.
//
//   - A delegation is refused, naming `DelegationService/Revoke`: what admitted
//     the call as the person is the delegation, and ending the key beside it
//     is ending the app's.
//   - A deployment's key, as itself or answered as a nominated holder, is
//     refused: it is the deployment's, and ended where it was made.
//   - A console's session is refused, naming `AuthService/SignOut`.
//
// Each is `FailedPrecondition`: the call is understood and the credential it
// came with is not one this ends. A call with no frame is `Unauthenticated`,
// as any is.
func Renounced(ctx context.Context) ([]byte, error) {
	f, ok := frame.From(ctx)
	if !ok || f.Actor.IsZero() {
		return nil, status.Error(codes.Unauthenticated, "who is asking?")
	}

	md, _ := metadata.FromIncomingContext(ctx)
	if len(md.Get(HeaderActing)) > 0 {
		return nil, status.Error(codes.FailedPrecondition,
			"this call came through a delegation, which is not a key to renounce: DelegationService/Revoke ends a delegation")
	}

	token, ok := bearerOf(md)
	switch {
	case ok && strings.HasPrefix(token, PrefixDeployment):
		return nil, status.Error(codes.FailedPrecondition,
			"a deployment's key is not renounced: it is the deployment's, and is ended where it was made")

	case ok && strings.HasPrefix(token, PrefixTenant):
		id := f.CredentialId()
		if len(id) == 0 {
			// [Store] names the row of every key it answers, so this is a
			// frame something else made.
			return nil, status.Error(codes.FailedPrecondition, "this call does not say which key it came with")
		}

		return id, nil

	case f.Authentication.Method == authsession.Method:
		return nil, status.Error(codes.FailedPrecondition,
			"this call came with a console's session, which is not a key to renounce: AuthService/SignOut ends a session")
	}

	return nil, status.Error(codes.FailedPrecondition,
		"this call came with no key of a tenant's to renounce")
}

package relay_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/relay"
	"github.com/lesomnus/roster/rstr"
)

const (
	loft = "loft"
	get  = "/loft.AssetService/Get"
)

// place is where the person signed in is, for a test that asks no roster.
type place struct{ tenant pdid.Id }

// signedIn is the app's session naming `who`.
func (p place) signedIn(who pdid.Id) func(context.Context) (pdid.Id, pdid.Id, error) {
	return func(context.Context) (pdid.Id, pdid.Id, error) { return who, p.tenant, nil }
}

func serves(t testing.TB, c relay.Config) rstr.ApiKeyServiceServer {
	t.Helper()
	r, err := relay.New(c)
	require.NoError(t, err)

	return r.ApiKeys()
}

func theKey(id []byte) *rstr.ApiKeyRef { return rstr.ApiKeyRef_builder{Id: id}.Build() }

func list(fs ...*rstr.ApiKeyFilter) *rstr.ApiKeyListRequest {
	return rstr.ApiKeyListRequest_builder{Filters: fs}.Build()
}

// TestTheMethodsAreTheFourPartsInOrder: with nothing twice.
func TestTheMethodsAreTheFourPartsInOrder(t *testing.T) {
	x := require.New(t)
	x.Equal(slices.Concat(relay.ApiKeysMethods, relay.MintingMethods, relay.HoldersMethods, relay.EmailsMethods), relay.Methods)
	x.Len(slices.Compact(slices.Sorted(slices.Values(relay.Methods))), len(relay.Methods))
}

// each is every method served, asked about the key `id`.
func each(ctx context.Context, keys rstr.ApiKeyServiceServer, id []byte) map[string]error {
	_, l := keys.List(ctx, list())
	_, g := keys.Get(ctx, rstr.ApiKeyGetRequest_builder{Ref: theKey(id)}.Build())
	_, r := keys.Revoke(ctx, rstr.ApiKeyRevokeRequest_builder{Ref: theKey(id)}.Build())

	return map[string]error{"List": l, "Get": g, "Revoke": r}
}

// silent is a roster that takes a call and says nothing until it ends, or
// answers `err` where there is one.
type silent struct {
	grpc.ClientConnInterface
	err error
}

func (s silent) Invoke(ctx context.Context, _ string, _, _ any, _ ...grpc.CallOption) error {
	if s.err != nil {
		return s.err
	}
	<-ctx.Done()

	return status.FromContextError(ctx.Err()).Err()
}

// TestARosterThatCouldNotBeAskedIsSaidInOneSentence: one that is not there, one
// that does not answer in [relay.Wait] and an `As` that failed are each
// `Unavailable`, with nothing of where roster is dialed; and a call whose caller
// left is the caller's doing.
func TestARosterThatCouldNotBeAskedIsSaidInOneSentence(t *testing.T) {
	relay.ShortenWait(t, 20*time.Millisecond)
	id := pdid.New(pdid.Domain(14)).Bytes()
	as := func(ctx context.Context) (context.Context, error) { return ctx, nil }
	who := place{tenant: pdid.New(pdid.Domain(1))}.signedIn(pdid.New(pdid.Domain(2)))
	noKey := errors.New("the key file is gone")
	for name, c := range map[string]relay.Config{
		"not there":      {Conn: silent{err: status.Error(codes.Unavailable, "dial tcp 10.0.0.7:8080: connection refused")}, As: as},
		"says nothing":   {Conn: silent{}, As: as},
		"no key to call": {Conn: silent{}, As: func(context.Context) (context.Context, error) { return nil, noKey }},
	} {
		c.Who, c.App = who, loft
		for method, err := range each(t.Context(), serves(t, c), id) {
			require.ErrorIs(t, err, relay.ErrUnreachable, "%s: %s", name, method)
			require.Equal(t, codes.Unavailable, status.Code(err), "%s: %s", name, method)
			require.Equal(t, relay.ErrUnreachable.Error(), status.Convert(err).Message(), "%s: %s", name, method)
			require.Equal(t, name == "no key to call", errors.Is(err, noKey), "%s: %s", name, method)
		}
	}

	left, cancel := context.WithCancel(t.Context())
	cancel()
	for method, err := range each(left, serves(t, relay.Config{Conn: silent{}, As: as, Who: who, App: loft}), id) {
		require.Equal(t, codes.Canceled, status.Code(err), method)
		require.NotErrorIs(t, err, relay.ErrUnreachable, method)
	}
}

// TestWhatIsNotServedIsUnimplemented: a key is minted by the person, and an app
// is not them; nor is anything else of the service here.
func TestWhatIsNotServedIsUnimplemented(t *testing.T) {
	keys := serves(t, relay.Config{
		Conn: silent{}, App: loft,
		As:  func(ctx context.Context) (context.Context, error) { return ctx, nil },
		Who: place{}.signedIn(pdid.New(pdid.Domain(2))),
	})
	ctx := t.Context()
	_, issue := keys.Issue(ctx, &rstr.ApiKeyIssueRequest{})
	_, add := keys.Add(ctx, &rstr.ApiKeyAddRequest{})
	_, patch := keys.Patch(ctx, &rstr.ApiKeyPatchRequest{})
	_, erase := keys.Erase(ctx, &rstr.ApiKeyRef{})
	_, renounce := keys.Renounce(ctx, &rstr.ApiKeyRenounceRequest{})
	for name, err := range map[string]error{"Issue": issue, "Add": add, "Patch": patch, "Erase": erase, "Renounce": renounce} {
		require.Equal(t, codes.Unimplemented, status.Code(err), name)
	}
}

// TestARelayIsNotMadeOfHalfAConfig: each of the four is needed, and the refusal
// names the one that is not there.
func TestARelayIsNotMadeOfHalfAConfig(t *testing.T) {
	for name, without := range map[string]func(*relay.Config){
		"Conn": func(c *relay.Config) { c.Conn = nil },
		"As":   func(c *relay.Config) { c.As = nil },
		"Who":  func(c *relay.Config) { c.Who = nil },
		"App":  func(c *relay.Config) { c.App = "" },
	} {
		c := relay.Config{
			Conn: silent{}, App: loft,
			As:  func(ctx context.Context) (context.Context, error) { return ctx, nil },
			Who: place{}.signedIn(pdid.New(pdid.Domain(2))),
		}
		_, err := relay.New(c)
		require.NoError(t, err)
		without(&c)
		_, err = relay.New(c)
		require.ErrorContains(t, err, "relay: "+name+":")
	}
}

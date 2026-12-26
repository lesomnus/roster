package relay_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/relay"
	"github.com/lesomnus/roster/rstr"
)

func relays(t testing.TB, c relay.Config) *relay.Relay {
	t.Helper()
	r, err := relay.New(c)
	require.NoError(t, err)

	return r
}

// TestNothingElseOfAPersonIsServed: nobody else's row, and no write.
func TestNothingElseOfAPersonIsServed(t *testing.T) {
	r := relays(t, relay.Config{
		Conn: silent{}, App: loft,
		As:  func(ctx context.Context) (context.Context, error) { return ctx, nil },
		Who: place{}.signedIn(pdid.New(pdid.Domain(2))),
	})
	ctx := t.Context()
	_, list := r.Holders().List(ctx, &rstr.HolderListRequest{})
	_, update := r.Holders().Update(ctx, &rstr.HolderUpdateRequest{})
	_, portray := r.Holders().Portray(ctx, &rstr.HolderPortrayRequest{})
	_, claim := r.Emails().Claim(ctx, &rstr.EmailClaimRequest{})
	_, get := r.Emails().Get(ctx, &rstr.EmailGetRequest{})
	for name, err := range map[string]error{
		"HolderService/List": list, "HolderService/Update": update, "HolderService/Portray": portray,
		"EmailService/Claim": claim, "EmailService/Get": get,
	} {
		require.Equal(t, codes.Unimplemented, status.Code(err), name)
	}
}

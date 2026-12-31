package account_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/account"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
)

// browserOf is a browser with erin signed in at it.
func browserOf(t *testing.T, d *deployment) *browser {
	t.Helper()
	her := d.browser(t, "contoso.test")
	code, body := her.do(t, http.MethodPost, "/session", `{"alias":"erin","password":"correct horse battery staple"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	require.Equal(t, http.StatusNoContent, code, body)

	return her
}

// terminalOf is a terminal erin signed in for loft, by its key.
func terminalOf(t *testing.T, d *deployment, her *browser, name string) string {
	t.Helper()
	x := require.New(t)
	term := d.browser(t, "contoso.test")
	device, user := scopedTerminal(t, term, `{"name":"`+name+`","app":"loft","sign_in":true}`)
	code, body := her.do(t, http.MethodPost, "/device/approve", `{"user_code":"`+user+`"}`, nil)
	x.Equal(http.StatusOK, code, body)
	code, body = asked(t, term, device)
	x.Equal(http.StatusOK, code, body)
	var got struct{ Token string }
	x.NoError(json.Unmarshal([]byte(body), &got))

	return got.Token
}

func ends(t *testing.T, d *deployment, authorization string) (int, string) {
	t.Helper()

	return d.browser(t, "contoso.test").do(t, http.MethodPost, "/device/end", "", func(r *http.Request) {
		if authorization != "" {
			r.Header.Set("Authorization", authorization)
		}
	})
}

// TestATerminalSignsOutAtTheFrontDoor: the key presented is ended, it and no
// other, and saying so again is the same answer.
func TestATerminalSignsOutAtTheFrontDoor(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited(), terminal)
	mints(t, d)
	_, asLoft := appOfTerminals(t, d)
	her := browserOf(t, d)

	conn, err := grpc.NewClient(d.grpc, grpc.WithTransportCredentials(insecure.NewCredentials()))
	x.NoError(err)
	t.Cleanup(func() { conn.Close() })
	introspect := func(token string) (*pdpb.TokenIntrospectResponse, error) {
		return pdpb.NewTokenServiceClient(conn).Introspect(
			metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+asLoft),
			pdpb.TokenIntrospectRequest_builder{Token: token}.Build())
	}

	laptop, desktop := terminalOf(t, d, her, "laptop"), terminalOf(t, d, her, "desktop")
	v, err := introspect(laptop)
	x.NoError(err)
	x.True(v.GetSignIn(), "a terminal's key does not say it is a sign-in")

	code, body := ends(t, d, "Bearer "+laptop)
	x.Equal(http.StatusNoContent, code, body)
	x.Empty(body)
	_, err = introspect(laptop)
	x.Equal(codes.NotFound, status.Code(err), "the key outlived its sign-out: %v", err)
	_, err = introspect(desktop)
	x.NoError(err, "another terminal was signed out")

	code, body = ends(t, d, "Bearer "+laptop)
	x.Equal(http.StatusNoContent, code, "ended already: %s", body)

	// The name is free for the next sign-in there.
	terminalOf(t, d, her, "laptop")

	// And a key of roster's own, which `roster sign-in` leaves, the same way.
	token, sum, err := keys.Mint(keys.PrefixTenant)
	x.NoError(err)
	added, err := d.ungated.ApiKey().Add(context.Background(), rstr.ApiKeyAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: d.erin}.Build(), Alias: "rosters", Secret: sum, Methods: []string{"/roster.MeService/Get"},
	}.Build())
	x.NoError(err)
	code, body = ends(t, d, "Bearer "+token)
	x.Equal(http.StatusNoContent, code, body)
	_, err = d.ungated.ApiKey().Get(context.Background(), rstr.ApiKeyGetRequest_builder{Ref: rstr.ApiKeyRef_builder{Id: added.GetId()}.Build()}.Build())
	x.Equal(codes.NotFound, status.Code(err))
}

// TestASignOutIsToldNothingOfAStringThatWasNeverAKey: it is no key, as an
// ended one is, and what is not a tenant's key at all is `401` and handed to
// nobody. Nor does it need `account.terminal`: turned off, a terminal signed
// in before is still signed out.
func TestASignOutIsToldNothingOfAStringThatWasNeverAKey(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())

	never, _, err := keys.Mint(keys.PrefixTenant)
	x.NoError(err)
	code, body := ends(t, d, "Bearer "+never)
	x.Equal(http.StatusNoContent, code, body)

	const renounce = "/roster.ApiKeyService/Renounce"
	asked := len(d.askedOf(renounce))
	x.NotZero(asked, "the control: a key is asked about")
	for _, v := range []string{"", "Bearer", "Bearer ", "Basic eDp5", "Bearer rk_abc", "Bearer rd_abc", "Bearer a.b.c", never} {
		code, body := ends(t, d, v)
		x.Equal(http.StatusUnauthorized, code, "%q: %s", v, body)
	}
	x.Len(d.askedOf(renounce), asked, "a string that is no tenant's key was sent to roster")
}

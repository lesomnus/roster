package relay_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"github.com/lesomnus/payday/auth"

	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/terminal"
)

// TestAKeyAPageMakesIsNoSignInAndATerminalsIs: both name nothing and are for
// one app, approved by one person at one front door, and what tells them apart
// is what the begin said. The page's is a script's: it opens nothing at the
// app's server and goes on when its person signs out everywhere. The terminal's
// is its person there, and ends with it.
func TestAKeyAPageMakesIsNoSignInAndATerminalsIs(t *testing.T) {
	x := require.New(t)
	p := minted(t, nil, rostertest.Allow(relying.ApiMethods...), rostertest.Serves("/loft.*/*"))
	// A handler of its own at each asking, since one keeps an answer a while.
	calls := func(token string) (auth.Identity, error) {
		h, err := relying.Api(t.Context(), relying.ApiConfig{Conn: p.Dial(t), As: p.As})
		x.NoError(err)

		return h.Handle(metadata.NewIncomingContext(t.Context(), metadata.Pairs(auth.Header, auth.BearerScheme+" "+token)))
	}

	b := p.begin(t, p.kim, `{"name":"script"}`)
	p.account.Approve(t, b.UserCode, p.kim)
	v := p.poll(p.kim, b.Handle)
	x.Equal(http.StatusOK, v.code)
	script := v.Token

	// Approved second: the approval signs them in by a password issued them now,
	// which ends the sign-ins made before it.
	term := terminal.Account{At: p.account.At, Http: p.account.Http}
	c, err := term.Begin(t.Context(), terminal.Asking{Name: "laptop", App: loft, SignIn: true})
	x.NoError(err)
	p.account.Approve(t, c.UserCode, p.kim)
	laptop, err := term.Poll(t.Context(), c.DeviceCode)
	x.NoError(err)

	keys := p.keysOf(t, p.kim)
	x.False(keys["script"].GetSignIn())
	x.True(keys["laptop"].GetSignIn())

	id, err := calls(script)
	x.NoError(err)
	x.Equal(p.kim.String(), id.Id)
	x.False(id.Grant.Allows(get), "a script's key that names nothing was taken as its person, who holds this")
	id, err = calls(laptop)
	x.NoError(err)
	x.Equal(p.kim.String(), id.Id)
	x.True(id.Grant.AnyAction())

	p.e.SignOutEverywhere(t, p.kim)
	_, err = calls(script)
	x.NoError(err, "a script's key was ended by a sign-out")
	_, err = calls(laptop)
	x.ErrorIs(err, auth.ErrUnknownToken)
}

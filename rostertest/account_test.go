package rostertest_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/terminal"
)

// aTerminal is roster with the app installed, serving `/loft.*/*` and asking
// roster what a key for it is, and the account app in front of it -- and a
// terminal of the app's at the account app, as `terminal` reaches it.
func aTerminal(t *testing.T) (*rostertest.External, *rostertest.Account, terminal.Account) {
	t.Helper()
	e := rostertest.NewExternal(t,
		rostertest.Allow(pdpb.TokenService_Introspect_FullMethodName),
		rostertest.Serves("/loft.*/*"))
	a := e.Account(t)

	return e, a, terminal.Account{At: a.At, Http: a.Http}
}

// asking is a key for the app, which Kim may be allowed once she holds `get`
// there.
var asking = terminal.Asking{Name: "laptop", App: "relying", Allow: []string{get}}

// TestATerminalSomebodyApprovesWaitsForAKeyRosterAnswersForAsThem: a terminal
// begins at the account app, Kim approves the code at its page, and the wait
// ends in a key roster answers the app for, as hers and allowing what was
// asked.
func TestATerminalSomebodyApprovesWaitsForAKeyRosterAnswersForAsThem(t *testing.T) {
	x := require.New(t)
	e, a, term := aTerminal(t)
	e.Bind(t, e.Role(t, "staff", get), e.Kim, nil)

	b, err := term.Begin(t.Context(), asking)
	x.NoError(err)
	a.Approve(t, b.UserCode, e.Kim)

	// Answered already, so the first poll is the one that carries it: no need
	// to wait the interval the account app said.
	b.Interval = 10 * time.Millisecond
	key, err := term.Wait(t.Context(), b)
	x.NoError(err)

	as, err := e.As(t.Context())
	x.NoError(err)
	said, err := pdpb.NewTokenServiceClient(e.Dial(t)).Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: key}.Build())
	x.NoError(err)
	x.Equal(e.Kim.Bytes(), said.GetId(), "a key of hers")
	x.Equal([]string{get}, said.GetGrant().GetActions(), "allowing what the terminal asked")
}

// TestATerminalSomebodyDeniesWaitsForTheirNo: Kim says no at the account
// app's page, and the wait ends in it.
func TestATerminalSomebodyDeniesWaitsForTheirNo(t *testing.T) {
	x := require.New(t)
	e, a, term := aTerminal(t)

	b, err := term.Begin(t.Context(), asking)
	x.NoError(err)
	a.Deny(t, b.UserCode, e.Kim)

	b.Interval = 10 * time.Millisecond
	_, err = term.Wait(t.Context(), b)
	x.ErrorIs(err, terminal.ErrDenied)
}

// TestATerminalNobodyAnswersIsPending: nobody has answered the code, and a
// poll says so.
func TestATerminalNobodyAnswersIsPending(t *testing.T) {
	x := require.New(t)
	_, _, term := aTerminal(t)

	b, err := term.Begin(t.Context(), asking)
	x.NoError(err)
	_, err = term.Poll(t.Context(), b.DeviceCode)
	x.ErrorIs(err, terminal.ErrPending)
}

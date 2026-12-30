package terminal_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/terminal"
)

// TestWhereATerminalSignsInIsAnsweredAndReadBack: the document whole, by the
// names a client reads.
func TestWhereATerminalSignsInIsAnsweredAndReadBack(t *testing.T) {
	x := require.New(t)
	way := terminal.Way{
		Issuer: "https://sso.example.com", ClientId: "widget-cli", Audience: "urn:widget:api", Scopes: []string{"openid", "offline_access"},
		Account: "https://account.example.com", App: "widget",
	}
	m := http.NewServeMux()
	m.Handle(terminal.WayPath, way.Handler())
	s := httptest.NewServer(m)
	t.Cleanup(s.Close)

	got, err := terminal.AskWay(t.Context(), nil, s.URL)
	x.NoError(err)
	x.Equal(way, got)

	res, err := http.Get(s.URL + terminal.WayPath)
	x.NoError(err)
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	x.NoError(err)
	x.JSONEq(`{"issuer":"https://sso.example.com","client_id":"widget-cli","audience":"urn:widget:api",
		"scopes":["openid","offline_access"],"account":"https://account.example.com","app":"widget"}`, string(b))

	res, err = http.Post(s.URL+terminal.WayPath, "", nil)
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusMethodNotAllowed, res.StatusCode)
}

// TestAWayNobodyCouldSignInWithIsRefusedWhereItIsRead: a password follows it.
func TestAWayNobodyCouldSignInWithIsRefusedWhereItIsRead(t *testing.T) {
	ask := func(t *testing.T, h http.Handler) error {
		s := httptest.NewServer(h)
		t.Cleanup(s.Close)
		_, err := terminal.AskWay(t.Context(), nil, s.URL)

		return err
	}
	for name, w := range map[string]terminal.Way{
		"an issuer in the clear":      {Issuer: "http://sso.example.com", ClientId: "widget-cli"},
		"an issuer with no client":    {Issuer: "https://sso.example.com"},
		"an account app in the clear": {Account: "http://account.example.com", App: "widget"},
		"a key for nobody":            {Account: "https://account.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			err := ask(t, w.Handler())
			require.Error(t, err)
			require.NotErrorIs(t, err, terminal.ErrNoWay)
		})
	}

	require.ErrorIs(t, ask(t, terminal.Way{}.Handler()), terminal.ErrNoWay)
	require.ErrorIs(t, ask(t, http.NotFoundHandler()), terminal.ErrNoWay)

	// One that could not say is not one with nowhere.
	err := ask(t, terminal.WayOf(func(*http.Request) (terminal.Way, error) { return terminal.Way{}, errors.New("no rows") }))
	require.Error(t, err)
	require.NotErrorIs(t, err, terminal.ErrNoWay)

	// And it is not followed elsewhere, nor asked in the clear.
	require.Error(t, ask(t, http.RedirectHandler("https://elsewhere.example.com", http.StatusFound)))
	_, err = terminal.AskWay(t.Context(), nil, "http://widget.example.com")
	require.ErrorContains(t, err, "https")
}

// TestAKeyIsEndedByBeingPresented: 204 is ended, 401 is no key here, and an
// account app with no such route is neither.
func TestAKeyIsEndedByBeingPresented(t *testing.T) {
	x := require.New(t)
	status, got := http.StatusNoContent, ""
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization")
		w.WriteHeader(status)
	}))
	t.Cleanup(s.Close)
	a := terminal.Account{At: s.URL}

	x.NoError(a.End(t.Context(), "rt_one"))
	x.Equal("POST /device/end Bearer rt_one", got)
	status = http.StatusUnauthorized
	x.ErrorIs(a.End(t.Context(), "rt_one"), terminal.ErrNotAKey)
	status = http.StatusNotFound
	var no *terminal.Refused
	x.ErrorAs(a.End(t.Context(), "rt_one"), &no)
	x.Equal(http.StatusNotFound, no.Status)
}

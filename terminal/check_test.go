package terminal_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/terminal"
)

func TestWayCheckSeparatesTheApiAudienceFromEveryClient(t *testing.T) {
	w := terminal.Way{Issuer: "https://sso.example.com/tenant", ClientId: "widget-cli", Audience: "urn:widget:api", Scopes: []string{"openid", "offline_access"}}
	require.NoError(t, w.Check("widget-web", "widget-server"))
	for _, id := range []string{w.Audience, w.ClientId, " ", " widget-web", "*"} {
		require.Error(t, w.Check("other", id), id)
	}

	// There are no extra client IDs in the document sent to the terminal.
	s := httptest.NewServer(w.Handler())
	t.Cleanup(s.Close)
	got, err := terminal.AskWay(t.Context(), nil, s.URL)
	require.NoError(t, err)
	require.Equal(t, w, got)
}

func TestWayCheckAcceptsEitherRoadAndLoopback(t *testing.T) {
	for _, origin := range []string{"https://company.example.org", "http://localhost:8080", "http://127.0.0.1", "http://[::1]:8080"} {
		w := terminal.Way{Account: origin + "/account", App: "widget"}
		require.NoError(t, w.Check(), origin)
		w.Issuer, w.ClientId, w.Audience = origin+"/issuer", "widget-cli", "urn:widget:api"
		require.NoError(t, w.Check("widget-web"))
		w.Account, w.App = "", ""
		require.NoError(t, w.Check())
	}
}

func TestWayCheckRefusesIncompleteAndMalformedSettingsOnBothSides(t *testing.T) {
	const issuer, account, client, audience = "https://sso.example.org", "https://account.example.org", "widget-cli", "urn:widget:api"
	invalid := map[string]terminal.Way{
		"missing issuer":   {ClientId: client, Audience: audience},
		"missing client":   {Issuer: issuer, Audience: audience},
		"missing audience": {Issuer: issuer, ClientId: client},
		"orphan scopes":    {Account: account, App: "widget", Scopes: []string{"openid"}},
		"empty scope":      {Issuer: issuer, ClientId: client, Audience: audience, Scopes: []string{""}},
		"joined scopes":    {Issuer: issuer, ClientId: client, Audience: audience, Scopes: []string{"openid profile"}},
		"client as API":    {Issuer: issuer, ClientId: client, Audience: client},
		"client wildcard":  {Issuer: issuer, ClientId: "*", Audience: audience},
		"client space":     {Issuer: issuer, ClientId: " " + client, Audience: audience},
		"audience space":   {Issuer: issuer, ClientId: client, Audience: audience + "\t"},
		"missing account":  {App: "widget"},
		"missing app":      {Account: account},
		"app space":        {Account: account, App: "widget "},
	}
	for _, addr := range []string{
		"http://example.org", "https://:443", "https://sso:0", "https://sso:65536",
		"https://user:secret@example.org", "https://sso/path x", "https://sso#fragment",
		"https://sso?secret", "https://sso?", "https://sso#",
	} {
		invalid["issuer "+addr] = terminal.Way{Issuer: addr, ClientId: client, Audience: audience}
		invalid["account "+addr] = terminal.Way{Account: addr, App: "widget"}
	}
	for name, w := range invalid {
		t.Run(name, func(t *testing.T) {
			err := w.Check()
			require.Error(t, err)
			require.NotContains(t, err.Error(), "secret")

			// An older server or a custom endpoint can send a malformed Way.
			s := httptest.NewServer(http.HandlerFunc(func(res http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(res).Encode(w)
			}))
			t.Cleanup(s.Close)
			_, err = terminal.AskWay(t.Context(), nil, s.URL)
			require.Error(t, err)
			require.NotErrorIs(t, err, terminal.ErrNoWay)
			require.NotContains(t, err.Error(), "secret")
		})
	}
}

func TestWayOfChecksEveryTenantAndKeepsDisabledDistinct(t *testing.T) {
	byHost := map[string]terminal.Way{
		"on.example":      {Account: "https://account.example", App: "widget"},
		"bad.example":     {Account: "https://account.example?secret", App: "widget"},
		"partial.example": {Audience: "widget"},
	}
	h := terminal.WayOf(func(req *http.Request) (terminal.Way, error) { return byHost[req.Host], nil })
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for host, code := range map[string]int{"on.example": 200, "bad.example": 500, "partial.example": 500, "off.example": 404} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, "https://"+host+terminal.WayPath, nil))
			require.Equal(t, code, rec.Code, host)
			require.NotContains(t, rec.Body.String(), "secret")
		}
	}
}

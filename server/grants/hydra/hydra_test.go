package hydra

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/server/grants"
)

const (
	issuer = "https://issuer.example/oidc"
	holder = "01111111-2222-8333-8402-555555555555"
)

var who = grants.Subject{Holder: holder, Tenant: "01111111-2222-8333-8401-555555555555"}

func testManager(t *testing.T, handle http.HandlerFunc) *Manager {
	t.Helper()
	s := httptest.NewServer(handle)
	t.Cleanup(s.Close)
	header := http.Header{"X-Proxy-Auth": {"private-example"}}
	m, err := New(issuer, s.URL+"/proxy/", header)
	require.NoError(t, err)
	header["X-Proxy-Auth"][0] = "changed"
	return m
}

func TestDeploymentSettings(t *testing.T) {
	for _, raw := range []string{"", "//relative", "example:4445", "https://:4445", "https://private-example@issuer.example",
		"https://issuer.example?auth=private-example", "https://issuer.example#private-example", "http://bad%private-example"} {
		for _, err := range []error{Validate(issuer, raw, nil), Validate(raw, "http://hydra:4445", nil)} {
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private-example")
		}
	}
	for _, h := range []http.Header{{"Bad Name": {"private-example"}}, {"X-Auth": {"private-example\r\n"}}} {
		_, err := New(issuer, "http://hydra:4445", h)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private-example")
	}
	require.NoError(t, Validate(issuer, "http://hydra:4445", nil))
}

func TestListCombinesConsentsAcrossPages(t *testing.T) {
	var count atomic.Int32
	m := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		a := assert.New(t)
		a.Equal("GET", r.Method)
		a.Equal("/proxy"+consents, r.URL.Path)
		a.Equal("private-example", r.Header.Get("X-Proxy-Auth"))
		a.Equal("application/json", r.Header.Get("Accept"))
		a.Equal(holder, r.URL.Query().Get("subject"))
		switch r.URL.Query().Get("page_token") {
		case "":
			w.Header().Set("Link", fmt.Sprintf(`<%s?subject=%s>; rel="first",<%s?subject=%s&page_token=a%%2Bb%%3D&page_size=100>; rel="next"`, r.URL.Path, holder, r.URL.Path, holder))
			fmt.Fprintf(w, `[{
				"consent_request":{"subject":%q,"client":{"client_id":"terminal","client_name":"Old name","client_secret":"private-example"},"requested_scope":["ignored"]},
				"session":{"access_token":{"custom":"private-example"}},
				"grant_scope":["profile","openid"],"grant_access_token_audience":["urn:b"],
				"handled_at":"2026-10-01T10:00:00Z","remember_for":3600
			}]`, holder)
		case "a+b=":
			// A filtered page can be empty and still have a successor.
			w.Header().Add("Link", fmt.Sprintf(`<http://%s%s?subject=%s&page_token=last>; rel=next`, r.Host, r.URL.Path, holder))
			fmt.Fprint(w, "[]")
		case "last":
			w.Header().Set("Link", fmt.Sprintf(`<%s?subject=%s>; rel="first"`, r.URL.Path, holder))
			fmt.Fprintf(w, `[
				{"consent_request":{"subject":%q,"client":{"client_id":"terminal","client_name":"Dayoff CLI"}},"grant_scope":["openid","offline"],
				 "grant_access_token_audience":["urn:b","urn:a"],"handled_at":"2026-11-01T19:00:00+09:00"},
				{"consent_request":{"subject":%q,"client":{"client_id":"app"}},"handled_at":null}
			]`, holder, holder)
		default:
			t.Error("unexpected cursor")
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	require.Equal(t, grants.Capabilities{Issuer: issuer, CanRevoke: true, CanRevokeAll: true, Partial: true}, m.Capabilities())
	got, err := m.List(t.Context(), who)
	require.NoError(t, err)
	require.Equal(t, int32(3), count.Load())
	require.Equal(t, []grants.Grant{
		{ClientID: "app"},
		{ClientID: "terminal", Name: "Dayoff CLI", Scopes: []string{"offline", "openid", "profile"}, Audiences: []string{"urn:a", "urn:b"},
			GrantedAt: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)},
	}, got)
}

func TestRevokeOnlyConsent(t *testing.T) {
	const client = "dayoff & terminal+1"
	var count atomic.Int32
	m := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		a := assert.New(t)
		a.Equal("DELETE", r.Method)
		a.Equal("/proxy"+consents, r.URL.Path)
		a.Equal("private-example", r.Header.Get("X-Proxy-Auth"))
		switch count.Add(1) {
		case 1:
			a.Equal(url.Values{"subject": {holder}, "client": {client}}, r.URL.Query())
		case 2:
			a.Equal(url.Values{"subject": {holder}, "all": {"true"}}, r.URL.Query())
		default:
			t.Error("unexpected request")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	require.NoError(t, m.Revoke(t.Context(), who, client))
	require.NoError(t, m.RevokeAll(t.Context(), who))
	for _, id := range []string{"", " with whitespace", "tab\tinside", strings.Repeat("x", 256)} {
		require.Error(t, m.Revoke(t.Context(), who, id))
	}
	for _, s := range []grants.Subject{{}, {Holder: holder}, {Tenant: who.Tenant, Holder: "00000000-0000-0000-0000-000000000000"}} {
		_, err := m.List(t.Context(), s)
		require.Error(t, err)
		require.Error(t, m.RevokeAll(t.Context(), s))
	}
	require.Equal(t, int32(2), count.Load())
}

func TestInvalidConsentNeverReturnsAnIncompleteResult(t *testing.T) {
	first := fmt.Sprintf(`{"consent_request":{"subject":%q,"client":{"client_id":"a"}}}`, holder)
	for _, body := range []string{
		`null`, `{}`, `[null]`, `[] {}`, `[` + first,
		`[` + strings.Replace(first, holder, "private-example", 1) + `]`,
		`[` + strings.Replace(first, `"a"`, `""`, 1) + `]`,
		`[` + first + `,{"grant_scope":"private-example"}]`,
		`[` + strings.Replace(first, `{"consent_request"`, `{"grant_scope":[""],"consent_request"`, 1) + `]`,
		`[]` + strings.Repeat(" ", maxPageSize),
	} {
		m := testManager(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) })
		out, err := m.List(t.Context(), who)
		require.Error(t, err)
		require.Nil(t, out)
		require.NotContains(t, err.Error(), "private-example")
	}
	small := inventory{remaining: 2}
	require.ErrorIs(t, small.read(strings.NewReader("[] "), holder), errLimit)
	short := inventory{remaining: 1024, metadata: 1}
	require.ErrorIs(t, short.read(strings.NewReader(`[`+first+`]`), holder), errLimit)
}

func TestListPinsEndpointAndHolder(t *testing.T) {
	var forwarded atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Store(true) }))
	defer other.Close()
	for _, next := range []string{
		other.URL + "/proxy" + consents + "?subject=" + holder + "&page_token=private-example",
		"/other?subject=" + holder + "&page_token=private-example",
		"?subject=somebody-else&page_token=private-example",
		"?subject=" + holder + "&subject=somebody-else&page_token=private-example",
		"?page_token=private-example",
		"?subject=" + holder,
		"?subject=" + holder + "&page_token=private-example&page_token=extra",
		"?subject=" + holder + "&page_token=private-example", // cycles on second request
	} {
		var count atomic.Int32
		m := testManager(t, func(w http.ResponseWriter, _ *http.Request) {
			count.Add(1)
			w.Header().Set("Link", "<"+next+">; rel=next")
			fmt.Fprint(w, "[]")
		})
		out, err := m.List(t.Context(), who)
		require.Error(t, err)
		require.Nil(t, out)
		require.NotContains(t, err.Error(), "private-example")
		require.LessOrEqual(t, count.Load(), int32(2))
	}
	require.False(t, forwarded.Load())
}

func TestIssuerErrorsStayPrivate(t *testing.T) {
	var forwarded atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded.Store(true) }))
	defer other.Close()
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusNotFound, http.StatusBadGateway} {
		m := testManager(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", other.URL+"/?private-example")
			w.WriteHeader(status)
			fmt.Fprint(w, "private-example")
		})
		_, err := m.List(t.Context(), who)
		for _, e := range []error{err, m.Revoke(t.Context(), who, "private-example"), m.RevokeAll(t.Context(), who)} {
			require.Error(t, e)
			require.NotContains(t, e.Error(), "private-example")
		}
	}
	require.False(t, forwarded.Load())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	m := testManager(t, func(http.ResponseWriter, *http.Request) { t.Error("canceled request reached the issuer") })
	_, err := m.List(ctx, who)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, m.RevokeAll(ctx, who), context.Canceled)
}

package relying_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"

	"github.com/lesomnus/roster/relying"
)

// An API audience may be shared by several clients. Registration at the
// issuer and admission by this particular deployment are separate choices.
func TestIssuerClientsAreSelectedBeforeLookingUpTheHolder(t *testing.T) {
	x := require.New(t)
	clients := []string{"widget-cli", "widget-mobile"}
	v := newTerminal(t, func(c *relying.ApiConfig) { c.ClientIDs = clients })
	clients[0] = "another"
	for _, client := range []string{"another", "Widget-cli", "widget"} {
		code, reason := v.told(v.token(v.e.Kim.String(), time.Now(), map[string]any{"client_id": client}))
		x.Equal(codes.Unauthenticated, code)
		x.Equal("payday UNKNOWN_TOKEN", reason)
	}
	x.Zero(v.conn.asked.Load())
	for _, client := range []string{"widget-cli", "widget-mobile"} {
		id, err := v.call(v.token(v.e.Kim.String(), time.Now(), map[string]any{"client_id": client}))
		x.NoError(err)
		x.Equal(v.e.Kim.String(), id.Id)
	}
	_, err := v.call(v.e.KeyFor(t, v.e.Kim, reads))
	x.NoError(err)
}

func TestAnIssuerNeedsOneExplicitClientPolicy(t *testing.T) {
	x := require.New(t)
	v := newTerminal(t, func(c *relying.ApiConfig) { c.ClientIDs = nil; c.AnyClient = true })
	_, err := v.call(v.token(v.e.Kim.String(), time.Now(), map[string]any{"client_id": "widget-mobile"}))
	x.NoError(err)
	// Trusting the issuer's client registrations still requires this API's audience.
	code, _ := v.told(v.token(v.e.Kim.String(), time.Now(), map[string]any{"aud": []string{"urn:other"}}))
	x.Equal(codes.Unauthenticated, code)
	for _, config := range []relying.ApiConfig{
		{Issuer: v.is.URL, Audience: audience},
		{Issuer: v.is.URL, Audience: audience, ClientIDs: []string{"widget-cli"}, AnyClient: true},
		{Issuer: v.is.URL, Audience: audience, ClientIDs: []string{""}},
		{Issuer: v.is.URL, Audience: audience, ClientIDs: []string{"widget-cli", " mobile"}},
		{Issuer: v.is.URL, Audience: audience, ClientIDs: []string{"*"}},
		{Issuer: v.is.URL, Audience: audience, ClientIDs: []string{audience}},
		{ClientIDs: []string{"widget-cli"}},
		{AnyClient: true},
	} {
		config.Conn, config.As = v.conn, v.e.As
		_, err := relying.Api(t.Context(), config)
		x.ErrorContains(err, "Client")
	}
}

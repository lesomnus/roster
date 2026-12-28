package cmd_test

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/door"
)

// The two sites are read together, alongside the existing sign-in proxy.
// Checking the configuration must not need either a database or an issuer.
func TestTheDoorReadsBothSessionPoliciesWithoutDisclosingSecrets(t *testing.T) {
	x := require.New(t)
	const dsn = "postgres://roster:db-password@database.example.com/door"
	seal := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))
	file := strings.Replace(doorBlock("unused"), "${file:unused}", "rk_supersecret", 1) + `    addr: :4182
    postgres: ` + dsn + `
    sites:
      - id: wiki
        origin: https://wiki.example.com
        issuer: https://issuer.example.com
        client_id: wiki
        client_secret: wiki-secret
        session:
          seal: [` + seal + `]
      - id: payroll
        origin: https://payroll.example.com
        issuer: https://issuer.example.com
        client_id: payroll
        client_secret: payroll-secret
        session:
          store: postgres
          lifetime: 1h
          idle: 10m
`
	c, out, err := rosterSays(t, file, "config")
	x.NoError(err)
	for _, secret := range []string{"rk_supersecret", "wiki-secret", "payroll-secret", "db-password", seal} {
		x.NotContains(out, secret)
	}
	x.Contains(out, "<redacted>")
	x.NoError(c.Meant())

	b := c.Door.Browser
	x.Equal(":4182", b.Addr)
	x.NotEmpty(b.Auth)
	x.Len(b.Sites, 2)
	x.Equal("wiki", b.Sites[0].ID)
	x.Empty(b.Sites[0].Session.Store)
	x.Equal("postgres", b.Sites[1].Session.Store)
	x.Equal(time.Hour, b.Sites[1].Session.Lifetime)
	x.Equal(10*time.Minute, b.Sites[1].Session.Idle)
	got, err := b.Postgres.Value()
	x.NoError(err)
	x.Equal(dsn, got)

	// A door made without the corresponding session readers would silently
	// send both sites to the delegated proxy.
	_, err = c.Door.Build(nil)
	x.ErrorContains(err, "door.browser.sites")
	_, err = c.Door.BuildWithSites(nil, func(keys *bearer.Callers) (map[string]door.Site, error) {
		x.NotNil(keys)
		return nil, nil
	})
	x.ErrorContains(err, "door.browser.sites")

	bad, _, err := rosterSays(t, strings.Replace(file, seal, "no-such-secret", 1), "config")
	x.NoError(err)
	err = bad.Meant()
	x.ErrorContains(err, "session.seal")
	x.NotContains(err.Error(), "no-such-secret")
}

func TestTheDoorRequiresADistinctBrowserListener(t *testing.T) {
	for _, tc := range []struct {
		name string
		with func(*cmd.DoorConfig)
		want string
	}{
		{"missing address", func(d *cmd.DoorConfig) { d.Browser.Addr = "" }, "door.browser.addr"},
		{"missing sites", func(d *cmd.DoorConfig) { d.Browser.Sites = nil }, "door.browser.sites"},
		{"same listener", func(d *cmd.DoorConfig) { d.Browser.Addr = d.Addr }, "door.addr"},
		{"missing port", func(d *cmd.DoorConfig) { d.Browser.Addr = "localhost" }, "door.browser.addr"},
		{"bad port", func(d *cmd.DoorConfig) { d.Browser.Addr = ":wrong" }, "door.browser.addr"},
		{"host no key can name", func(d *cmd.DoorConfig) { d.Browser.Sites[0].Origin = "https://read-only" }, "sites[0].origin"},
		{"invalid origin port", func(d *cmd.DoorConfig) { d.Browser.Sites[0].Origin = "https://wiki.example.com:65536" }, "sites[0].origin"},
		{"invalid issuer port", func(d *cmd.DoorConfig) { d.Browser.Sites[0].Issuer = "https://issuer.example.com:" }, "sites[0].issuer"},
		{"cookie header", func(d *cmd.DoorConfig) { d.Headers = map[string]string{"coOkie": "id"} }, "door.headers"},
		{"set cookie header", func(d *cmd.DoorConfig) { d.Headers = map[string]string{"Set-Cookie": "id"} }, "door.headers"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := aDoorBlock(t)
			d.Browser.Addr = ":4182"
			d.Browser.Sites = []cmd.DoorSite{{
				ID: "wiki", Origin: "https://wiki.example.com", Issuer: "https://issuer.example.com",
				ClientID: "wiki", ClientSecret: tokenOf(t, "wiki-secret"),
				Session: cmd.DoorSession{Seal: []cmd.Token{tokenOf(t, base64.StdEncoding.EncodeToString(make([]byte, 32)))}},
			}}
			tc.with(&d)
			require.ErrorContains(t, d.Meant(), tc.want)
		})
	}
}

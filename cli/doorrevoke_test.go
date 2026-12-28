package cli

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/lesomnus/xli/cfg"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/doorpg"
	"github.com/lesomnus/roster/server/pd"
)

func revokeAtDoor(t *testing.T, b cmd.DoorBrowser, args ...string) (string, error) {
	t.Helper()
	c := cmd.Config{Door: cmd.DoorConfig{Browser: b}}
	k := NewCmdDoor(cfg.New(cmd.Name, &c), &c)
	var out bytes.Buffer
	k.Writer, k.ErrWriter = &out, io.Discard
	err := k.Run(t.Context(), append([]string{"revoke"}, args...))
	return out.String(), err
}

func TestDoorRevokeRequiresOneStoredSiteAndAHolder(t *testing.T) {
	const subject = "01020304-0506-8708-8902-0b0c0d0e0f10"
	site := func(id, store string) cmd.DoorSite {
		return cmd.DoorSite{ID: id, Session: cmd.DoorSession{Store: store}}
	}
	b := cmd.DoorBrowser{Sites: []cmd.DoorSite{
		site("reports", "postgres"), site("wiki", ""), site("docs", "cookie"),
		site("repeated", "postgres"), site("repeated", "postgres"),
	}}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--subject", subject}, "--site"},
		{[]string{"--site", "reports"}, "--subject"},
		{[]string{"--site", "reports", "--subject", "kim"}, "--subject"},
		{[]string{"--site", "reports", "--subject", strings.ToUpper(subject)}, "--subject"},
		{[]string{"--site", "reports", "--subject", pdid.New(pd.TenantDomain).String()}, "--subject"},
		{[]string{"--site", "*", "--subject", subject}, "no site"},
		{[]string{"--site", "repeated", "--subject", subject}, "more than one"},
		{[]string{"--site", "wiki", "--subject", subject}, "only PostgreSQL"},
		{[]string{"--site", "docs", "--subject", subject}, "only PostgreSQL"},
		{[]string{"--site", "reports", "--subject", subject}, "door.browser.postgres"},
	} {
		out, err := revokeAtDoor(t, b, tc.args...)
		require.ErrorContains(t, err, tc.want, "%v", tc.args)
		require.Empty(t, out)
	}
	require.NoError(t, b.Postgres.UnmarshalText([]byte("password='secret-without-an-ending")))
	out, err := revokeAtDoor(t, b, "--site", "reports", "--subject", subject)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "secret-without-an-ending")
	require.Empty(t, out)
}

func TestDoorRevokeEndsOnlyTheChosenSitesHolderSessions(t *testing.T) {
	if os.Getenv(pdtest.Postgres) == "" {
		t.Skip("set PDTEST_POSTGRES to run the session revocation command")
	}
	x, ctx := require.New(t), t.Context()
	_, dsn := pdtest.DB(t)
	db, err := doorpg.Open(ctx, dsn)
	x.NoError(err)
	defer db.Close()
	b := cmd.DoorBrowser{Sites: []cmd.DoorSite{
		{ID: "reports", Session: cmd.DoorSession{Store: "postgres"}},
		{ID: "files", Session: cmd.DoorSession{Store: "postgres"}},
	}}
	x.NoError(b.Postgres.UnmarshalText([]byte(dsn)))
	mint := func(site, sub string) string {
		v, _, err := authsession.New(db.Site(site)).Mint(ctx, authsession.Session{Id: sub})
		x.NoError(err)
		return v.Key
	}
	kim := pdid.New(pd.HolderDomain).String()
	first, second := mint("reports", kim), mint("reports", kim)
	other := mint("reports", pdid.New(pd.HolderDomain).String())
	files := mint("files", kim)

	for _, count := range []string{"2\n", "0\n"} {
		out, err := revokeAtDoor(t, b, "--site", "reports", "--subject", kim)
		x.NoError(err)
		x.Equal(count, out)
	}
	for _, key := range []string{first, second} {
		_, err := db.Site("reports").Get(ctx, key)
		x.ErrorIs(err, authsession.ErrNoSession)
	}
	_, err = db.Site("reports").Get(ctx, other)
	x.NoError(err)
	_, err = db.Site("files").Get(ctx, files)
	x.NoError(err)
}

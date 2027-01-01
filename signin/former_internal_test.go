package signin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/terminal"
)

// formerLogin is a login payday's terminal made and kept in file.
func formerLogin(t *testing.T, is *oidctest.Issuer, file string) []byte {
	t.Helper()
	x := require.New(t)
	tm, err := authoidc.NewTerminal(authoidc.TerminalConfig{Issuer: is.URL, ClientId: "widget-cli", Audience: "widget", File: file})
	x.NoError(err)
	is.ApproveAfter(1)
	x.NoError(tm.Login(t.Context(), authoidc.LoginOptions{Device: true}))
	b, err := os.ReadFile(file)
	x.NoError(err)

	return b
}

// TestAFormerLoginIsEndedForASignInOfTheSameIssuerAlone: one that ended in a key
// was made at the account app, and a server that names an issuer beside it says
// nothing of whose the file is.
func TestAFormerLoginIsEndedForASignInOfTheSameIssuerAlone(t *testing.T) {
	x := require.New(t)
	is := oidctest.New(t)
	is.Interval(1)
	is.SignInAs("alice")
	is.Register(oidctest.Client{Id: "widget-cli", Audiences: []string{"widget"}})
	dir := filepath.Join(t.TempDir(), "widget")
	c := clientOf(t, "https://widget.example", filepath.Join(dir, "sign-in.json"))
	file := filepath.Join(dir, "login.json")
	was := formerLogin(t, is, file)
	keep := func(k kept) {
		k.Server = "https://widget.example"
		k.Way = terminal.Way{Issuer: is.URL, ClientId: "widget-cli", Audience: "widget", Account: "https://account.example", App: "widget"}
		b, err := json.Marshal(k)
		x.NoError(err)
		x.NoError(pdcmd.WriteSecretFile(c.c.File, b))
	}
	ends := func(file string, want Former) {
		t.Helper()
		got, err := c.EndFormer(t.Context(), file)
		x.NoError(err)
		x.Equal(want, got)
	}
	left := func() {
		t.Helper()
		b, err := os.ReadFile(file)
		x.NoError(err)
		x.Equal(was, b)
		x.Empty(is.Revocations())
	}

	ends(file, FormerLeft) // nobody is signed in here
	left()
	keep(kept{Road: Key, Key: "rt_key", Name: "widget", Ends: time.Now().Add(time.Hour)})
	ends(file, FormerLeft)
	left()

	keep(kept{Road: Issuer})
	ends("", FormerNone)
	ends(filepath.Join(dir, "no-such.json"), FormerNone)
	here := formerLogin(t, is, c.issuerFile())
	ends(c.issuerFile(), FormerNone)
	b, err := os.ReadFile(c.issuerFile())
	x.NoError(err)
	x.Equal(here, b, "the sign-in kept here was taken for a former one")
	left()

	ends(file, FormerEnded)
	x.NoFileExists(file)
	x.Len(is.Revocations(), 2)
	ends(file, FormerNone)
}

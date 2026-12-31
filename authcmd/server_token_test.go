package authcmd_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/xlitest"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/authcmd"
	"github.com/lesomnus/roster/signin"
)

func TestPastedTokenPerServer(t *testing.T) {
	x := require.New(t)
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(key, home)
	}
	t.Setenv("WIDGET_TOKEN", "")
	ctx := t.Context()
	const a = "https://widget.example/a"
	const b = "https://widget.example/b"
	makeAuth := func(server string, opts ...authcmd.Option) *authcmd.Auth {
		v, err := authcmd.New("widget", server, opts...)
		x.NoError(err)
		return v
	}
	run := func(v *authcmd.Auth, input string, args ...string) xlitest.Result {
		app := &xli.Command{Name: "widget", Commands: xli.Commands{
			authcmd.NewCmdAuth(func(context.Context) (*authcmd.Auth, error) { return v, nil }),
		}}
		return xlitest.Harness{Cmd: app, Ctx: ctx, Stdin: input}.Run(t, append([]string{"auth"}, args...)...)
	}
	old, err := pdcmd.DefaultTokenFile("widget")
	x.NoError(err)
	x.NoError(pdcmd.WriteSecretFile(old, []byte("old-fixture\n")))
	first, second := makeAuth(a), makeAuth(b)
	x.NotEqual(first.TokenFile, second.TokenFile)
	x.Equal(filepath.Dir(old), filepath.Dir(first.TokenFile))
	x.Equal(second.TokenFile, makeAuth(a, func(c *signin.Config) { c.Server = b }).TokenFile)
	x.NotEqual(first.TokenFile, makeAuth(a+"/").TokenFile)
	x.NotEqual(first.TokenFile, makeAuth("https://other.example/a").TokenFile)
	check := func(v *authcmd.Auth, want string) {
		token, err := v.Login().Token(ctx)
		if want == "" {
			x.ErrorIs(err, authoidc.ErrNotSignedIn)
		} else {
			x.NoError(err)
		}
		x.Equal(want, token)
	}
	check(first, "")
	got := run(first, "first-fixture", "login", "--with-token")
	x.NoError(got.Err)
	x.Contains(got.Stderr, "names no server")
	x.NotContains(got.Stderr+got.Stdout, "old-fixture")
	check(makeAuth(a), "first-fixture")
	check(second, "")
	got = run(second, "", "status", "--json")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.Contains(got.Stderr, "names no server")
	x.JSONEq(`{"status":"signed_out"}`, got.Stdout)
	x.NoError(run(second, "second-fixture", "login", "--with-token").Err)
	check(makeAuth(a), "first-fixture")
	check(makeAuth(b), "second-fixture")
	got = run(second, "", "logout")
	x.NoError(got.Err)
	x.Contains(got.Stderr, "names no server")
	check(makeAuth(b), "")
	check(first, "first-fixture")
	got = run(first, "", "status", "--json")
	x.NoError(got.Err)
	x.True(json.Valid([]byte(got.Stdout)))
	x.NotContains(got.Stdout+got.Stderr, "first-fixture")
	data, err := os.ReadFile(old)
	x.NoError(err)
	x.Equal("old-fixture\n", string(data))
	second.TokenFile = filepath.Join(home, "custom")
	got = run(second, "custom-fixture", "login", "--with-token")
	x.NoError(got.Err)
	x.NotContains(got.Stderr, "names no server")
	check(second, "custom-fixture")
	t.Setenv("WIDGET_TOKEN", "env-fixture")
	check(first, "env-fixture")
	check(second, "env-fixture")
}

package authcmd_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pderr"

	"github.com/lesomnus/roster/authcmd"
)

// A pasted credential replaces a sign-in only once the server has accepted
// that credential. A denial of Who can carry a name, which proves nothing.
func TestOnlyTheCredentialsOwnMethodLimitLetsAPastedTokenReplaceASignIn(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.signIn()
	previous := sent(t, w.auth().Credentials())
	var answer error
	w.change = func(a *authcmd.Auth) {
		a.Who = func(_ context.Context, c credentials.PerRPCCredentials) (string, error) {
			x.Equal("pasted", sent(t, c))
			return "unexpected-name", answer
		}
	}

	detail := func(code codes.Code, domain, reason string) error {
		s, err := status.New(code, "cannot ask").WithDetails(&errdetails.ErrorInfo{Domain: domain, Reason: reason})
		x.NoError(err)
		return s.Err()
	}
	for _, tc := range []struct {
		err  error
		exit int
	}{
		{status.Error(codes.PermissionDenied, "METHOD_NOT_GRANTED"), 4},
		{detail(codes.PermissionDenied, "widget", string(pderr.MethodNotGranted)), 4},
		{detail(codes.Unauthenticated, pderr.Domain, string(pderr.MethodNotGranted)), 4},
		{detail(codes.PermissionDenied, pderr.Domain, string(pderr.TenantNotGranted)), 4},
		{detail(codes.Unauthenticated, pderr.Domain, string(pderr.UnknownToken)), 4},
		{status.Error(codes.Unavailable, "down"), 7},
	} {
		answer = tc.err
		got := w.run("pasted", "login", "--with-token")
		x.Equal(tc.exit, pdcmd.ExitCode(got.Err), "%v", answer)
		x.Empty(got.Stdout)
		x.NoFileExists(w.token)
		x.Equal(previous, sent(t, w.auth().Credentials()))
		x.Empty(w.is.Revocations())
	}

	answer = detail(codes.PermissionDenied, pderr.Domain, string(pderr.MethodNotGranted))
	got := w.run("pasted", "login", "--with-token")
	x.NoError(got.Err)
	x.Contains(got.Stdout, "the app itself was not asked about the person")
	x.NotContains(got.Stdout, "unexpected-name")
	x.NoFileExists(w.login)
	x.True(w.is.Revoked(previous))
	x.Equal("pasted", sent(t, w.auth().Credentials()))

	got = w.run("", "status", "--json")
	x.NoError(got.Err)
	x.Equal(map[string]any{"status": "signed_in", "source": "token", "methodNotGranted": true}, w.object(got))
	answer = detail(codes.PermissionDenied, pderr.Domain, string(pderr.TenantNotGranted))
	got = w.run("", "status")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.ErrorContains(got.Err, "credential issued for this tenant")
	x.NotContains(got.Stdout, "signed in")
	x.Contains(got.Stdout, w.token)
	got = w.run("", "status", "--json")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.Equal(map[string]any{"status": "failed", "source": "token", "error": got.Err.Error()}, w.object(got))
	x.Equal("pasted", sent(t, w.auth().Credentials()))
}

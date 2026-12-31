package authcmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/signin"
	"github.com/lesomnus/roster/terminal"
)

// TestWhatASignInEndedInIsAnExitCode a script can go on, and the words with it
// move no cursor, whoever wrote them.
func TestWhatASignInEndedInIsAnExitCode(t *testing.T) {
	for _, c := range []struct {
		err  error
		code int
	}{
		{signin.ErrPassword, 4},
		{signin.ErrCode, 4},
		{signin.ErrNotSignedIn, 4},
		{&signin.Routed{Said: "sign in through entra"}, 4},
		{&signin.Refused{Status: 403, Words: "more than you hold"}, 4},
		{signin.ErrNoPassword, 6},
		{signin.ErrSetUp, 6},
		{signin.ErrTerminalOff, 6},
		{signin.ErrNoKeys, 6},
		{signin.ErrElsewhere, 6},
		{terminal.ErrNoWay, 6},
		{signin.ErrPending, 7},
		{&signin.TooMany{}, 7},
		{&signin.Refused{Status: 503, Words: "down"}, 7},
		{&net.OpError{Op: "dial", Err: errors.New("refused")}, 7},

		// Nobody reached, however the network says it.
		{&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, 7},
		{&net.DNSError{Err: "no such host", Name: "account.example.com", IsNotFound: true}, 7},
		{&url.Error{Op: "Get", URL: "https://account.example.com", Err: errors.New("EOF")}, 7},
		{&url.Error{Op: "Get", URL: "https://account.example.com", Err: context.DeadlineExceeded}, 7},
		{context.DeadlineExceeded, 7},
		{status.Error(codes.Unavailable, "down"), 7},
		{status.Error(codes.DeadlineExceeded, "slow"), 7},
		{errors.Join(&fs.PathError{Op: "remove", Path: "token", Err: syscall.EACCES}, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}), 7},

		// A file of this machine's, which is nobody to ask again.
		{&fs.PathError{Op: "open", Path: "sign-in.json", Err: syscall.EACCES}, 1},
		{&os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.EROFS}, 1},
		{os.NewSyscallError("flock", syscall.ENOLCK), 1},
		{syscall.ENOSPC, 1},
		{&fs.PathError{Op: "read", Path: "/dev/tty", Err: os.ErrDeadlineExceeded}, 1},

		{signin.ErrDeclined, 1},
		{&signin.Refused{Status: 409, Words: "the name is used"}, 1},
		{errors.New("anything"), 1},

		// A code taken, and what followed it refused, is read as what followed.
		{&signin.Proved{Err: signin.ErrPassword}, 4},
		{&signin.Proved{Err: signin.ErrCode}, 4},
		{&signin.Proved{Err: &signin.Routed{Said: "sign in through entra"}}, 4},
		{&signin.Proved{Err: &signin.Refused{Status: 403, Words: "more than you hold"}}, 4},
		{&signin.Proved{Err: signin.ErrSetUp}, 6},
		{&signin.Proved{Err: &signin.TooMany{}}, 7},
		{&signin.Proved{Err: &signin.Refused{Status: 503, Words: "down"}}, 7},
		{&signin.Proved{Err: &signin.Refused{Status: 409, Words: "the name is used"}}, 1},
	} {
		t.Run(c.err.Error(), func(t *testing.T) {
			require.Equal(t, c.code, pdcmd.ExitCode(coded(fmt.Errorf("signing in: %w", c.err))))
			require.ErrorIs(t, coded(c.err), c.err)
		})
	}
	require.NoError(t, coded(nil))
	require.EqualError(t, coded(&signin.Refused{Status: 403, Words: "no\x1b[2J\u202e, not you"}), "no[2J, not you")
}

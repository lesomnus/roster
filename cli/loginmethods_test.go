package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
)

// TestTheLoginAppsRoleIsPrintedAsTheReleaseCallsIt: `roster login methods`
// prints what the Login App's role in a tenant holds, one method a line --
// [LoginMethods] and [login.Methods], what `roster login provision` writes --
// and with `--tenants`, for a door told which tenants it serves
// (`login.tenants`), the two calls its key would otherwise make as itself
// besides. Under `login.enrol: domains` or `enrolling`, the one method that
// makes people too.
//
// The list a deployment installs such a door with (`roster app install …
// --allow`, `docs/login.md`) is this command's output and not a list typed
// into the manual, so the manual cannot say one the release does not call.
// There was no way to print it (right: this command).
func TestTheLoginAppsRoleIsPrintedAsTheReleaseCallsIt(t *testing.T) {
	x := require.New(t)

	printed := func(file string, args ...string) []string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "roster.yaml")
		x.NoError(os.WriteFile(path, []byte(file), 0o600))

		root := Cmd(&cmd.Config{})
		out := &bytes.Buffer{}
		root.Writer = out
		x.NoError(root.Run(t.Context(), append([]string{"--config", path, "login", "methods"}, args...)))

		return strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	}

	x.Equal(LoginMethods, printed("{}\n"))
	x.Contains(LoginMethods, login.Methods[0])

	tenants := printed("{}\n", "--tenants")
	x.Equal(append(append([]string{}, LoginMethods...),
		rstr.FrontService_WhoseHost_FullMethodName, rstr.SyncService_Watch_FullMethodName), tenants)

	x.Equal(append(append([]string{}, LoginMethods...), rstr.HolderService_Add_FullMethodName,
		rstr.FrontService_WhoseHost_FullMethodName, rstr.SyncService_Watch_FullMethodName),
		printed("login:\n  enrol: domains\n", "--tenants"))
}

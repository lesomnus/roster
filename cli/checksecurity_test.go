package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// A language can be deselected after a successful analysis of the same
// commit. The maintainer check must report the gap before the next push.
func TestCodeQLCoverageNeedsCurrentSelectionAndAnalysis(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("the maintainer check needs %s", tool)
		}
	}

	// Run the real script with a shell function in place of gh. No network
	// calls, credentials, or alert contents are needed.
	const mock = `
gh() {
	case "$*" in
		"api -X HEAD --silent "*) return 0 ;;
		"api graphql "*) jq -n '["go.mod", "ts/package-lock.json", "npm/package-lock.json"] |
			map({filename: ., parseable: true, exceedsMaxSize: false, dependencies: {totalCount: 1}})' ;;
		*"branches/main "*) echo tip ;;
		*"code-scanning/default-setup "*) jq -r "${!#}" <<<"$SETUP" ;;
		*"code-scanning/analyses "*) jq -n --arg sha "$ANALYZED" '
			["go", "javascript-typescript"] | map({category: ("/language:" + .), commit_sha: $sha, error: ""})' ;;
		"api repos/{owner}/{repo} --jq "*) echo '{"default_branch":"main","security":{
			"secret_scanning":"enabled","secret_scanning_push_protection":"enabled","dependabot_security_updates":"disabled"}}' ;;
		*) echo "unexpected gh command" >&2; return 1 ;;
	esac
}
source "$0"
`
	const both = `{"state":"configured","languages":["go","javascript-typescript"]}`
	script := filepath.Join(repoRoot(t), "scripts", "check-security.sh")
	for _, tc := range []struct{ name, setup, analyzed, check string }{
		{"both", both, "tip", ""},
		{"all names", `{"state":"configured","languages":["go","javascript","javascript-typescript","typescript"]}`, "tip", ""},
		{"JavaScript alias", `{"state":"configured","languages":["go","javascript"]}`, "tip", ""},
		{"TypeScript alias", `{"state":"configured","languages":["go","typescript"]}`, "tip", ""},
		{"Go deselected", `{"state":"configured","languages":["javascript-typescript"]}`, "tip", "go not selected"},
		{"only Go", `{"state":"configured","languages":["go"]}`, "tip", "javascript-typescript not selected"},
		{"near match", `{"state":"configured","languages":["go","javascript-extra"]}`, "tip", "javascript-typescript not selected"},
		{"empty list", `{"state":"configured","languages":[]}`, "tip", "go not selected"},
		{"unknown selection", `{"state":"configured"}`, "tip", "default setup languages unavailable"},
		{"disabled", `{"state":"not-configured"}`, "tip", "default setup disabled"},
		{"older analysis", both, "previous", "go missing or pending"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			cmd := exec.CommandContext(t.Context(), "bash", "-c", mock, script)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "SETUP=" + tc.setup, "ANALYZED=" + tc.analyzed}
			out, err := cmd.CombinedOutput()
			if tc.check == "" {
				x.NoError(err, "%s", out)
				x.Contains(string(out), "CodeQL go completed")
				x.Contains(string(out), "CodeQL javascript-typescript completed")
				return
			}
			var exit *exec.ExitError
			x.ErrorAs(err, &exit, "%s", out)
			x.Equal(1, exit.ExitCode())
			x.Contains(string(out), "CHECK  CodeQL "+tc.check)
		})
	}
}

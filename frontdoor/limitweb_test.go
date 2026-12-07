package frontdoor

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestTooManyTriesAreSaidAsWhatTheyAre: past an address's allowance the
// answer is `429`, the seconds until one more in `Retry-After`, and a body a
// person can read -- *too many tries were made from here; try again in 3
// seconds* -- which a page that posts a form and draws what it is answered
// shows as it is (a mailed link's), and `roster sign-in` prints.
func TestTooManyTriesAreSaidAsWhatTheyAre(t *testing.T) {
	x := require.New(t)
	clock := &frozen{at: time.Unix(1_800_000_000, 0)}
	h, _ := limitedDoor(t, AddressLimit{From: Peer, Burst: 1, Every: 3 * time.Second, Now: clock.now}, RememberedAddresses)

	tryFrom(h, "192.0.2.1:1", "", "")
	w := tryFrom(h, "192.0.2.1:1", "", "")
	x.Equal(http.StatusTooManyRequests, w.Code)
	x.Equal("3", w.Header().Get("Retry-After"))
	x.Equal("too many tries were made from here; try again in 3 seconds\n", w.Body.String())

	x.Equal("too many tries were made from here; try again in a second", tooMany(1))
	x.Equal("too many tries were made from here; try again in 2 minutes", tooMany(61*2-2))
	x.Equal("too many tries were made from here; try again in a moment", tooMany(0))
}

// TestTheScriptReadsTooManyTriesWithItsSeconds runs `web/frontdoor.js`'s
// reader on the three answers a form can be given past and short of the
// allowance: a `429` is `limited` with the seconds `Retry-After` gives, and
// not `broken`, which is what it was -- a page reading it told somebody the
// server was down, or, reading a boolean, that their password was wrong.
//
// It needs `node`, which the CI job that runs this has; where there is none
// it is skipped, saying so.
func TestTheScriptReadsTooManyTriesWithItsSeconds(t *testing.T) {
	x := require.New(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; this reads web/frontdoor.js by running it")
	}
	script, err := filepath.Abs(filepath.Join("web", "frontdoor.js"))
	x.NoError(err)

	// `fetch` answers each call with the next of three, and the module's own
	// reader turns each into an answer.
	run := `
const answers = [
	new Response('too many', { status: 429, headers: { 'retry-after': '7' } }),
	new Response('too many', { status: 429 }),
	new Response('no', { status: 401 }),
]
globalThis.fetch = async () => answers.shift()
const { signIn, proceed } = await import(process.argv[1])
const out = [
	await signIn({ alias: 'erin', password: 'x' }),
	await proceed({ kind: 'totp', secret: '123456' }),
	await signIn({ alias: 'erin', password: 'x' }),
]
console.log(JSON.stringify(out))
`
	u := url.URL{Scheme: "file", Path: script}
	out, err := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", run, u.String()).CombinedOutput()
	x.NoError(err, "%s", out)

	var got []map[string]any
	x.NoError(json.Unmarshal(out, &got), "%s", out)
	x.Equal([]map[string]any{
		{"state": "limited", "seconds": float64(7)},
		{"state": "limited", "seconds": float64(0)},
		{"state": "no"},
	}, got)
}

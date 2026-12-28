package bearer_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/bearer"
)

// A scheduled boundary can arrive while the account, the grants and
// the token are all still in the cache. No event or eviction is needed.
func TestCachedCredentialsObserveTheHoldersWindow(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	start := time.Date(2030, 1, 2, 12, 30, 0, 0, time.UTC)
	end := start.Add(10 * time.Second)
	at := start.Add(-time.Microsecond)
	get, reach, tokens := 0, 0, 0
	c := callers(t, func(r *http.Request) (*http.Response, error) {
		var fields string
		switch {
		case strings.HasSuffix(r.URL.Path, "/Get"):
			get++
			body, _ := io.ReadAll(r.Body)
			x.Contains(string(body), `"dateStarted":true`)
			x.Contains(string(body), `"dateExpired":true`)
		case strings.HasSuffix(r.URL.Path, "/Reaches"):
			reach++
			if !at.Before(start) {
				fields = `,"everywhere":["/loft.FileService/Read"]`
			}
		default:
			tokens++
			return fake(r)
		}
		body := fmt.Sprintf(`{"dateStarted":%q,"dateExpired":%q%s}`, start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano), fields)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}, func() time.Time { return at })

	// Even a usable Introspect answer needs the holder's own period.
	_, err := c.Key(ctx, "rt_good")
	x.ErrorIs(err, bearer.ErrRefused)
	x.Zero(get, "the key path must not need HolderService/Get")
	_, err = c.Subject(ctx, kim, start)
	x.ErrorIs(err, bearer.ErrRefused)

	for _, now := range []time.Time{start, end.Add(-time.Microsecond)} {
		at = now
		person, err := c.Subject(ctx, kim, start)
		x.NoError(err)
		x.True(person.May(read))
		key, err := c.Key(ctx, "rt_good")
		x.NoError(err)
		x.True(key.May(read))
		x.True(key.Expires.IsZero(), "the key is still unbounded")
	}
	at = end
	_, err = c.Key(ctx, "rt_good")
	x.ErrorIs(err, bearer.ErrRefused)
	_, err = c.Subject(ctx, kim, start)
	x.ErrorIs(err, bearer.ErrRefused, "the credential was issued before the cutoff, the call was not")
	x.Equal([]int{1, 2, 1}, []int{get, reach, tokens})

	ok, err := c.Allows(ctx, kim, "", read)
	x.NoError(err)
	x.False(ok, "a current grant cannot override the deadline")
}

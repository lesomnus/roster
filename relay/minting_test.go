package relay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/relay"
	"github.com/lesomnus/roster/terminal"
)

const laptop = `{"name":"laptop","allow":["` + get + `"]}`

// TestThisProcesssMemoryDropsWhatHasLapsed: whenever something is kept.
func TestThisProcesssMemoryDropsWhatHasLapsed(t *testing.T) {
	x := require.New(t)
	m, size := relay.Memory()
	ctx := t.Context()
	x.NoError(m.Keep(ctx, "one", relay.Waiting{Expires: time.Now().Add(-time.Second)}))
	x.NoError(m.Keep(ctx, "two", relay.Waiting{Expires: time.Now().Add(time.Hour)}))
	x.Equal(1, size())
	_, ok, err := m.Find(ctx, "one")
	x.NoError(err)
	x.False(ok)
	_, ok, err = m.Find(ctx, "two")
	x.NoError(err)
	x.True(ok)
	x.NoError(m.Drop(ctx, "two"))
	x.NoError(m.Drop(ctx, "two"), "one that is not kept is no error")
	x.Zero(size())
}

type answers func(w http.ResponseWriter)

func (f answers) RoundTrip(*http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	f(w)

	return w.Result(), nil
}

type unreached struct{ err error }

func (u unreached) RoundTrip(r *http.Request) (*http.Response, error) {
	if u.err != nil {
		return nil, u.err
	}
	<-r.Context().Done()

	return nil, r.Context().Err()
}

// standIn is a front door of the test's, which answers as `next` does.
type standIn struct{ next http.RoundTripper }

func (d *standIn) RoundTrip(r *http.Request) (*http.Response, error) { return d.next.RoundTrip(r) }

// TestAFrontDoorThatCouldNotBeAskedIs502: one that is not there, one that says
// nothing in [relay.Wait] and one that answers what is not its contract, with
// why in the app's log and nothing of where it is dialed or of what it answered
// in the page's answer. That the code is good once it is back is asked of the
// real one, in `rostertest/relay`.
func TestAFrontDoorThatCouldNotBeAskedIs502(t *testing.T) {
	x := require.New(t)
	relay.ShortenWait(t, 20*time.Millisecond)
	door := &standIn{next: answers(func(w http.ResponseWriter) {
		w.Header().Set("content-type", "application/json")
		_, _ = io.WriteString(w, `{"device_code":"a-device-code","user_code":"WDJB-MJHT",`+
			`"verification_uri":"http://account.test/device","verification_uri_complete":"http://account.test/device?user_code=WDJB-MJHT",`+
			`"expires_in":900,"interval":5}`)
	})}
	r, err := relay.New(relay.Config{
		Conn: silent{}, App: loft,
		As:      func(ctx context.Context) (context.Context, error) { return ctx, nil },
		Who:     place{tenant: pdid.New(pdid.Domain(1))}.signedIn(pdid.New(pdid.Domain(2))),
		Account: terminal.Account{At: "http://account.test", Http: &http.Client{Transport: door}},
	})
	x.NoError(err)
	h := r.Minting()
	var said bytes.Buffer
	post := func(path, body string) *httptest.ResponseRecorder {
		ctx := log.Into(t.Context(), slog.New(slog.NewTextHandler(&said, nil)))
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("content-type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)

		return w
	}

	w := post("/begin", laptop)
	x.Equal(http.StatusOK, w.Code)
	var begun struct {
		Handle string `json:"handle"`
	}
	x.NoError(json.Unmarshal(w.Body.Bytes(), &begun))
	x.NotEmpty(begun.Handle)

	for name, c := range map[string]struct {
		next http.RoundTripper
		why  string
	}{
		"not there":    {unreached{errors.New("dial tcp 10.0.0.7:8080: connection refused")}, "10.0.0.7"},
		"says nothing": {unreached{}, context.DeadlineExceeded.Error()},
		"another's answer": {answers(func(w http.ResponseWriter) {
			w.Header().Set("content-type", "text/plain")
			_, _ = io.WriteString(w, `{"token":"rt_misplaced"}`)
		}), "it answered"},
	} {
		door.next = c.next
		for path, body := range map[string]string{"/begin": laptop, "/poll": `{"handle":"` + begun.Handle + `"}`} {
			said.Reset()
			w := post(path, body)
			x.Equal(http.StatusBadGateway, w.Code, "%s: %s", name, path)
			x.Equal("roster's front door cannot be asked just now\n", w.Body.String(), "%s: %s", name, path)
			x.Contains(said.String(), c.why, "%s: %s: the app's log says why", name, path)
			x.NotContains(said.String(), "misplaced", "%s: %s: what it answered is in the log", name, path)
		}
	}
}

package login

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The endpoint behind a redirect can return 204 too. Only the reply to
// the original DELETE says what became of the grant or the browser.
func TestHydraRevocationChecksTheDirectResponse(t *testing.T) {
	for _, code := range []int{204, 404, 200, 202, 302, 307, 503} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			x := require.New(t)
			var followed, deletes atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/other" {
					followed.Add(1)
					w.WriteHeader(http.StatusNoContent)
					return
				}
				if r.Method == http.MethodDelete {
					deletes.Add(1)
				}
				if code/100 == 3 {
					w.Header().Set("Location", "/other")
				}
				w.WriteHeader(code)
			}))
			defer s.Close()

			err := hydraAt(s.URL, nil).revokeSessions(t.Context(), "subject")
			x.Equal(int32(2), deletes.Load(), "both consent and login must be attempted")
			x.Zero(followed.Load())
			if code == http.StatusNoContent || code == http.StatusNotFound {
				x.NoError(err)
			} else {
				x.ErrorContains(err, http.StatusText(code))
			}
		})
	}
}

func TestAdmissionRetriesAnUnconfirmedRevocation(t *testing.T) {
	a, check, grants, _ := admissionWatcher(t)
	grants.methods = [][]string{{"/login.Wiki/SignIn"}}
	var attempts atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer s.Close()
	a.admin = hydraAt(s.URL, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a.recheckAdmission(ctx, check)
	require.Equal(t, int32(2), attempts.Load())
	require.Equal(t, 2, grants.asked)
}

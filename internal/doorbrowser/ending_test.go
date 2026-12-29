package doorbrowser_test

import (
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/internal/doorbrowser"
)

// A sign-out ends sign-ins already made. A new sign-in is still allowed.
func TestDoorStartsAgainAfterSignOutEverywhere(t *testing.T) {
	for _, store := range []string{"cookie", "postgres"} {
		t.Run(store, func(t *testing.T) {
			if store == "postgres" && os.Getenv(pdtest.Postgres) == "" {
				t.Skip("needs PostgreSQL")
			}
			d := deploy(t)
			if store == "postgres" {
				_, dsn := pdtest.DB(t)
				d.postgres = secret(t, dsn)
				d.site.Session = doorbrowser.SessionConfig{Store: store}
			}
			x := require.New(t)
			a := d.open(t)
			at := time.Now().Add(-time.Second)
			d.issuer.Claims(map[string]any{"iat": at.Add(-time.Second).Unix()})
			one := finish(t, a, d.begin(t, a, host))
			two := finish(t, a, d.begin(t, a, host))
			x.Equal(http.StatusOK, poll(a, host, one).Code)

			d.invalidated.Store(at.Unix())
			d.issuer.Claims(nil)
			b := d.open(t) // No cached standing.
			fresh := finish(t, b, d.begin(t, b, host))
			clear := func(w *http.Response) {
				t.Helper()
				x.Empty(w.Header.Get("X-Auth-Request-User"))
				x.Len(w.Cookies(), 1)
				c := w.Cookies()[0]
				x.Equal(one.Name, c.Name)
				x.Empty(c.Value)
				x.Negative(c.MaxAge)
				x.True(c.HttpOnly && c.Secure)
				x.Equal("/", c.Path)
				x.Empty(c.Domain)
			}
			r := forward(host)
			r.AddCookie(one)
			redirect := serve(b.private, r)
			x.Equal(http.StatusFound, redirect.Code)
			x.Equal(origin+"/oidc/login?next="+url.QueryEscape(next), redirect.Header().Get("Location"))
			clear(redirect.Result())
			if store == "postgres" {
				// A still has the previous standing, but sees the deletion.
				x.Equal(http.StatusUnauthorized, poll(a, host, one).Code)
			}
			background := poll(b, host, two)
			x.Equal(http.StatusUnauthorized, background.Code)
			x.Empty(background.Header().Get("Location"))
			clear(background.Result())
			x.Equal(http.StatusOK, poll(b, host, fresh).Code)
		})
	}
}

func TestDoorExplainsAnIssuerDenial(t *testing.T) {
	x := require.New(t)
	d := deploy(t)
	a := d.open(t)
	d.issuer.Fault(oidctest.Deny)
	callback := d.begin(t, a, host)
	x.Equal("access_denied", callback.URL.Query().Get("error"))
	w := serve(a.public, callback)
	x.Equal(http.StatusForbidden, w.Code)
	x.Equal("access to this site was denied\n", w.Body.String())
	x.Empty(w.Header().Get("Location"))
	x.Empty(d.issuer.TokenRequests())
	for _, cookie := range w.Result().Cookies() {
		x.Negative(cookie.MaxAge)
	}

	// No matching flow is still a malformed callback.
	callback = d.begin(t, a, host)
	callback.Header.Del("Cookie")
	x.Equal(http.StatusBadRequest, serve(a.public, callback).Code)
}

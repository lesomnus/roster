package login_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
)

// Asked again, and what the token says was proved (`login/amr.go`, #757): a
// client sends `prompt=login` before a sensitive act and reads `amr`.

// askedFor is a challenge of contoso's whose authorization request carried
// `asking`, and the round trip a button starts for it, through `connection`.
func (d *deployment) askedFor(t *testing.T, b *http.Client, challenge, connection string, asking url.Values) *http.Response {
	t.Helper()
	d.hydra.raise(challenge, "contoso-web")
	d.hydra.mu.Lock()
	d.hydra.asking[challenge] = asking
	d.hydra.mu.Unlock()

	return d.through(t, b, challenge, connection)
}

// TestATripForAClientThatAskedForASignInNowAsksTheProviderAgain: a round trip
// begun for a request with `prompt=login` asks the provider to authenticate
// them again -- at an OpenID provider, `max_age=0` -- and one begun for a
// request without does not. It asked nobody, and a directory that still knew
// the browser answered without a question.
func TestATripForAClientThatAskedForASignInNowAsksTheProviderAgain(t *testing.T) {
	for _, c := range []struct {
		name   string
		asking url.Values
		again  bool
	}{
		{"prompt=login", url.Values{"prompt": {"login"}}, true},
		{"prompt=login among others", url.Values{"prompt": {"consent login"}}, true},
		{"nothing", nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			d, p := cameLast(t)

			res := d.askedFor(t, d.visitor(t), "c1", "entra", c.asking)
			x.Equal(http.StatusSeeOther, res.StatusCode)
			x.Equal(d.who["contoso"].String(), d.hydra.acceptedAs("c1"))

			if c.again {
				x.Equal("0", p.Asked().Get("max_age"), "the provider was not asked to authenticate them again")
			} else {
				x.False(p.Asked().Has("max_age"), "a sign-in nobody asked to be a moment ago asked the provider to ask again")
			}
			x.False(p.Asked().Has("prompt"), "an OpenID provider was sent Microsoft's word")
		})
	}
}

// TestMaxAgeAloneOrSelectAccountAsksNobodyAgain: neither is a promise that
// somebody typed something, so neither is passed on as one.
func TestMaxAgeAloneOrSelectAccountAsksNobodyAgain(t *testing.T) {
	for _, asking := range []url.Values{
		{"max_age": {"0"}},
		{"max_age": {"300"}},
		{"prompt": {"select_account"}},
	} {
		t.Run(asking.Encode(), func(t *testing.T) {
			x := require.New(t)
			d, p := cameLast(t)

			res := d.askedFor(t, d.visitor(t), "c1", "entra", asking)
			x.Equal(http.StatusSeeOther, res.StatusCode)
			x.False(p.Asked().Has("max_age"), "the provider was asked to authenticate them again")
			x.False(p.Asked().Has("prompt"))
		})
	}
}

// TestARequestThatNamesAConnectionAndAsksForASignInNowGoesStraightThereAskingAgain:
// `connection=` still sends the browser straight to the connection it names,
// and with `prompt=login` that trip asks again.
func TestARequestThatNamesAConnectionAndAsksForASignInNowGoesStraightThereAskingAgain(t *testing.T) {
	x := require.New(t)
	d, p := cameLast(t)
	b := d.visitor(t)

	res := d.arrive(t, b, "c1", "contoso-web", url.Values{"connection": {"entra"}, "prompt": {"login"}})
	sentOn(t, res, "c1", "entra")

	back := d.onward(t, b, res)
	x.Equal(http.StatusSeeOther, back.StatusCode)
	x.Equal(d.who["contoso"].String(), d.hydra.acceptedAs("c1"))
	x.Equal("0", p.Asked().Get("max_age"), "the provider was not asked to authenticate them again")
}

// TestAFormsSignInTellsHydraWhatWasProved: the form's last hop tells Hydra
// what roster said the sign-in proved, in roster's words and its order, as
// `amr`. Hydra was told who and nothing else, so a token could not tell a
// password from a password and a code.
func TestAFormsSignInTellsHydraWhatWasProved(t *testing.T) {
	t.Run("a password", func(t *testing.T) {
		x := require.New(t)
		d := serve(t)
		b := d.browser(t)

		d.hydra.raise("c1", "contoso-web")
		_, code := d.signIn(t, b, "c1", "erin", password)
		x.Equal(http.StatusOK, code)

		amr, ok := d.hydra.proved("c1")
		x.True(ok, "hydra was told nothing was proved")
		x.Equal([]string{vouch.KindPassword}, amr)
	})

	t.Run("a password and a code", func(t *testing.T) {
		x := require.New(t)
		d := serve(t)
		b := d.browser(t)
		seed := d.enrolTotp(t, t.Context(), d.who["contoso"])

		d.hydra.raise("c1", "contoso-web")
		res := d.post(t, b, "/session", "c1", map[string]string{"alias": "erin", "password": password})
		res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode)
		res = d.post(t, b, "/session/continue", "c1", map[string]string{
			"kind":   vouch.KindTotp,
			"secret": vouch.CodeAt(seed, time.Now().Unix()/30),
		})
		res.Body.Close()
		x.Equal(http.StatusNoContent, res.StatusCode)
		res = d.post(t, b, "/accept", "c1", nil)
		res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode)

		amr, ok := d.hydra.proved("c1")
		x.True(ok, "hydra was told nothing was proved")
		x.Equal([]string{vouch.KindPassword, vouch.KindTotp}, amr)
	})
}

// TestABrowserHydraRemembersTellsItNothingWasProved: a login Hydra skips is
// answered from memory, and nobody was asked anything at this request -- so
// it is accepted with no `amr`, which Hydra v26.2.0 answers with a token that
// has none, and not the earlier flow's.
func TestABrowserHydraRemembersTellsItNothingWasProved(t *testing.T) {
	x := require.New(t)
	d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = time.Hour })
	b := d.browser(t)

	d.hydra.raise("c1", "contoso-web")
	_, code := d.signIn(t, b, "c1", "erin", password)
	x.Equal(http.StatusOK, code)
	_, ok := d.hydra.proved("c1")
	x.True(ok)

	d.hydra.remembers("c2", "contoso-web", d.who["contoso"].String())
	res, err := b.Get(d.app.URL + "/login?login_challenge=c2")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)
	x.Equal(d.who["contoso"].String(), d.hydra.acceptedAs("c2"))

	amr, ok := d.hydra.proved("c2")
	x.False(ok, "a browser Hydra remembered was said to have proved %v", amr)
}

// TestAProviderIsSaidOnlyWhereItAuthenticatedThemDuringTheTrip: a provider
// that says it authenticated them during this round trip is said as
// `connection:<name>`, alone -- within the minute a provider's clock may be
// behind this one's; one that says an earlier time, and one that says none,
// are not, and the token carries no `amr`.
func TestAProviderIsSaidOnlyWhereItAuthenticatedThemDuringTheTrip(t *testing.T) {
	for _, c := range []struct {
		name string
		when func() any
		said bool
	}{
		{"during the trip", func() any { return time.Now().Unix() }, true},
		{"a clock half a minute behind", func() any { return time.Now().Add(-30 * time.Second).Unix() }, true},
		{"an earlier time", func() any { return time.Now().Add(-time.Hour).Unix() }, false},
		{"a clock further behind than a minute", func() any { return time.Now().Add(-2 * time.Minute).Unix() }, false},
		{"none", nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			d, p := cameLast(t)
			if c.when != nil {
				p.Answer = func(url.Values) map[string]any { return map[string]any{"auth_time": c.when()} }
			}

			res := d.askedFor(t, d.visitor(t), "c1", "entra", url.Values{"prompt": {"login"}})
			x.Equal(http.StatusSeeOther, res.StatusCode)
			x.Equal(d.who["contoso"].String(), d.hydra.acceptedAs("c1"))

			amr, ok := d.hydra.proved("c1")
			if c.said {
				x.True(ok, "a provider that asked them now was not said")
				x.Equal([]string{"connection:entra"}, amr)
			} else {
				x.False(ok, "a provider that did not say it asked them now was said: %v", amr)
			}
		})
	}
}

// TestAClientThatAskedCredentialsIsToldTheKinds: the `credentials` scope
// carries the kinds roster would ask them for, through the whole flow -- a
// code nobody verified is not among them, and is once it is.
func TestAClientThatAskedCredentialsIsToldTheKinds(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	ctx := t.Context()

	// A sign-in at the form, with the code where `seed` says there is one,
	// and the consent hop after it.
	consented := func(t *testing.T, challenge string, seed []byte) any {
		t.Helper()
		x := require.New(t)
		b := d.browser(t)
		d.hydra.raiseWith(challenge, "contoso-web", "openid", "credentials")
		res := d.post(t, b, "/session", challenge, map[string]string{"alias": "erin", "password": password})
		res.Body.Close()
		if seed != nil {
			x.Equal(http.StatusOK, res.StatusCode)
			res = d.post(t, b, "/session/continue", challenge, map[string]string{
				"kind":   vouch.KindTotp,
				"secret": vouch.CodeAt(seed, time.Now().Unix()/30),
			})
			res.Body.Close()
		}
		x.Equal(http.StatusNoContent, res.StatusCode)
		res = d.post(t, b, "/accept", challenge, nil)
		res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode)

		res, err := b.Get(d.app.URL + "/consent?consent_challenge=" + challenge)
		x.NoError(err)
		res.Body.Close()
		x.Equal(http.StatusSeeOther, res.StatusCode)
		_, claims := d.hydra.told()

		return claims["credentials"]
	}

	x.Equal([]any{vouch.KindPassword}, consented(t, "c1", nil))

	// Enrolled and never confirmed: nobody would be asked for it.
	_, err := d.s.Ungated.Credential().Enrol(ctx, rstr.CredentialEnrolRequest_builder{
		Holder: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
		Kind:   vouch.KindTotp,
		Name:   "unread",
	}.Build())
	x.NoError(err)
	x.Equal([]any{vouch.KindPassword}, consented(t, "c2", nil), "a code nobody verified was said")

	seed := d.enrolTotp(t, ctx, d.who["contoso"])
	x.Equal([]any{vouch.KindPassword, vouch.KindTotp}, consented(t, "c3", seed))
}

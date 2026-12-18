package login_test

import (
	"encoding/base32"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/server/vouch/vouchtest"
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

// A code by itself, of somebody already signed in here (`login/amr.go`, #757,
// the fourth part).

// enrolApp gives somebody an authenticator app called `name` and proves it
// once, as [deployment.enrolTotp] does: with the previous step, so that the
// current one and the next are still unspent.
func (d *deployment) enrolApp(t *testing.T, who pdid.Id, name string) []byte {
	t.Helper()
	x := require.New(t)

	res, err := d.s.Ungated.Credential().Enrol(t.Context(), rstr.CredentialEnrolRequest_builder{
		Holder: rstr.HolderRef_builder{Id: who.Bytes()}.Build(),
		Kind:   vouch.KindTotp,
		Name:   name,
	}.Build())
	x.NoError(err)
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(res.GetSeed())
	x.NoError(err)

	got, err := rstr.NewVouchServiceClient(d.conn).Verify(d.ops, rstr.VouchVerifyRequest_builder{
		Who:    rstr.VouchWho_builder{Id: who.Bytes()}.Build(),
		Kind:   vouch.KindTotp,
		Name:   name,
		Secret: []byte(vouchtest.CodeBefore(seed)),
	}.Build())
	x.NoError(err)
	x.Contains(got.GetSatisfied(), vouch.KindTotp, "the app that was just enrolled did not verify")

	return seed
}

// nextCode is the code of the step after this one, which roster takes inside
// its window and which no sign-in a moment ago has spent.
func nextCode(seed []byte) string { return vouch.CodeAt(seed, time.Now().Unix()/30+1) }

// noCode is a code no step the verifier's window admits makes: the right one
// with its first digit moved until it is none of them.
func noCode(seed []byte) string {
	now := time.Now().Unix() / 30
	window := []string{vouch.CodeAt(seed, now-1), vouch.CodeAt(seed, now), vouch.CodeAt(seed, now+1), vouch.CodeAt(seed, now+2)}
	wrong := window[1]
	for n := byte(1); slices.Contains(window, wrong); n++ {
		wrong = string('0'+(window[1][0]-'0'+n)%10) + window[1][1:]
	}

	return wrong
}

// withCode is a sign-in at the form, the password and then the code of the
// app called `phone`, and the last hop.
func (d *deployment) withCode(t *testing.T, b *http.Client, challenge string, seed []byte) {
	t.Helper()
	x := require.New(t)

	d.hydra.raise(challenge, "contoso-web")
	res := d.post(t, b, "/session", challenge, map[string]string{"alias": "erin", "password": password})
	res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)
	res = d.post(t, b, "/session/continue", challenge, map[string]string{
		"kind":   vouch.KindTotp,
		"name":   "phone",
		"secret": vouch.CodeAt(seed, time.Now().Unix()/30),
	})
	res.Body.Close()
	x.Equal(http.StatusNoContent, res.StatusCode)
	res = d.post(t, b, "/accept", challenge, nil)
	res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)
}

// askedAgain is a login challenge of contoso's whose authorization request
// says `prompt=login`.
func (d *deployment) askedAgain(challenge string) {
	d.hydra.raise(challenge, "contoso-web")
	d.hydra.mu.Lock()
	d.hydra.asking[challenge] = url.Values{"prompt": {"login"}}
	d.hydra.mu.Unlock()
}

// againSaid is what `/flow` says of a challenge as `again`, and whether it
// says it at all.
func (d *deployment) againSaid(t *testing.T, b *http.Client, query string) (map[string]any, bool) {
	t.Helper()
	x := require.New(t)

	res := d.get(t, b, "/flow?"+query)
	x.Equal(http.StatusOK, res.StatusCode)
	var v map[string]any
	x.NoError(json.NewDecoder(res.Body).Decode(&v))
	again, ok := v["again"]
	if !ok {
		return nil, false
	}
	m, ok := again.(map[string]any)
	x.True(ok, "again is not an object: %v", again)

	return m, true
}

// codeAgain is `POST /again` at a challenge, with a code of the app `name`.
func (d *deployment) codeAgain(t *testing.T, b *http.Client, challenge, name, code string) *http.Response {
	t.Helper()
	res := d.post(t, b, "/again", challenge, map[string]string{"kind": vouch.KindTotp, "name": name, "secret": code})
	t.Cleanup(func() { res.Body.Close() })

	return res
}

// delegations is every delegation roster holds, by identifier.
func (d *deployment) delegations(t *testing.T) []string {
	t.Helper()
	vs, err := d.s.Ungated.Delegation().List(t.Context(), rstr.DelegationListRequest_builder{}.Build())
	require.NoError(t, err)
	ids := []string{}
	for _, v := range vs.GetItems() {
		ids = append(ids, idOf(t, v.GetId()).String())
	}

	return ids
}

// TestSomebodySignedInHereIsAskedTheirAuthenticatorAppByItself: a client asks
// with `prompt=login` and this browser is signed in here as somebody with a
// password and a confirmed authenticator app. `/flow` says `again`, with their
// alias, their name and the app; a right code at `/again` has Hydra told that
// person, with `amr` exactly `["totp"]`; and the session's cookie is as it
// was, and nothing was minted -- no delegation, no `Delegate`.
func TestSomebodySignedInHereIsAskedTheirAuthenticatorAppByItself(t *testing.T) {
	x := require.New(t)
	d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = time.Hour })
	erin := d.who["contoso"]
	seed := d.enrolApp(t, erin, "phone")
	b := d.browser(t)
	d.withCode(t, b, "c1", seed)

	d.askedAgain("c2")
	again, ok := d.againSaid(t, b, "login_challenge=c2")
	x.True(ok, "a browser signed in here was not to be asked its code by itself")
	x.Equal(map[string]any{
		"alias":   "erin",
		"name":    "Erin of contoso",
		"factors": []any{map[string]any{"kind": vouch.KindTotp, "name": "phone"}},
	}, again)

	at, err := url.Parse(d.app.URL)
	x.NoError(err)
	before := b.Jar.Cookies(at)
	minted, delegated := d.delegations(t), d.askedOf(rstr.VouchService_Delegate_FullMethodName)

	res := d.codeAgain(t, b, "c2", "phone", nextCode(seed))
	x.Equal(http.StatusOK, res.StatusCode)
	var to struct {
		To string `json:"redirect_to"`
	}
	x.NoError(json.NewDecoder(res.Body).Decode(&to))
	x.Contains(to.To, "consent_challenge=c2")

	x.Equal(erin.String(), d.hydra.acceptedAs("c2"))
	amr, ok := d.hydra.proved("c2")
	x.True(ok, "hydra was told nothing was proved")
	x.Equal([]string{vouch.KindTotp}, amr)

	x.Empty(res.Cookies(), "a code by itself set a cookie")
	x.Equal(before, b.Jar.Cookies(at), "the session's cookie changed")
	x.Equal(minted, d.delegations(t), "a delegation was minted or ended")
	x.Equal(delegated, d.askedOf(rstr.VouchService_Delegate_FullMethodName), "Delegate was asked")

	// And a consent's answer never says it, whoever is signed in.
	_, ok = d.againSaid(t, b, "consent_challenge=c2")
	x.False(ok, "a consent screen was told to ask a code")
}

// TestSomebodyWhoCameThroughAProviderIsAskedTheirAppByItself: the same for
// somebody who signed in through a provider and has no password -- and no
// name, which `again` then leaves out.
func TestSomebodyWhoCameThroughAProviderIsAskedTheirAppByItself(t *testing.T) {
	x := require.New(t)
	d, p := cameLast(t)
	grace := addPerson(t, t.Context(), d, "grace")
	_, err := d.s.Ungated.Identity().Add(t.Context(), rstr.IdentityAddRequest_builder{
		Holder:   rstr.HolderRef_builder{Id: grace.Bytes()}.Build(),
		Provider: "entra",
		Subject:  "grace-at-entra",
	}.Build())
	x.NoError(err)
	p.Subject = "grace-at-entra"
	seed := d.enrolApp(t, grace, "phone")

	b := d.visitor(t)
	d.cameIn(t, b, "c1", "entra")
	x.Equal(grace.String(), d.hydra.acceptedAs("c1"))

	d.askedAgain("c2")
	again, ok := d.againSaid(t, b, "login_challenge=c2")
	x.True(ok, "somebody who came through a provider was not to be asked their code by itself")
	x.Equal(map[string]any{
		"alias":   "grace",
		"factors": []any{map[string]any{"kind": vouch.KindTotp, "name": "phone"}},
	}, again)

	res := d.codeAgain(t, b, "c2", "phone", nextCode(seed))
	x.Equal(http.StatusOK, res.StatusCode)
	x.Equal(grace.String(), d.hydra.acceptedAs("c2"))
	amr, ok := d.hydra.proved("c2")
	x.True(ok)
	x.Equal([]string{vouch.KindTotp}, amr)
	x.Empty(res.Cookies(), "a code by itself set a cookie")
}

// TestAWrongCodeByItselfTellsHydraNobody: a wrong code is 401 and Hydra is
// told nobody, and the challenge is still there: the next right code works.
func TestAWrongCodeByItselfTellsHydraNobody(t *testing.T) {
	x := require.New(t)
	d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = time.Hour })
	seed := d.enrolApp(t, d.who["contoso"], "phone")
	b := d.browser(t)
	d.withCode(t, b, "c1", seed)
	d.askedAgain("c2")

	res := d.codeAgain(t, b, "c2", "phone", noCode(seed))
	x.Equal(http.StatusUnauthorized, res.StatusCode, "a wrong code was taken")
	x.Empty(d.hydra.acceptedAs("c2"), "hydra was told somebody who typed a wrong code")

	res = d.codeAgain(t, b, "c2", "phone", nextCode(seed))
	x.Equal(http.StatusOK, res.StatusCode, "the right code after a wrong one was refused")
	x.Equal(d.who["contoso"].String(), d.hydra.acceptedAs("c2"))
}

// TestNobodyIsAskedACodeByItselfWhereItDoesNotHold: each way it does not hold
// has no `again` at `/flow`, and `/again` answers 401 and tells Hydra nothing
// -- no `prompt=login`; no session here; a half one; another tenant's; one
// roster no longer answers for, signed out everywhere; and nobody with an
// authenticator app, which roster says no to.
func TestNobodyIsAskedACodeByItselfWhereItDoesNotHold(t *testing.T) {
	for _, c := range []struct {
		name string

		// in is the browser, and the seed of the code typed at `/again`.
		in func(t *testing.T, d *deployment) (*http.Client, []byte)

		// plain is a challenge raised with no `prompt=login`.
		plain bool
	}{
		{"no prompt=login", func(t *testing.T, d *deployment) (*http.Client, []byte) {
			seed := d.enrolApp(t, d.who["contoso"], "phone")
			b := d.browser(t)
			d.withCode(t, b, "c1", seed)

			return b, seed
		}, true},
		{"no session", func(t *testing.T, d *deployment) (*http.Client, []byte) {
			seed := d.enrolApp(t, d.who["contoso"], "phone")
			b := d.browser(t)
			d.withCode(t, b, "c1", seed)

			return d.browser(t), seed
		}, false},
		{"a half session", func(t *testing.T, d *deployment) (*http.Client, []byte) {
			seed := d.enrolApp(t, d.who["contoso"], "phone")
			b := d.browser(t)
			d.hydra.raise("c1", "contoso-web")
			res := d.post(t, b, "/session", "c1", map[string]string{"alias": "erin", "password": password})
			res.Body.Close()
			require.Equal(t, http.StatusOK, res.StatusCode)

			return b, seed
		}, false},
		{"another tenant's session", func(t *testing.T, d *deployment) (*http.Client, []byte) {
			seed := d.enrolApp(t, d.who["contoso"], "phone")
			b := d.browser(t)
			d.hydra.raise("f1", "fabrikam-web")
			_, code := d.signIn(t, b, "f1", "erin", password)
			require.Equal(t, http.StatusOK, code)

			return b, seed
		}, false},
		{"signed out everywhere", func(t *testing.T, d *deployment) (*http.Client, []byte) {
			seed := d.enrolApp(t, d.who["contoso"], "phone")
			b := d.browser(t)
			d.withCode(t, b, "c1", seed)
			_, err := d.s.Ungated.Holder().Invalidate(t.Context(), rstr.HolderInvalidateRequest_builder{
				Ref: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
			}.Build())
			require.NoError(t, err)

			return b, seed
		}, false},
		{"no app", func(t *testing.T, d *deployment) (*http.Client, []byte) {
			b := d.browser(t)
			d.hydra.raise("c1", "contoso-web")
			_, code := d.signIn(t, b, "c1", "erin", password)
			require.Equal(t, http.StatusOK, code)

			// A seed that is nobody's, whose code is a code of nothing here.
			return b, []byte("a seed that is nobody's at all..")
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = time.Hour })
			b, seed := c.in(t, d)

			if c.plain {
				d.hydra.raise("c2", "contoso-web")
			} else {
				d.askedAgain("c2")
			}
			_, ok := d.againSaid(t, b, "login_challenge=c2")
			x.False(ok, "/flow said again")

			res := d.codeAgain(t, b, "c2", "phone", nextCode(seed))
			x.Equal(http.StatusUnauthorized, res.StatusCode)
			x.Empty(d.hydra.acceptedAs("c2"), "hydra was told somebody")
		})
	}
}

// TestAnAppNobodyConfirmedIsNotAskedByItself: an authenticator app enrolled
// and never confirmed is no app `/flow` offers, by the rule a sign-in leaves
// it out by -- and `/again` takes a code only for an app `/flow` offered, so a
// **right** code of it is 401, Hydra is told nobody, roster is not asked, and
// `MeService/Get` still says it is unconfirmed: confirming one is the account
// page's. A name that is none of theirs is the same 401.
func TestAnAppNobodyConfirmedIsNotAskedByItself(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = time.Hour })
	erin := d.who["contoso"]

	t.Run("an app nobody confirmed", func(t *testing.T) {
		b := d.browser(t)
		d.hydra.raise("c1", "contoso-web")
		_, code := d.signIn(t, b, "c1", "erin", password)
		x.Equal(http.StatusOK, code)

		res, err := d.s.Ungated.Credential().Enrol(ctx, rstr.CredentialEnrolRequest_builder{
			Holder: rstr.HolderRef_builder{Id: erin.Bytes()}.Build(),
			Kind:   vouch.KindTotp,
			Name:   "phone",
		}.Build())
		x.NoError(err)
		seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(res.GetSeed())
		x.NoError(err)

		d.askedAgain("c2")
		_, ok := d.againSaid(t, b, "login_challenge=c2")
		x.False(ok, "an app nobody confirmed was asked for")

		verified := d.askedOf(rstr.VouchService_Verify_FullMethodName)
		again := d.codeAgain(t, b, "c2", "phone", vouch.CodeAt(seed, time.Now().Unix()/30))
		x.Equal(http.StatusUnauthorized, again.StatusCode, "a code of an app nobody confirmed was taken")
		x.Empty(d.hydra.acceptedAs("c2"), "hydra was told somebody")
		x.Equal(verified, d.askedOf(rstr.VouchService_Verify_FullMethodName), "roster was asked")

		// As erin, with a key of hers that may read her own record.
		token, sum, err := keys.Mint(keys.PrefixTenant)
		x.NoError(err)
		_, err = d.s.Ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: erin.Bytes()}.Build(), Alias: "reads-herself", Secret: sum,
			Methods: []string{rstr.MeService_Get_FullMethodName},
		}.Build())
		x.NoError(err)
		me, err := rstr.NewMeServiceClient(d.conn).Get(
			metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token), rstr.MeGetRequest_builder{}.Build())
		x.NoError(err)
		found := false
		for _, c := range me.GetCredentials() {
			if c.GetKind() == vouch.KindTotp && c.GetName() == "phone" {
				found = true
				x.True(c.GetUnconfirmed(), "a code at /again confirmed an app")
			}
		}
		x.True(found, "MeService/Get says no app called phone")
	})

	t.Run("a name that is none of theirs", func(t *testing.T) {
		seed := d.enrolApp(t, erin, "tablet")
		b := d.browser(t)
		d.hydra.raise("c3", "contoso-web")
		res := d.post(t, b, "/session", "c3", map[string]string{"alias": "erin", "password": password})
		res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode)
		res = d.post(t, b, "/session/continue", "c3", map[string]string{
			"kind": vouch.KindTotp, "name": "tablet", "secret": vouch.CodeAt(seed, time.Now().Unix()/30),
		})
		res.Body.Close()
		x.Equal(http.StatusNoContent, res.StatusCode)
		res = d.post(t, b, "/accept", "c3", nil)
		res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode)

		d.askedAgain("c4")
		_, ok := d.againSaid(t, b, "login_challenge=c4")
		x.True(ok)
		again := d.codeAgain(t, b, "c4", "laptop", nextCode(seed))
		x.Equal(http.StatusUnauthorized, again.StatusCode, "a code for a name that is none of hers was taken")
		x.Empty(d.hydra.acceptedAs("c4"), "hydra was told somebody")
	})
}

// TestADoorWhoseRoleDoesNotHoldVerifyTakesNoCodeByItself: a Login App whose
// role in the tenant does not hold `VouchService/Verify` -- a door installed
// in a tenant with an earlier release's list, not yet widened -- answers 403
// at `/again`, which the page reads as *a code by itself is not taken here*,
// and tells Hydra nothing.
func TestADoorWhoseRoleDoesNotHoldVerifyTakesNoCodeByItself(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = time.Hour })
	seed := d.enrolApp(t, d.who["contoso"], "phone")
	b := d.browser(t)
	d.withCode(t, b, "c1", seed)

	// The role the harness gives the app in contoso, less the one method.
	role, err := d.s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
		Ref: rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{
			Tenant: rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(), Alias: proto.String("front-door"),
		}.Build()}.Build(),
		Select: rstr.RoleSelect_builder{Methods: proto.Bool(true), DateUpdated: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.Contains(role.GetMethods(), rstr.VouchService_Verify_FullMethodName)
	_, err = d.s.Ungated.Role().Patch(ctx, rstr.RolePatchRequest_builder{
		Ref: rstr.RoleRef_builder{Id: role.GetId()}.Build(),
		Methods: slices.DeleteFunc(slices.Clone(role.GetMethods()), func(m string) bool {
			return m == rstr.VouchService_Verify_FullMethodName
		}),
		DateUpdated: role.GetDateUpdated(),
	}.Build())
	x.NoError(err)

	d.askedAgain("c2")
	res := d.codeAgain(t, b, "c2", "phone", nextCode(seed))
	x.Equal(http.StatusForbidden, res.StatusCode)
	x.Empty(d.hydra.acceptedAs("c2"), "hydra was told somebody")
}

// TestOnlyACodeIsAskedByItself: a kind that is not an authenticator app's is
// 400 at `/again`, for somebody it would otherwise be asked of, and Hydra is
// told nothing.
func TestOnlyACodeIsAskedByItself(t *testing.T) {
	x := require.New(t)
	d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = time.Hour })
	seed := d.enrolApp(t, d.who["contoso"], "phone")
	b := d.browser(t)
	d.withCode(t, b, "c1", seed)
	d.askedAgain("c2")

	for _, kind := range []string{vouch.KindPassword, "webauthn", ""} {
		res := d.post(t, b, "/again", "c2", map[string]string{"kind": kind, "secret": password})
		res.Body.Close()
		x.Equal(http.StatusBadRequest, res.StatusCode, "kind %q", kind)
	}
	x.Empty(d.hydra.acceptedAs("c2"), "hydra was told somebody")
}

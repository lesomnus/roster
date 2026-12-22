package account_test

import (
	"encoding/base32"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/account"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/server/vouch/vouchtest"
)

// The account page's recovery by mail, where what finishes a recovery link
// is the tenant's to say (`config.recovery_link`, #760): `POST /redeem` draws
// what roster answered, and `POST /redeem/second` takes the second proof.

// bobOf is bob, of fabrikam, who has a password and a proved address.
func bobOf(t *testing.T, d *deployment) []byte {
	t.Helper()

	h, err := d.ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Tenant: rstr.TenantRef_builder{Id: d.fabrikam.Bytes()}.Build(), Alias: z.Ptr("bob"),
		}.Build()}.Build(),
	}.Build())
	require.NoError(t, err)

	return h.GetId()
}

// fabrikamSays writes fabrikam's settings whole.
func fabrikamSays(t *testing.T, d *deployment, cfg *rstr.TenantConfig) {
	t.Helper()

	_, err := d.ungated.Tenant().Patch(t.Context(), rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Id: d.fabrikam.Bytes()}.Build(),
		Config:           cfg,
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	require.NoError(t, err)
}

// bobsApp gives bob an authenticator app called `name`, confirmed, and
// answers a code of it for now.
func bobsApp(t *testing.T, d *deployment, name string) func() string {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()
	bob := rstr.HolderRef_builder{Id: bobOf(t, d)}.Build()

	res, err := d.ungated.Credential().Enrol(ctx, rstr.CredentialEnrolRequest_builder{Holder: bob, Kind: vouch.KindTotp, Name: name}.Build())
	x.NoError(err)
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(res.GetSeed())
	x.NoError(err)

	// Confirmed, at a step two before now, so that now's code is no replay.
	row, err := d.ungated.Credential().Get(ctx, rstr.CredentialGetRequest_builder{
		Ref: rstr.CredentialRef_builder{Kind: rstr.CredentialRefByKind_builder{Holder: bob, Kind: z.Ptr(vouch.KindTotp), Name: z.Ptr(name)}.Build()}.Build(),
	}.Build())
	x.NoError(err)
	_, err = d.ungated.Credential().Patch(ctx, rstr.CredentialPatchRequest_builder{
		Ref:              rstr.CredentialRef_builder{Id: row.GetId()}.Build(),
		LastStep:         z.Ptr(time.Now().Unix()/30 - 2),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	return func() string { return vouch.CodeAt(seed, time.Now().Unix()/30) }
}

// bobsCodes makes bob a set of recovery codes.
func bobsCodes(t *testing.T, d *deployment) []string {
	t.Helper()

	res, err := d.ungated.Credential().Enrol(t.Context(), rstr.CredentialEnrolRequest_builder{
		Holder: rstr.HolderRef_builder{Id: bobOf(t, d)}.Build(), Kind: vouch.KindRecovery,
	}.Build())
	require.NoError(t, err)

	return res.GetCodes()
}

// bobRecovers asks for a recovery link for bob, as the sign-in page does,
// and answers what spending it drew.
func bobRecovers(t *testing.T, d *deployment, b *browser) (int, string) {
	t.Helper()
	x := require.New(t)

	before := d.sent("bob@fabrikam.com")
	code, _ := b.do(t, http.MethodPost, "/recover", `{"address":"bob@fabrikam.com"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusAccepted, code)
	var link string
	x.Eventually(func() bool { link = d.sent("bob@fabrikam.com"); return link != "" && link != before },
		2*time.Second, 20*time.Millisecond, "no link was mailed to bob")

	return b.spend(t, link)
}

var (
	hiddenContinuation = regexp.MustCompile(`name="continuation" value="([^"]+)"`)
	shownPassword      = regexp.MustCompile(`user-select:all">([^<]+)</code>`)
)

// second posts the second page's form: the continuation it drew, `kind`,
// `name` and `secret`.
func second(t *testing.T, d *deployment, b *browser, page, kind, name, secret string) (int, string) {
	t.Helper()

	m := hiddenContinuation.FindStringSubmatch(page)
	require.NotNil(t, m, "the second page drew no form: %s", page)

	return b.do(t, http.MethodPost, "/redeem/second?"+url.Values{"at": {d.fabrikam.String()}}.Encode(),
		url.Values{"continuation": {m[1]}, "kind": {kind}, "name": {name}, "secret": {secret}}.Encode(),
		func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") })
}

// signsIn is the first form with `password`, and what it answered.
func signsIn(t *testing.T, d *deployment, password string) (int, string) {
	t.Helper()

	body, err := json.Marshal(map[string]string{"alias": "bob", "password": password})
	require.NoError(t, err)

	return d.browser(t, "fabrikam.test").do(t, http.MethodPost, "/session", string(body),
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
}

// TestTheRecoveryPageDrawsWhatRosterAnswered: `POST /redeem`, row by row of
// what roster answers a recovery link.
func TestTheRecoveryPageDrawsWhatRosterAnswered(t *testing.T) {
	t.Run("ok: the password", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited())

		code, page := bobRecovers(t, d, d.browser(t, "fabrikam.test"))
		x.Equal(http.StatusOK, code, page)
		x.Contains(page, "Your new password")
		x.NotContains(page, "authenticator app as well")
	})

	t.Run("an app's code or a recovery code: the second page", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited())
		fabrikamSays(t, d, rstr.TenantConfig_builder{RecoveryCodes: true, RecoveryLink: []string{vouch.KindTotp, vouch.KindRecovery}}.Build())
		bobsApp(t, d, "phone")
		bobsCodes(t, d)

		code, page := bobRecovers(t, d, d.browser(t, "fabrikam.test"))
		x.Equal(http.StatusOK, code, page)
		x.Contains(page, "One more proof")
		x.NotContains(page, "Your new password", "a password was shown before the second proof")
		x.Equal(2, strings.Count(page, `action="/redeem/second?at=`+d.fabrikam.String()+`"`))
		x.Contains(page, `name="kind" value="totp"`)
		x.Contains(page, `name="name" value="phone"`)
		x.Contains(page, `The code your authenticator app <strong>phone</strong> shows`)
		x.Contains(page, `name="kind" value="recovery"`)
		x.Contains(page, "One of your recovery codes")
		x.Equal(1, strings.Count(page, `inputmode="numeric"`), "a recovery code's input was numeric, or an app's was not")
		x.Equal(2, strings.Count(page, `autocomplete="one-time-code"`))
		x.Less(strings.Index(page, `value="totp"`), strings.Index(page, `value="recovery"`), "not in roster's order")
	})

	t.Run("security keys alone: not recovered by mail", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited())
		fabrikamSays(t, d, rstr.TenantConfig_builder{RecoveryLink: []string{vouch.KindWebAuthn}}.Build())
		key := vouchtest.New(t)
		_, err := d.ungated.Credential().Enrol(t.Context(), rstr.CredentialEnrolRequest_builder{
			Holder: rstr.HolderRef_builder{Id: bobOf(t, d)}.Build(), Kind: vouch.KindWebAuthn, Name: "the yubikey",
			Attestation: key.Register(t, vouchtest.Challenge(t)),
		}.Build())
		x.NoError(err)

		code, page := bobRecovers(t, d, d.browser(t, "fabrikam.test"))
		x.Equal(http.StatusForbidden, code, page)
		x.Contains(page, "This account is not recovered by mail")
		x.Contains(page, "this link is used up")
		x.NotContains(page, "Your new password")
	})

	t.Run("an app to set up: the password, and a sentence", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited())
		fabrikamSays(t, d, rstr.TenantConfig_builder{SecondFactor: true, RecoveryLink: []string{vouch.KindTotp}}.Build())

		code, page := bobRecovers(t, d, d.browser(t, "fabrikam.test"))
		x.Equal(http.StatusOK, code, page)
		x.Contains(page, "Your new password")
		x.Contains(page, "Your organisation asks for an authenticator app as well. You set one up when you sign in with this password.")

		// And that password begins a sign-in that sets the app up.
		m := shownPassword.FindStringSubmatch(page)
		x.NotNil(m)
		code, body := signsIn(t, d, m[1])
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, `"enrol":["totp"]`, body)
		code, _ = signsIn(t, d, "correct horse battery staple")
		x.Equal(http.StatusUnauthorized, code, "the password bob had still worked")
	})

	t.Run("the link held and nothing finishes it: not recovered by mail", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited())
		bobsApp(t, d, "phone")

		b := d.browser(t, "fabrikam.test")
		code, page := bobRecovers(t, d, b)
		x.Equal(http.StatusForbidden, code, page)
		x.Contains(page, "This account is not recovered by mail")
		x.NotContains(page, "Your new password")

		code, body := signsIn(t, d, "correct horse battery staple")
		x.Equal(http.StatusOK, code, "the password bob had is not the one roster takes: %s", body)
	})

	t.Run("anything else: not a link", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited())

		code, body := d.browser(t, "fabrikam.test").do(t, http.MethodPost, "/redeem?"+url.Values{"at": {d.fabrikam.String()}}.Encode(),
			"token=rl_nothing", func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") })
		x.Equal(http.StatusNotFound, code, body)
		x.Contains(body, "this link is not one, or is no longer")
	})
}

// TestTheSecondProofOfARecoveryFinishesItOrUsesTheLinkUp: `POST
// /redeem/second` with the app's right code, or a recovery code, is the
// password; a wrong one is 401 and the one page, the password unchanged and
// the attempt spent; a kind this page does not take is the same.
func TestTheSecondProofOfARecoveryFinishesItOrUsesTheLinkUp(t *testing.T) {
	t.Run("the app's code", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited())
		fabrikamSays(t, d, rstr.TenantConfig_builder{RecoveryLink: []string{vouch.KindTotp}}.Build())
		code := bobsApp(t, d, "phone")

		b := d.browser(t, "fabrikam.test")
		_, page := bobRecovers(t, d, b)
		status, done := second(t, d, b, page, vouch.KindTotp, "phone", code())
		x.Equal(http.StatusOK, status, done)
		x.Contains(done, "Your new password")
		x.NotContains(done, "authenticator app as well")

		// And it is the password: the old one is not.
		m := shownPassword.FindStringSubmatch(done)
		x.NotNil(m)
		status, _ = signsIn(t, d, "correct horse battery staple")
		x.Equal(http.StatusUnauthorized, status)
		status, body := signsIn(t, d, m[1])
		x.Equal(http.StatusOK, status, body)
	})

	t.Run("a recovery code", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited())
		fabrikamSays(t, d, rstr.TenantConfig_builder{RecoveryCodes: true, RecoveryLink: []string{vouch.KindRecovery}}.Build())
		bobsApp(t, d, "phone")
		set := bobsCodes(t, d)

		b := d.browser(t, "fabrikam.test")
		_, page := bobRecovers(t, d, b)
		x.NotContains(page, `value="totp"`, "an app the tenant does not list was asked")
		status, done := second(t, d, b, page, vouch.KindRecovery, "", set[0])
		x.Equal(http.StatusOK, status, done)
		x.Contains(done, "Your new password")
	})

	t.Run("a wrong code, and the attempt spent", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited())
		fabrikamSays(t, d, rstr.TenantConfig_builder{RecoveryLink: []string{vouch.KindTotp}}.Build())
		code := bobsApp(t, d, "phone")

		b := d.browser(t, "fabrikam.test")
		_, page := bobRecovers(t, d, b)
		status, wrong := second(t, d, b, page, vouch.KindTotp, "phone", "000000")
		x.Equal(http.StatusUnauthorized, status, wrong)
		x.Contains(wrong, "That proof was not right, or this recovery has run out. Nothing has changed")
		x.Contains(wrong, "The link is used up. Ask for another at the sign-in page.")
		x.NotContains(wrong, "Your new password")

		status, again := second(t, d, b, page, vouch.KindTotp, "phone", code())
		x.Equal(http.StatusUnauthorized, status, "a spent attempt was finished: %s", again)
		x.Equal(wrong, again, "two pages for one answer")

		status, body := signsIn(t, d, "correct horse battery staple")
		x.Equal(http.StatusOK, status, "the password bob had is not the one roster takes: %s", body)
	})

	t.Run("a kind this page does not take", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited())
		fabrikamSays(t, d, rstr.TenantConfig_builder{RecoveryLink: []string{vouch.KindTotp}}.Build())
		bobsApp(t, d, "phone")

		b := d.browser(t, "fabrikam.test")
		_, page := bobRecovers(t, d, b)
		status, body := second(t, d, b, page, vouch.KindWebAuthn, "", "{}")
		x.Equal(http.StatusUnauthorized, status, body)
		x.Contains(body, "Not recovered")
	})
}

// TestTheSecondPageEscapesWhatItIsGivenAndSaysWhatIsLocked: a name is
// somebody's own words, and reaches the page escaped, in the label and in the
// form; a row that is locked has no form and says until when.
func TestTheSecondPageEscapesWhatItIsGivenAndSaysWhatIsLocked(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	fabrikamSays(t, d, rstr.TenantConfig_builder{RecoveryCodes: true, RecoveryLink: []string{vouch.KindTotp, vouch.KindRecovery}}.Build())
	const name = `<script>alert("x")</script>&`
	bobsApp(t, d, name)
	bobsApp(t, d, "locked phone")
	bobsCodes(t, d)

	until := time.Now().Add(time.Hour).UTC()
	bob := rstr.HolderRef_builder{Id: bobOf(t, d)}.Build()
	row, err := d.ungated.Credential().Get(t.Context(), rstr.CredentialGetRequest_builder{
		Ref: rstr.CredentialRef_builder{Kind: rstr.CredentialRefByKind_builder{Holder: bob, Kind: z.Ptr(vouch.KindTotp), Name: z.Ptr("locked phone")}.Build()}.Build(),
	}.Build())
	x.NoError(err)
	_, err = d.ungated.Credential().Patch(t.Context(), rstr.CredentialPatchRequest_builder{
		Ref:              rstr.CredentialRef_builder{Id: row.GetId()}.Build(),
		DateUnlocked:     timestamppb.New(until),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	code, page := bobRecovers(t, d, d.browser(t, "fabrikam.test"))
	x.Equal(http.StatusOK, code, page)
	x.NotContains(page, "<script>")
	x.Contains(page, `&lt;script&gt;alert(&quot;x&quot;)&lt;/script&gt;&amp;`)
	x.Equal(2, strings.Count(page, `action="/redeem/second?`), "a locked row was given a form, or another was not")
	x.Contains(page, "<strong>locked phone</strong> shows: too many wrong tries; it is locked until "+until.Format("2 January 2006, 15:04 UTC"))
}

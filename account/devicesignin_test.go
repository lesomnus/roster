package account_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/account"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/keys"
)

// TestOnlyABeginThatAsksForASignInIsOne: the person approving is told which it
// is, beside what it may call, and the key is marked with that and nothing else.
// The page writes its sentence from this answer alone (`ts/account/asked.ts`).
func TestOnlyABeginThatAsksForASignInIsOne(t *testing.T) {
	d := serve(t, account.Invited(), terminal)
	mints(t, d)
	appOfTerminals(t, d)
	term, her := d.browser(t, "contoso.test"), browserOf(t, d)

	const get = "/loft.AssetService/Get"
	for name, c := range map[string]struct {
		says    string
		signIn  bool
		methods []string
	}{
		"signs-in":         {`,"sign_in":true`, true, []string{}},
		"signs-in-for-one": {`,"sign_in":true,"allow":["` + get + `"]`, true, []string{get}},
		"left-out":         {``, false, []string{}},
		"said-not":         {`,"sign_in":false,"allow":["` + get + `"]`, false, []string{get}},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			device, user := scopedTerminal(t, term, `{"name":"`+name+`","app":"loft"`+c.says+`}`)

			code, body := her.do(t, http.MethodGet, "/device/pending?user_code="+user, "", nil)
			x.Equal(http.StatusOK, code, body)
			var shown struct {
				SignIn  *bool    `json:"sign_in"`
				Methods []string `json:"methods"`
			}
			x.NoError(json.Unmarshal([]byte(body), &shown))
			x.NotNil(shown.SignIn, "not told whether it is a sign-in: %s", body)
			x.Equal(c.signIn, *shown.SignIn)
			x.Equal(c.methods, shown.Methods)

			code, body = approves(t, her, user, false)
			x.Equal(http.StatusOK, code, body)
			code, body = asked(t, term, device)
			x.Equal(http.StatusOK, code, body)
			var got struct{ Token string }
			x.NoError(json.Unmarshal([]byte(body), &got))
			k, err := d.ungated.ApiKey().Get(context.Background(), rstr.ApiKeyGetRequest_builder{
				Ref: rstr.ApiKeyRef_builder{Secret: keys.Sum(got.Token)}.Build(),
			}.Build())
			x.NoError(err)
			x.Equal(c.signIn, k.GetSignIn())
		})
	}
}

// TestADelegationIsNoSignIn: asked for as both, it is refused at the begin, and
// one asked for alone is shown as none.
func TestADelegationIsNoSignIn(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited(), terminal, lived(core.DelegationLife))
	mints(t, d)
	appOfTerminals(t, d)
	term, her := d.browser(t, "contoso.test"), browserOf(t, d)

	const asks = `{"name":"loft","app":"loft","delegate":true,"allow":["/roster.MeService/Get"]`
	code, body := term.do(t, http.MethodPost, "/device/begin", asks+`,"sign_in":true}`, nil)
	x.Equal(http.StatusBadRequest, code, body)
	x.Equal("sign_in: a delegation is no key, and signing out everywhere ends it already; ask for one or the other\n", body)

	_, user := scopedTerminal(t, term, asks+`}`)
	code, body = her.do(t, http.MethodGet, "/device/pending?user_code="+user, "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"sign_in":false`)
}

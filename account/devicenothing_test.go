package account_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/cli"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/keys"
)

// TestATerminalForAnAppMayAskToBeAllowedNothing.
//
// `/device/begin` refused every empty `allow`. With an `app` it takes one, left
// out or empty; the person approving is told it allows nothing, as `[]` and not
// `null`, beside its scope and its end; and their yes makes it, though they hold
// nothing at the app. For no app, and for a delegation, it is refused at the
// begin, each saying which.
func TestATerminalForAnAppMayAskToBeAllowedNothing(t *testing.T) {
	d := serve(t, account.Invited(), terminal, lived(core.DelegationLife))
	mints(t, d)
	// An app at which erin holds nothing.
	bar, err := d.ungated.Holder().Add(context.Background(), rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(), Alias: "bar",
	}.Build())
	require.NoError(t, err)
	term := d.browser(t, "contoso.test")
	her := approving(t, d)

	for name, allow := range map[string]string{"left-out": ``, "empty": `,"allow":[]`} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			device, user := scopedTerminal(t, term, `{"name":"`+name+`","app":"bar","scope":"wiki.example.com"`+allow+`}`)

			code, body := her.do(t, http.MethodGet, "/device/pending?user_code="+user, "", nil)
			x.Equal(http.StatusOK, code, body)
			x.Contains(body, `"methods":[]`)
			x.Contains(body, `"scope":"wiki.example.com"`)

			code, body = approves(t, her, user, false)
			x.Equal(http.StatusOK, code, body)
			code, body = asked(t, term, device)
			x.Equal(http.StatusOK, code, body)
			var got struct{ Token string }
			x.NoError(json.Unmarshal([]byte(body), &got))

			k, err := d.ungated.ApiKey().Get(context.Background(), rstr.ApiKeyGetRequest_builder{
				Ref: rstr.ApiKeyRef_builder{Secret: keys.Sum(got.Token)}.Build(),
				Select: rstr.ApiKeySelect_builder{
					App: rstr.HolderSelect_builder{}.Build(), Holder: rstr.HolderSelect_builder{}.Build(),
				}.Build(),
			}.Build())
			x.NoError(err)
			x.Equal(bar.GetId(), k.GetApp().GetId())
			x.Equal(d.erin, k.GetHolder().GetId())
			x.Empty(k.GetMethods())
		})
	}

	const (
		rosters   = "allow: which methods this terminal may call; only a key for an app may allow nothing\n"
		delegated = "allow: which methods the app may call as you; a delegation that allows nothing opens no door\n"
	)
	for body, words := range map[string]string{
		`{"name":"laptop"}`:                             rosters,
		`{"name":"laptop","allow":[]}`:                  rosters,
		`{"name":"laptop","app":" "}`:                   rosters,
		`{"name":"laptop","delegate":true}`:             delegated,
		`{"name":"laptop","app":"bar","delegate":true}`: delegated,
	} {
		code, said := term.do(t, http.MethodPost, "/device/begin", body, nil)
		require.Equal(t, http.StatusBadRequest, code, body)
		require.Equal(t, words, said, body)
	}
}

// TestTheCommandSignsATerminalInForAnAppAndAsksForNothing is `roster sign-in
// --app` with no `--allow`, and a `--scope`: what the person is shown is it as
// it was given, and so is what the key carries.
func TestTheCommandSignsATerminalInForAnAppAndAsksForNothing(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited(), terminal)
	mints(t, d)
	appOfTerminals(t, d)
	her := approving(t, d)

	users := make(chan string, 4)
	said := regexp.MustCompile(`and type\s+([A-Z]{4}-[A-Z]{4})`)
	say := func(f string, a ...any) (int, error) {
		if m := said.FindStringSubmatch(fmt.Sprintf(f, a...)); m != nil {
			users <- m[1]
		}

		return 0, nil
	}
	const scope = " wiki.example.com  read-only"
	shown := make(chan string, 1)
	go func() {
		defer close(shown)
		select {
		case user := <-users:
			_, body := her.do(t, http.MethodGet, "/device/pending?user_code="+user, "", nil)
			shown <- body
			_, _ = her.do(t, http.MethodPost, "/device/approve", `{"user_code":"`+user+`"}`, nil)
		case <-time.After(20 * time.Second):
		}
	}()

	ctx, stop := context.WithTimeout(t.Context(), 45*time.Second)
	defer stop()
	key, err := cli.SignIn(ctx, say, &http.Client{Transport: hostIs{name: "contoso.test"}}, d.app.URL, "laptop", "loft", scope, nil)
	x.NoError(err)
	var pending struct {
		App, Scope string
		SignIn     bool `json:"sign_in"`
	}
	x.NoError(json.Unmarshal([]byte(<-shown), &pending))
	x.Equal("loft", pending.App)
	x.Equal(scope, pending.Scope)
	x.True(pending.SignIn)
	k, err := d.ungated.ApiKey().Get(context.Background(), rstr.ApiKeyGetRequest_builder{
		Ref: rstr.ApiKeyRef_builder{Secret: keys.Sum(key)}.Build(),
	}.Build())
	x.NoError(err)
	x.Empty(k.GetMethods())
	x.True(k.GetSignIn(), "the command signs somebody in")
	x.Equal(scope, k.GetScope())
}

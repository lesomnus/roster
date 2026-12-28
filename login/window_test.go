package login_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/internal/idptest"
	"github.com/lesomnus/roster/login"
	"github.com/lesomnus/roster/rstr"
)

// Advance only the Login App's clock. Both the browser cookie and its
// delegation still work at roster, and there is no watcher to revoke either.
func TestTheEndOfTheWindowRefusesRememberedLoginAndConsent(t *testing.T) {
	x := require.New(t)
	start := time.Now().UTC().Truncate(time.Second)
	clock := &moved{at: start}
	d := serveAs(t, login.Skip, func(c *login.Config) {
		c.Now = clock.now
		c.Remember = time.Hour
	})
	erin := d.who["contoso"]
	_, err := d.s.Ungated.Holder().Patch(t.Context(), rstr.HolderPatchRequest_builder{
		Ref:              rstr.HolderRef_builder{Id: erin.Bytes()}.Build(),
		DateStarted:      timestamppb.New(start),
		DateExpired:      timestamppb.New(start.Add(time.Minute)),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)
	b := d.browser(t)
	d.hydra.raiseWith("c1", "contoso-web", "openid")
	_, code := d.signIn(t, b, "c1", "erin", password)
	x.Equal(http.StatusOK, code)

	clock.pass(time.Minute)
	d.hydra.consents("c1")
	res, err := b.Get(d.app.URL + "/consent?consent_challenge=c1")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)
	x.Equal(1, d.hydra.refusedConsent("c1"))

	d.hydra.remembers("c2", "contoso-web", erin.String())
	d.hydra.mu.Lock()
	d.hydra.asking["c2"] = url.Values{"prompt": {"none"}}
	d.hydra.mu.Unlock()
	res, err = b.Get(d.app.URL + "/login?login_challenge=c2")
	x.NoError(err)
	res.Body.Close()
	x.Equal("login_required", d.hydra.refusedLogin("c2"))
	x.Empty(d.hydra.acceptedAs("c2"))
}

// The incoming session belongs to a different tenant. Only the delegation
// minted from the new claim can authorize the callback.
func TestProviderLoginUsesTheNewDelegationAndItsWindow(t *testing.T) {
	x := require.New(t)
	start := time.Now().UTC().Truncate(time.Second)
	clock := &moved{at: start}
	d := serveAs(t, login.Skip, func(c *login.Config) {
		c.Now = clock.now
		c.Remember = time.Hour
	})
	b := d.browser(t)
	d.hydra.raise("old", "fabrikam-web")
	_, code := d.signIn(t, b, "old", "erin", password)
	x.Equal(http.StatusOK, code)

	p := idptest.New(t, "login-app")
	p.Subject = "erin-at-entra"
	d.connect(t, p, "entra")
	d.identity(t, "entra", p.Subject)
	erin := d.who["contoso"]
	_, err := d.s.Ungated.Holder().Patch(t.Context(), rstr.HolderPatchRequest_builder{
		Ref:              rstr.HolderRef_builder{Id: erin.Bytes()}.Build(),
		DateExpired:      timestamppb.New(start.Add(time.Minute)),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	d.hydra.raise("new", "contoso-web")
	x.Equal(http.StatusSeeOther, d.through(t, b, "new", "entra").StatusCode)
	x.Equal(erin.String(), d.hydra.acceptedAs("new"))
	d.hydra.mu.Lock()
	seconds := d.hydra.rememberFor
	d.hydra.mu.Unlock()
	x.Equal(int64(60), seconds)

	// This clock crosses the boundary before the server's. A refusal
	// here reaches neither Hydra nor the browser as a new sign-in.
	clock.pass(time.Minute)
	before := d.delegations(t)
	d.hydra.raise("late", "contoso-web")
	x.Equal(http.StatusForbidden, d.through(t, b, "late", "entra").StatusCode)
	x.Empty(d.hydra.acceptedAs("late"))
	x.ElementsMatch(before, d.delegations(t))
}

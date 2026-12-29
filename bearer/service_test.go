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

const otherApp = "11121314-1516-1718-191a-1b1c1d1e1f20"

func TestServicePolicyNamesOneHolderAndOneExactPermission(t *testing.T) {
	x := require.New(t)
	x.True(bearer.ValidID(kim))
	for _, id := range []string{"", "kim", strings.ToUpper(kim), kim + " ", strings.ReplaceAll(kim, "-", ""), "00000000-0000-0000-0000-000000000000"} {
		x.False(bearer.ValidID(id), id)
	}
	x.True(bearer.ValidPermission(read))
	x.True(bearer.ValidPermission("/dept.v2_payroll.Entry/Allow"))
	for _, v := range []string{"", "/loft.*/*", "/loft.FileService/*", "/loft.FileService/Read ", "/FileService/Read", "/loft..FileService/Read", "/loft.Files/Read/More", "/loft.Files/Read.Only"} {
		x.False(bearer.ValidPermission(v), v)
	}
}

func TestServiceGrantsAreReadFreshForTheNamedApp(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	const self = `{"ref":{"id":"AQIDBAUGBwgJCgsMDQ4PEA=="}}`
	const other = `{"ref":{"id":"AQIDBAUGBwgJCgsMDQ4PEA=="},"app":{"id":"ERITFBUWFxgZGhscHR4fIA=="}}`
	request, answer := self, `{"everywhere":["/loft.FileService/*"]}`
	c := callers(t, func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/Reaches") {
			return fake(r)
		}
		body, err := io.ReadAll(r.Body)
		x.NoError(err)
		x.JSONEq(request, string(body))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(answer))}, nil
	}, nil)
	// Subject has populated the app's ordinary thirty-second cache.
	person, err := c.Subject(ctx, kim, time.Now())
	x.NoError(err)
	x.True(person.May(read))
	check := func(app string, want bool) {
		t.Helper()
		allowed, err := c.Allows(ctx, kim, app, read)
		x.NoError(err)
		x.Equal(want, allowed)
	}
	check("", true)
	answer = `{"methods":["/loft.FileService/Read"],"everywhere":[]}`
	check("", false) // The remaining grant covers only one site.
	request = other
	answer = `{"everywhere":["/loft.FileService/Read"]}`
	check(otherApp, true)
	answer = `{}`
	check(otherApp, false)
}

func TestAServiceDoesNotAdmitOnAnUnknownOrUnavailableGrant(t *testing.T) {
	x := require.New(t)
	status, response := 404, `{"code":"not_found"}`
	c := callers(t, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(response))}, nil
	}, nil)
	check := func(holder, app, permission string, why error) {
		t.Helper()
		ok, err := c.Allows(t.Context(), holder, app, permission)
		x.False(ok)
		x.ErrorIs(err, why)
	}
	check(kim, "", read, bearer.ErrRefused)
	status, response = 403, `{"code":"permission_denied"}`
	check(kim, otherApp, read, bearer.ErrUnreachable) // Roster refused the requesting app.
	status, response = 200, `not a response`
	check(kim, "", read, bearer.ErrUnreachable)
	response = `{"everywhere":["/*.*/*"]}`
	check("", "", read, bearer.ErrRefused)
	check(kim, "invalid", read, bearer.ErrUnreachable)
	check(kim, "", "/loft.*/*", bearer.ErrUnreachable)
}

func TestAServiceHoldsAKeyToItsOwnActions(t *testing.T) {
	x := require.New(t)
	x.False(bearer.Caller{}.AllowsServiceKey("", read))
	x.False(bearer.Caller{}.IdentityOnlyKey())
	ctx := t.Context()
	person, err := callers(t, fake, nil).Subject(ctx, kim, time.Now())
	x.NoError(err)
	x.False(person.AllowsServiceKey("", read))
	x.False(person.IdentityOnlyKey())

	for _, tc := range []struct {
		grant                            string
		read, write, other, identityOnly bool
	}{
		{`"actions":[]`, true, true, true, true},
		{`"anyAction":true`, true, true, true, false},
		{`"actions":["/loft.FileService/Read"]`, true, false, false, false},
		{`"actions":["/loft.*/*"]`, true, true, false, false},
	} {
		c := callers(t, func(r *http.Request) (*http.Response, error) {
			if !strings.HasSuffix(r.URL.Path, "/Introspect") {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
			}
			out := fmt.Sprintf(`{"id":"AQIDBAUGBwgJCgsMDQ4PEA==","grant":{"anyTenant":true,"anySet":true,%s}}`, tc.grant)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(out))}, nil
		}, nil)
		key, err := c.Key(ctx, "rt_for_door")
		x.NoError(err)
		x.Equal(tc.read, key.AllowsServiceKey("", read), tc.grant)
		x.Equal(tc.write, key.AllowsServiceKey("", write), tc.grant)
		x.Equal(tc.other, key.AllowsServiceKey(otherApp, read), tc.grant)
		x.Equal(tc.identityOnly, key.IdentityOnlyKey(), tc.grant)
		x.False(key.May(read), "no holder grant")
	}
}

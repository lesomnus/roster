package bearer_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/bearer"
)

const (
	profileHolder = "AQIDBAUGBwgJCgsMDQ4PEA=="
	profileTenant = "ERITFBUWFxgZGhscHR4fIA=="
	profileAt     = "11121314-1516-1718-191a-1b1c1d1e1f20"
	profileGet    = "/roster.HolderService/Get"
	profileList   = "/roster.EmailService/List"
	account       = `{"id":"` + profileHolder + `","tenant":{"id":"` + profileTenant + `"},"alias":"kim"}`
	owner         = `"holder":{"id":"` + profileHolder + `"},"tenantId":"` + profileTenant + `"`
	verified      = `"dateVerified":"2026-12-12T10:00:00.012345Z"`
	work          = `{` + owner + `,` + verified + `,"address":"kim+ops@work.example"}`
)

func profileReply(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestProfileDomainsNameOneExactMailDomain(t *testing.T) {
	x := require.New(t)
	for _, d := range []string{"local", "work.example", "xn--bcher-kva.example", strings.Repeat("a", 63) + ".com"} {
		x.True(bearer.ValidEmailDomain(d), d)
	}
	for _, d := range []string{"", "Work.example", ".work.example", "work.example.", "work..example",
		"*.work.example", "@work.example", " work.example", "work.example ", "a.b\r\n",
		"work.example:80", "work.ex_ample", "work-.example", "-work.example", "회사.example",
		"192.0.2.1", "::1", "[::1]", strings.Repeat("a", 64), strings.Repeat("test.", 51) + "test"} {
		x.False(bearer.ValidEmailDomain(d), d)
	}
}

// Every page must be about the same holder. A second matching address
// on a later page makes the first ambiguous.
func TestProfileAsksAsTheAppAndReadsEveryPageOnEachCall(t *testing.T) {
	x := require.New(t)
	req := 0
	get, page := account, `{"items":[`+work+`]}`
	c := callers(t, func(r *http.Request) (*http.Response, error) {
		x.Equal("Bearer rk_x", r.Header.Get("Authorization"))
		x.Equal("@acme", r.Header.Get("roster-at"))
		x.Empty(r.Header.Get("roster-as"))
		body, err := io.ReadAll(r.Body)
		x.NoError(err)
		req++
		switch req % 3 {
		case 1:
			x.Equal(profileGet, r.URL.Path)
			x.JSONEq(`{"ref":{"id":"`+profileHolder+`"},"select":{"tenant":{"dateClosed":true},"alias":true,
				"dateInvalidated":true,"dateDisabled":true,"dateStarted":true,"dateExpired":true,"dateErased":true}}`, string(body))
			return profileReply(200, get)
		case 2:
			x.Equal(profileList, r.URL.Path)
			x.JSONEq(`{"filters":[{"holder":{"id":"`+profileHolder+`"}}],"size":100,
				"select":{"holder":{},"tenantId":true,"address":true,"dateVerified":true,"dateErased":true}}`, string(body))
			return profileReply(200, `{"items":[{`+owner+`,"address":"unverified@work.example"},
				{`+owner+`,`+verified+`,"address":"older@other.example"},
				{`+owner+`,`+verified+`,"address":"sub@team.work.example"},
				{`+owner+`,`+verified+`,"address":"gone@work.example","dateErased":"2026-12-20T00:00:00Z"}],"next":"last"}`)
		default:
			x.Equal(profileList, r.URL.Path)
			x.JSONEq(`{"filters":[{"holder":{"id":"`+profileHolder+`"}}],"size":100,"after":"last",
				"select":{"holder":{},"tenantId":true,"address":true,"dateVerified":true,"dateErased":true}}`, string(body))
			return profileReply(200, page)
		}
	}, nil)
	got, err := c.Profile(t.Context(), kim, profileAt, true, "work.example")
	x.NoError(err)
	x.Equal(bearer.Profile{Alias: "kim", Email: "kim+ops@work.example"}, got)

	get = strings.Replace(account, "kim", "kim-lee", 1)
	page = strings.Replace(page, "kim+ops", "new", 1)
	got, err = c.Profile(t.Context(), kim, "", true, "work.example")
	x.NoError(err)
	x.Equal(bearer.Profile{Alias: "kim-lee", Email: "new@work.example"}, got)

	page = `{}`
	got, err = c.Profile(t.Context(), kim, profileAt, true, "work.example")
	x.ErrorIs(err, bearer.ErrRefused)
	x.Empty(got)
	x.Equal(9, req)
}

func TestProfileRequestsOnlyConfiguredFields(t *testing.T) {
	x := require.New(t)
	withAlias := true
	c := callers(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == profileGet {
			body, err := io.ReadAll(r.Body)
			x.NoError(err)
			x.Equal(withAlias, strings.Contains(string(body), `"alias"`))
			if withAlias {
				return profileReply(200, strings.Replace(account, `,"alias":"kim"`, "", 1))
			}
			return profileReply(200, account)
		}
		x.False(withAlias, "alias alone needs no access to email")
		x.Equal(profileList, r.URL.Path)
		return profileReply(200, `{"items":[`+work+`]}`)
	}, nil)
	got, err := c.Profile(t.Context(), kim, "", true, "")
	x.NoError(err)
	x.Empty(got.Alias)
	withAlias = false
	got, err = c.Profile(t.Context(), kim, "", false, "work.example")
	x.NoError(err)
	x.Equal(bearer.Profile{Email: "kim+ops@work.example"}, got)
}

func TestProfileRejectsAnInactiveOrMismatchedHolder(t *testing.T) {
	x := require.New(t)
	badID := strings.Replace(account, profileHolder, profileTenant, 1)
	noTenant := strings.Replace(account, profileTenant, "", 1)
	for _, body := range []string{badID, noTenant, "{}", strings.Replace(account, "kim", "a\\rb", 1)} {
		c := callers(t, func(*http.Request) (*http.Response, error) {
			return profileReply(200, body)
		}, nil)
		got, err := c.Profile(t.Context(), kim, profileAt, true, "")
		x.Empty(got)
		x.ErrorIs(err, bearer.ErrUnreachable)
	}
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ who, tenant, date string }{
		{"kim", "", ""}, {kim, "tenant", ""}, {kim, kim, ""},
		{kim, "", "dateDisabled"}, {kim, "", "dateErased"}, {kim, "", "dateClosed"},
		{kim, "", "dateStarted"}, {kim, "", "dateExpired"},
	} {
		c := callers(t, func(r *http.Request) (*http.Response, error) {
			x.True(bearer.ValidID(tc.who) && (tc.tenant == "" || bearer.ValidID(tc.tenant)))
			x.Equal(profileGet, r.URL.Path)
			stamp := now
			if tc.date == "dateStarted" {
				stamp = stamp.Add(time.Second)
			}
			field := fmt.Sprintf(`"%s":%q,`, tc.date, stamp.Format(time.RFC3339))
			if tc.date == "dateClosed" {
				return profileReply(200, strings.Replace(account, `"tenant":{`, `"tenant":{`+field, 1))
			}
			return profileReply(200, "{"+field+account[1:])
		}, func() time.Time { return now })
		got, err := c.Profile(t.Context(), tc.who, tc.tenant, true, "work.example")
		x.Empty(got)
		x.ErrorIs(err, bearer.ErrRefused)
	}
}

func TestProfileCannotReturnAnIncompleteOrAmbiguousAddress(t *testing.T) {
	const first = `{"items":[` + work + `],"next":"second"}`
	const errBody = `"message":"private-name@work.example"}`
	for _, tc := range []struct {
		name   string
		status int
		page   string
		want   error
	}{
		{"another matching address", 200, `{"items":[` + strings.Replace(work, "kim+ops", "new", 1) + `]}`, bearer.ErrRefused},
		{"another holder", 200, strings.Replace(first, profileHolder, profileTenant, 1), bearer.ErrUnreachable},
		{"another tenant", 200, strings.Replace(first, profileTenant, profileHolder, 1), bearer.ErrUnreachable},
		{"no owner", 200, `{"items":[{}]}`, bearer.ErrUnreachable},
		{"invalid address", 200, strings.Replace(first, "kim+ops", "private-name\\n", 1), bearer.ErrUnreachable},
		{"invalid stamp", 200, strings.Replace(first, "2026-12-12T10:00:00.012345Z", "private-name", 1), bearer.ErrUnreachable},
		{"null page", 200, "null", bearer.ErrUnreachable},
		{"empty nonterminal page", 200, `{"next":"more"}`, bearer.ErrUnreachable},
		{"repeated cursor", 200, strings.Replace(first, "work.example", "other.example", 1), bearer.ErrUnreachable},
		{"holder gone", 404, `{"code":"not_found",` + errBody, bearer.ErrRefused},
		{"app lacks permission", 403, `{"code":"permission_denied",` + errBody, bearer.ErrUnreachable},
		{"server error", 500, `{"code":"internal",` + errBody, bearer.ErrUnreachable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			n := 0
			c := callers(t, func(r *http.Request) (*http.Response, error) {
				n++
				switch n {
				case 1:
					return profileReply(200, account)
				case 2:
					return profileReply(200, first)
				default:
					x.Equal(3, n)
					return profileReply(tc.status, tc.page)
				}
			}, nil)
			got, err := c.Profile(t.Context(), kim, "", true, "work.example")
			x.ErrorIs(err, tc.want)
			x.NotContains(err.Error(), "private-name")
			x.Empty(got)
		})
	}
}

func TestProfileChecksTheWindowAgainAfterReadingAddresses(t *testing.T) {
	end := time.Date(2028, 3, 14, 2, 0, 0, 0, time.UTC)
	now := end.Add(-time.Second)
	c := callers(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == profileGet {
			return profileReply(200, `{"dateExpired":"`+end.Format(time.RFC3339)+`",`+account[1:])
		}
		now = end
		return profileReply(200, `{"items":[`+work+`]}`)
	}, func() time.Time { return now })
	got, err := c.Profile(t.Context(), kim, "", true, "work.example")
	require.ErrorIs(t, err, bearer.ErrRefused)
	require.Empty(t, got)
}

func TestProfileSharesOneDeadlineAcrossCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := require.New(t)
		c := callers(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == profileGet {
				time.Sleep(bearer.Wait / 2)
				return profileReply(200, account)
			}
			<-r.Context().Done()
			return nil, errors.New("private-name")
		}, nil)
		start := time.Now()
		got, err := c.Profile(t.Context(), kim, "", true, "work.example")
		x.ErrorIs(err, bearer.ErrUnreachable)
		x.NotContains(err.Error(), "private-name")
		x.Empty(got)
		x.Equal(bearer.Wait, time.Since(start))

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err = c.Profile(ctx, kim, "", true, "work.example")
		x.ErrorIs(err, context.Canceled)
	})
}

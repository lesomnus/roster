package bearer_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	meRead       = "/roster.MeService/Get"
	memberRead   = "/roster.GroupMembershipService/List"
	exposureRead = "/roster.GroupExposureService/List"
	identityRead = "/roster.IdentityService/List"
	doorGrants   = `{"id":"AQIDBAUGBwgJCgsMDQ4PEg==","tenant":"` + profileTenant + `","everySite":true,"methods":["/roster.*/*"]}`
	member       = `{"holder":{"id":"` + profileHolder + `"},"group":{"id":"AQIDBAUGBwgJCgsMDQ4PEw=="}}`
	shown        = `{"client":"Page","group":{"id":"AQIDBAUGBwgJCgsMDQ4PEw==","tenant":{"id":"` + profileTenant + `"},"alias":"staff"}}`
	linked       = `{` + owner + `,"provider":"github","subject":"org:123"}`
)

func TestAssertionClaimSelectors(t *testing.T) {
	x := require.New(t)
	x.True(bearer.ValidGroupClient("Page.A"))
	x.True(bearer.ValidGroupClient(strings.Repeat("x", 255)))
	for _, v := range []string{"", "a b", "a\tb", "a\u00a0b", "a\x00", strings.Repeat("x", 256)} {
		x.False(bearer.ValidGroupClient(v))
	}
	x.True(bearer.ValidIdentityProvider("github-org-1"))
	for _, v := range []string{"", "*", "GitHub", "role:a", "a--b", strings.Repeat("x", 64)} {
		x.False(bearer.ValidIdentityProvider(v))
	}
	c := callers(t, func(r *http.Request) (*http.Response, error) {
		t.Fatal("an unrequested or invalid policy should not call roster")
		return nil, nil
	}, nil)
	gs, ids, err := c.AssertionClaims(t.Context(), kim, profileAt, "", nil)
	x.NoError(err)
	x.Nil(gs)
	x.Nil(ids)
	_, _, err = c.AssertionClaims(t.Context(), kim, profileAt, "", []string{"github", "github"})
	x.ErrorIs(err, bearer.ErrUnreachable)
	_, _, err = c.AssertionClaims(t.Context(), kim, "", "Page", nil)
	x.ErrorIs(err, bearer.ErrRefused)
}

// A later page of memberships and a later page of linked accounts can
// supply the only allowed values. Each exposure query stays within roster's
// filter limit and names only the configured client.
func TestAssertionClaimsReadEveryPageAndBatchTheExposureQueries(t *testing.T) {
	x := require.New(t)
	var batches []int
	linkedPage := false
	c := callers(t, func(r *http.Request) (*http.Response, error) {
		x.Equal("Bearer rk_x", r.Header.Get("Authorization"))
		x.Equal("@acme", r.Header.Get("roster-at"))
		x.Empty(r.Header.Get("roster-as"))
		raw, err := io.ReadAll(r.Body)
		x.NoError(err)
		var req struct {
			After   string
			Filters []json.RawMessage
		}
		x.NoError(json.Unmarshal(raw, &req))
		switch r.URL.Path {
		case profileGet:
			return profileReply(200, account)
		case meRead:
			return profileReply(200, doorGrants)
		case memberRead:
			x.JSONEq(`{"holder":{"id":"`+profileHolder+`"}}`, string(req.Filters[0]))
			if req.After == "" {
				var rows []string
				for i := 1; i <= 33; i++ {
					id := base64.StdEncoding.EncodeToString(append(make([]byte, 15), byte(i)))
					rows = append(rows, strings.Replace(member, "AQIDBAUGBwgJCgsMDQ4PEw==", id, 1))
				}
				return profileReply(200, `{"items":[`+strings.Join(rows, ",")+`],"next":"last"}`)
			}
			x.Equal("last", req.After)
			return profileReply(200, `{"items":[`+member+`]}`)
		case exposureRead:
			batches = append(batches, len(req.Filters))
			for _, f := range req.Filters {
				x.Contains(string(f), `"client":"Page"`)
			}
			if len(batches) < 3 {
				return profileReply(200, `{}`)
			}
			x.JSONEq(`{"ref":{"carried":{"group":{"id":"AQIDBAUGBwgJCgsMDQ4PEw=="},"client":"Page"}}}`, string(req.Filters[0]))
			return profileReply(200, `{"items":[`+shown+`]}`)
		case identityRead:
			x.JSONEq(`{"holder":{"id":"`+profileHolder+`"}}`, string(req.Filters[0]))
			if req.After == "" {
				return profileReply(200, `{"items":[{`+owner+`,"provider":"directory","subject":"other"}],"next":"again"}`)
			}
			x.Equal("again", req.After)
			linkedPage = true
			return profileReply(200, `{"items":[`+linked+`]}`)
		default:
			t.Fatalf("unexpected request to %s", r.URL.Path)
			return nil, nil
		}
	}, nil)
	gs, ids, err := c.AssertionClaims(t.Context(), kim, profileAt, "Page", []string{"github"})
	x.NoError(err)
	x.Equal([]int{32, 1, 1}, batches)
	x.True(linkedPage)
	x.Equal([]string{"staff"}, gs)
	x.Equal([]string{"github:org:123"}, ids)
}

func TestIncompleteClaimReadsReturnNeitherList(t *testing.T) {
	page := func(row string) string { return `{"items":[` + row + `]}` }
	for _, tc := range []struct{ name, path, body string }{
		{"door tenant", meRead, strings.Replace(doorGrants, profileTenant, profileHolder, 1)},
		{"incomplete grants", meRead, strings.Replace(doorGrants, "/roster.*/*", profileGet, 1)},
		{"different member", memberRead, page(strings.Replace(member, profileHolder, profileTenant, 1))},
		{"unread group", memberRead, `{"items":[{}]}`},
		{"different client", exposureRead, page(strings.Replace(shown, "Page", "page", 1))},
		{"different tenant", exposureRead, page(strings.Replace(shown, profileTenant, profileHolder, 1))},
		{"different group", exposureRead, page(strings.Replace(shown, "AQIDBAUGBwgJCgsMDQ4PEw==", profileHolder, 1))},
		{"missing alias", exposureRead, page(strings.Replace(shown, "staff", "", 1))},
		{"missing list", identityRead, "null"},
		{"dangling cursor", identityRead, `{"next":"more"}`},
		{"repeated cursor", identityRead, `{"items":[` + linked + `],"next":"more"}`},
		{"other holder", identityRead, page(strings.Replace(linked, profileHolder, profileTenant, 1))},
		{"other tenant", identityRead, page(strings.Replace(linked, profileTenant, profileHolder, 1))},
		{"too long", identityRead, page(strings.Replace(linked, "org:123", strings.Repeat("x", 250), 1))},
		{"invalid subject", identityRead, page(strings.Replace(linked, "org:123", "not printable", 1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			bodies := map[string]string{profileGet: account, meRead: doorGrants, memberRead: page(member), exposureRead: page(shown), identityRead: page(linked)}
			bodies[tc.path] = tc.body
			c := callers(t, func(r *http.Request) (*http.Response, error) { return profileReply(200, bodies[r.URL.Path]) }, nil)
			gs, ids, err := c.AssertionClaims(t.Context(), kim, profileAt, "Page", []string{"github"})
			x.ErrorIs(err, bearer.ErrUnreachable)
			x.Nil(gs)
			x.Nil(ids)
			x.NotContains(err.Error(), "org:123")
		})
	}
}

func TestAssertionReadsShareOneDeadlineAndRespectTheHolderWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := require.New(t)
		now := time.Now()
		end := now.Add(time.Second)
		timeout := false
		c := callers(t, func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case profileGet:
				time.Sleep(bearer.Wait / 2)
				return profileReply(200, fmt.Sprintf(`{"id":"%s","tenant":{"id":"%s"},"dateExpired":"%s"}`, profileHolder, profileTenant, end.Format(time.RFC3339Nano)))
			case meRead:
				return profileReply(200, doorGrants)
			case identityRead:
				if timeout {
					<-r.Context().Done()
					return nil, r.Context().Err()
				}
				now = end
				return profileReply(200, `{"items":[`+linked+`]}`)
			default:
				t.Fatal("unexpected call")
				return nil, nil
			}
		}, func() time.Time { return now })
		_, ids, err := c.AssertionClaims(t.Context(), kim, profileAt, "", []string{"github"})
		x.ErrorIs(err, bearer.ErrRefused)
		x.Nil(ids)
		now = end.Add(-time.Second)
		timeout = true
		start := time.Now()
		_, _, err = c.AssertionClaims(t.Context(), kim, profileAt, "", []string{"github"})
		x.ErrorIs(err, bearer.ErrUnreachable)
		x.Equal(bearer.Wait, time.Since(start))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, _, err = c.AssertionClaims(ctx, kim, profileAt, "", []string{"github"})
		x.ErrorIs(err, context.Canceled)
	})
}

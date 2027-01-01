package profilepull

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/rstr"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func answer(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
}

func TestSlackKeepsTheWorkspaceAndSubject(t *testing.T) {
	x := require.New(t)
	anchor := rstr.Email_builder{Address: "test@example.org", Id: []byte("anchor")}.Build()
	previous := rstr.ProfileSource_builder{Subject: "U1", Workspace: "T1"}.Build()
	const user = `{"ok":true,"user":{"id":"U1","team_id":"T1","tz":"Asia/Seoul","locale":"ko-KR","profile":{
		"email":"test@example.org","display_name":" Kim ","real_name":"Kim Lee","title":"Manager",
		"is_custom_image":true,"image_512":"https://avatars.slack-edge.com/portrait.png"}}}`
	var result string
	c := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		x.Equal("https://slack.com/api/users.info?include_locale=true&user=U1", req.URL.String())
		x.Equal("Bearer workspace-credential", req.Header.Get("Authorization"))
		return answer(200, result), nil
	})}
	read := func() (*observation, error) {
		return (&worker{client: c}).slack(t.Context(), "workspace-credential", anchor, previous)
	}
	result = user
	ob, err := read()
	x.NoError(err)
	x.Equal("Kim", ob.values.GetDisplayName())
	x.Equal("Asia/Seoul", ob.values.GetTimeZone())
	x.Equal("ko-KR", ob.values.GetLocale())
	x.Equal("Manager", ob.values.GetTitle())
	x.Equal("https://avatars.slack-edge.com/portrait.png", ob.values.GetPicture())
	result = strings.NewReplacer(" Kim ", "", "avatars.slack-edge.com", "localhost").Replace(user)
	ob, err = read()
	x.NoError(err)
	x.Equal("Kim Lee", ob.values.GetDisplayName())
	x.Equal("Manager", ob.values.GetTitle())
	x.Empty(ob.values.GetPicture())
	for _, body := range []string{
		strings.Replace(user, "U1", "U2", 1), strings.Replace(user, "T1", "T2", 1),
		strings.Replace(user, "test@example.org", "other@example.org", 1),
		`{"ok":true,"user":{"deleted":true}}`,
		`{"ok":true,"user":{"is_bot":true}}`,
		`{"ok":false,"error":"user_not_found"}`,
		`{"ok":false,"error":"token_revoked"}`,
	} {
		result = body
		ob, err = read()
		x.NoError(err)
		x.Nil(ob)
	}
	for _, body := range []string{
		`{"ok":false,"error":"missing_scope"}`, `{"ok":true,"user":{}}`, `{"unexpected":true}`, `broken`,
	} {
		result = body
		ob, err = read()
		x.ErrorIs(err, errProvider)
		x.Nil(ob)
	}
}

func TestGitHubReadsOnlyPublicValuesByNumericID(t *testing.T) {
	x := require.New(t)
	id := rstr.Identity_builder{Subject: "42", Id: []byte("anchor")}.Build()
	requests := 0
	code := 200
	body := `{"id":42,"type":"User","login":"alias","name":"Kim","avatar_url":"https://avatars.githubusercontent.com/u/42","email":"other@example.org","company":"ignored"}`
	c := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		requests++
		x.Equal("https://api.github.com/user/42", req.URL.String())
		x.Empty(req.Header.Get("Authorization"))
		return answer(code, body), nil
	})}
	read := func() (*observation, error) { return (&worker{client: c, now: time.Now}).github(t.Context(), id) }
	got, err := read()
	x.NoError(err)
	x.Equal("42", got.subject)
	x.Equal("github.com", got.workspace)
	x.Equal(id.GetId(), got.anchor)
	x.Equal("Kim", got.values.GetDisplayName())
	x.Equal("https://avatars.githubusercontent.com/u/42", got.values.GetPicture())
	x.Empty(got.values.GetDepartment())
	body = `{"id":42,"type":"User","name":null,"login":"not-a-name","avatar_url":"http://example.org/avatar"}`
	got, err = read()
	x.NoError(err)
	x.Empty(got.values.GetDisplayName())
	x.Empty(got.values.GetPicture())
	body = `{"id":43,"type":"User"}`
	_, err = read()
	x.ErrorIs(err, errProvider)
	body = `{"id":42,"type":"User","suspended_at":"2026-12-30"}`
	got, err = read()
	x.NoError(err)
	x.Nil(got)
	code = 404
	got, err = read()
	x.NoError(err)
	x.Nil(got)
	code = 429
	_, err = read()
	x.ErrorIs(err, errLimited)
	for _, value := range []string{"a/42", "42?other", "-1", "010", "0", "login"} {
		id.SetSubject(value)
		got, err = read()
		x.NoError(err)
		x.Nil(got)
	}
	x.Equal(6, requests)
}

func TestLookupFailuresAreRedacted(t *testing.T) {
	x := require.New(t)
	c := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		return nil, errors.New(req.Header.Get("Authorization") + " " + req.URL.String())
	})}
	_, err := (&worker{client: c}).slack(t.Context(), "private-credential", rstr.Email_builder{Address: "person@example.org"}.Build(), nil)
	x.ErrorIs(err, errProvider)
	x.NotContains(err.Error(), "private-credential")
	x.NotContains(err.Error(), "person")
}

func TestALimitWithAShortWaitOnItIsWaitedOutOnce(t *testing.T) {
	now := time.Unix(1777777777, 0)
	in := func(d time.Duration) string { return strconv.FormatInt(now.Add(d).Unix(), 10) }
	limit := func(code int, header ...string) *http.Response {
		res := answer(code, "")
		res.Header = http.Header{}
		for i := 0; i < len(header); i += 2 {
			res.Header.Set(header[i], header[i+1])
		}
		return res
	}
	const left, reset, after = "X-RateLimit-Remaining", "X-RateLimit-Reset", "Retry-After"
	for _, tc := range []struct {
		name   string
		first  *http.Response
		waited time.Duration // zero is no wait, and no second request
		second *http.Response
		want   error
	}{
		{"seconds", limit(429, after, "2"), 2 * time.Second, answer(200, `{}`), nil},
		{"a minute", limit(429, after, "60"), time.Minute, answer(200, `{}`), nil},
		{"less than a second", limit(429, after, "0"), time.Second, answer(200, `{}`), nil},
		{"limited twice", limit(429, after, "2"), 2 * time.Second, limit(429, after, "2"), errLimited},
		{"an outage after the wait", limit(429, after, "2"), 2 * time.Second, answer(500, ""), errProvider},
		{"longer than a minute", limit(429, after, "61"), 0, nil, errLimited},
		{"longer than a minute with a reset sooner", limit(429, after, "61", left, "0", reset, in(time.Second)), 0, nil, errLimited},
		{"no time", limit(429), 0, nil, errLimited},
		{"a date", limit(429, after, now.Add(2*time.Second).UTC().Format(http.TimeFormat)), 0, nil, errLimited},
		{"a reset soon", limit(403, left, "0", reset, in(30*time.Second)), 30 * time.Second, answer(200, `{}`), nil},
		{"a reset already past", limit(403, left, "0", reset, in(-time.Minute)), time.Second, answer(200, `{}`), nil},
		{"a reset an hour off", limit(403, left, "0", reset, in(time.Hour)), 0, nil, errLimited},
		{"a reset with requests left", limit(429, left, "5", reset, in(time.Second)), 0, nil, errLimited},
		{"a secondary limit", limit(403, after, "3"), 3 * time.Second, answer(200, `{}`), nil},
		{"a secondary limit for long", limit(403, after, "300"), 0, nil, errLimited},
		{"no limit", limit(403), 0, nil, errProvider},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			var waited time.Duration
			answers := []*http.Response{tc.first, tc.second}
			requests := 0
			w := worker{
				now:  func() time.Time { return now },
				wait: func(_ context.Context, d time.Duration) error { waited += d; return nil },
				client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
					x.Equal("https://api.github.com/user/42", r.URL.String())
					requests++
					return answers[requests-1], nil
				})},
			}
			found, err := w.remote(t.Context(), "https://api.github.com/user/42", "", &struct{}{})
			x.ErrorIs(err, tc.want)
			x.Equal(tc.want == nil, found)
			x.Equal(tc.waited, waited)
			if tc.waited == 0 {
				x.Equal(1, requests)
			} else {
				x.Equal(2, requests)
			}
		})
	}
}

func TestACancelledPassDoesNotWaitOutALimit(t *testing.T) {
	x := require.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	requests := 0
	w := (&Job{}).worker(nil)
	w.client.Transport = transport(func(*http.Request) (*http.Response, error) {
		requests++
		time.AfterFunc(time.Millisecond, cancel)
		res := answer(429, "")
		res.Header = http.Header{"Retry-After": {"60"}}
		return res, nil
	})
	begun := time.Now()
	_, err := w.remote(ctx, "https://api.github.com/user/42", "", nil)
	x.ErrorIs(err, errProvider)
	x.Less(time.Since(begun), 30*time.Second)
	x.Equal(1, requests)
}

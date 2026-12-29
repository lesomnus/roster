package profilepull

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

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
	read := func(personal bool) (*observation, error) {
		return slack(t.Context(), c, "workspace-credential", anchor, previous, personal)
	}
	result = user
	ob, err := read(true)
	x.NoError(err)
	x.Equal("Kim", ob.values.GetDisplayName())
	x.Equal("Asia/Seoul", ob.values.GetTimeZone())
	x.Equal("ko-KR", ob.values.GetLocale())
	x.Empty(ob.values.GetTitle())
	x.Equal("https://avatars.slack-edge.com/portrait.png", ob.values.GetPicture())
	result = strings.NewReplacer(" Kim ", "", "avatars.slack-edge.com", "localhost").Replace(user)
	ob, err = read(false)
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
		ob, err = read(false)
		x.NoError(err)
		x.Nil(ob)
	}
	for _, body := range []string{
		`{"ok":false,"error":"missing_scope"}`, `{"ok":true,"user":{}}`, `{"unexpected":true}`, `broken`,
	} {
		result = body
		ob, err = read(false)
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
	read := func() (*observation, error) { return github(t.Context(), c, id) }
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
	_, err := slack(t.Context(), c, "private-credential", rstr.Email_builder{Address: "person@example.org"}.Build(), nil, false)
	x.ErrorIs(err, errProvider)
	x.NotContains(err.Error(), "private-credential")
	x.NotContains(err.Error(), "person")
}

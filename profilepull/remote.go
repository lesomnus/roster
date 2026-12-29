// Package profilepull refreshes display-only sources for an operator on the
// box. The remote service, account and credentials are never user input.
package profilepull

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/roster/rstr"
)

// A missing observation means the directory confirmed absence. An error
// means keep the last successful observation. Neither changes the holder.
type observation struct {
	workspace, subject string
	anchor             []byte
	values             *rstr.ProfileValues
}

var (
	errProvider = errors.New("profile sync: provider unavailable")
	errLimited  = errors.New("profile sync: provider rate limit")
)

// Never report request URLs, transport errors, directory replies or tokens.
// In particular a Slack lookup URL contains a person's address.
func remote(ctx context.Context, c *http.Client, endpoint, token string, out any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false, errProvider
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "roster-profile-sync")
	res, err := c.Do(req)
	if err != nil {
		return false, errProvider
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound && req.URL.Host == "api.github.com":
		return false, nil
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusForbidden && res.Header.Get("X-RateLimit-Remaining") == "0":
		return false, errLimited
	case res.StatusCode != http.StatusOK:
		return false, errProvider
	}
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit || json.Unmarshal(body, out) != nil {
		return false, errProvider
	}
	return true, nil
}

// Keep a public image reference only. No authenticated image fetch, storage
// of private blobs, or request to an address taken from a remote profile.
func picture(raw string, hosts ...string) string {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Scheme != "https" || u.User != nil || u.Fragment != "" {
		return ""
	}
	for _, host := range hosts {
		if strings.EqualFold(u.Host, host) {
			return raw
		}
	}
	return ""
}

type slackReply struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	User  struct {
		ID      string `json:"id"`
		Team    string `json:"team_id"`
		Deleted bool   `json:"deleted"`
		Bot     bool   `json:"is_bot"`
		App     bool   `json:"is_app_user"`
		Zone    string `json:"tz"`
		Locale  string `json:"locale"`
		Profile struct {
			Email   string `json:"email"`
			Display string `json:"display_name"`
			Name    string `json:"real_name"`
			Title   string `json:"title"`
			Custom  bool   `json:"is_custom_image"`
			Image   string `json:"image_512"`
		} `json:"profile"`
	} `json:"user"`
}

func slack(ctx context.Context, c *http.Client, token string, email *rstr.Email, prev *rstr.ProfileSource, personal bool) (*observation, error) {
	if token == "" {
		return nil, errProvider
	}
	const api = "https://slack.com/api/"
	endpoint := api + "users.lookupByEmail?email=" + url.QueryEscape(email.GetAddress())
	if prev != nil {
		endpoint = api + "users.info?include_locale=true&user=" + url.QueryEscape(prev.GetSubject())
	}
	var reply slackReply
	if _, err := remote(ctx, c, endpoint, token, &reply); err != nil {
		return nil, err
	}
	u := reply.User
	switch {
	case !reply.OK:
		switch reply.Error {
		case "users_not_found", "user_not_found", "token_revoked", "account_inactive":
			return nil, nil
		case "ratelimited":
			return nil, errLimited
		}
		return nil, errProvider
	case u.Deleted || u.Bot || u.App:
		return nil, nil
	case u.ID == "" || u.Team == "" || u.Profile.Email == "":
		return nil, errProvider
	case !strings.EqualFold(u.Profile.Email, email.GetAddress()):
		return nil, nil
	case prev != nil && (prev.GetSubject() != u.ID || prev.GetWorkspace() != u.Team):
		return nil, nil
	}
	values := rstr.ProfileValues_builder{DisplayName: strings.TrimSpace(u.Profile.Display), Locale: strings.TrimSpace(u.Locale)}
	if values.DisplayName == "" {
		values.DisplayName = strings.TrimSpace(u.Profile.Name)
	}
	if !personal {
		values.Title = strings.TrimSpace(u.Profile.Title)
	}
	if u.Profile.Custom {
		values.Picture = picture(u.Profile.Image, "avatars.slack-edge.com", "ca.slack-edge.com")
	}
	if u.Zone != "" && u.Zone != "Local" {
		if _, err := time.LoadLocation(u.Zone); err == nil {
			values.TimeZone = u.Zone
		}
	}
	return &observation{workspace: u.Team, subject: u.ID, anchor: email.GetId(), values: values.Build()}, nil
}

// Account names can change. The only GitHub selector is the immutable ID
// already linked to this holder by a github.com connection.
func github(ctx context.Context, c *http.Client, id *rstr.Identity) (*observation, error) {
	n, err := strconv.ParseInt(id.GetSubject(), 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != id.GetSubject() {
		return nil, nil
	}
	var u struct {
		ID        int64  `json:"id"`
		Name      string `json:"name"`
		Type      string `json:"type"`
		Picture   string `json:"avatar_url"`
		Suspended string `json:"suspended_at"`
	}
	found, err := remote(ctx, c, "https://api.github.com/user/"+id.GetSubject(), "", &u)
	switch {
	case err != nil || !found:
		return nil, err
	case u.ID != n || u.Type == "":
		return nil, errProvider
	case u.Suspended != "" || u.Type != "User":
		return nil, nil
	}
	return &observation{
		workspace: "github.com", subject: id.GetSubject(), anchor: id.GetId(),
		values: rstr.ProfileValues_builder{DisplayName: strings.TrimSpace(u.Name), Picture: picture(u.Picture, "avatars.githubusercontent.com")}.Build(),
	}, nil
}

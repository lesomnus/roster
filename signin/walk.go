package signin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/roster/terminal"
)

const (
	// timeout is how long one request waits where [Config.Http] says nothing.
	timeout = 30 * time.Second

	// maxBody is the most of an answer that is read.
	maxBody = 1 << 20

	// hops is the most redirects one step follows.
	hops = 10
)

// walk is the browser a sign-in here is: a cookie jar, no redirect followed
// unsaid, and the two forms every front door of roster's answers
// (`frontdoor.Door`).
//
// It says neither `Origin` nor `Sec-Fetch-Site`, as a browser would, and so is
// let through as what it is, a caller that is no browser (`frontdoor.Guard`).
type walk struct {
	http *http.Client

	// base is where the forms are, `session` being relative to it, and query
	// is the flow they are posted in: Hydra's login challenge at the Login App,
	// and none at the account app.
	base  *url.URL
	query url.Values

	// consent is the consent that waits for the person's word.
	consent *url.URL
}

// client is [Config.Http] with a time limit, for what is asked with no cookie.
func (c *Client) client() *http.Client {
	v := http.Client{}
	if c.c.Http != nil {
		v = *c.c.Http
	}
	v.Jar = nil
	if v.Timeout == 0 {
		v.Timeout = timeout
	}
	v.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	return &v
}

func (c *Client) walk() (*walk, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	v := c.client()
	v.Jar = jar

	return &walk{http: v, query: url.Values{}}, nil
}

// at is a route of the front door the forms are at.
func (w *walk) at(path string) *url.URL {
	u := w.base.ResolveReference(&url.URL{Path: path})
	u.RawQuery = w.query.Encode()

	return u
}

// answer is a response, read.
type answer struct {
	status int
	header http.Header
	body   []byte
}

func (a answer) json(v any) error {
	if err := json.Unmarshal(a.body, v); err != nil {
		// Not the error's text: it may quote what it could not read.
		return errors.New("an answer of the sign-in does not read")
	}

	return nil
}

// refused is an answer that is no, in its own words where it has any.
func (a answer) refused() error {
	if a.status == http.StatusTooManyRequests {
		after := 0
		if n, err := strconv.Atoi(a.header.Get("Retry-After")); err == nil {
			after = max(n, 0)
		}

		return &TooMany{After: time.Duration(after) * time.Second}
	}
	words := strings.TrimSpace(string(a.body))
	// A page, or the bare word every front door says where it will not say
	// why, is no sentence for a person.
	if words == "" || words == "no" || len(words) > 512 || strings.HasPrefix(words, "<") || strings.HasPrefix(words, "{") {
		words = fmt.Sprintf("the sign-in was answered %d %s", a.status, http.StatusText(a.status))
	}

	return &Refused{Status: a.status, Words: words}
}

// do sends one request. Every address is held to be one nobody reads on the
// way, whoever named it: what goes there is a password, or a cookie worth one.
func (w *walk) do(ctx context.Context, method string, u *url.URL, contentType string, body []byte) (answer, error) {
	if !terminal.Private(u) {
		return answer{}, fmt.Errorf("the sign-in leads to %s://%s, which is not https", u.Scheme, u.Host)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return answer{}, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := w.http.Do(req)
	if err != nil {
		// Without the address, whose query is the flow.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}

		return answer{}, fmt.Errorf("%s could not be asked: %w", u.Host, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return answer{}, fmt.Errorf("%s: %w", u.Host, err)
	}

	return answer{status: res.StatusCode, header: res.Header, body: b}, nil
}

func (w *walk) get(ctx context.Context, u *url.URL) (answer, error) {
	return w.do(ctx, http.MethodGet, u, "", nil)
}

func (w *walk) post(ctx context.Context, u *url.URL, v any) (answer, error) {
	if v == nil {
		return w.do(ctx, http.MethodPost, u, "", nil)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return answer{}, err
	}

	return w.do(ctx, http.MethodPost, u, "application/json", b)
}

func (w *walk) form(ctx context.Context, u *url.URL, v url.Values) (answer, error) {
	return w.do(ctx, http.MethodPost, u, "application/x-www-form-urlencoded", []byte(v.Encode()))
}

// follow goes from an address where the redirects lead, until one carries
// param, which is answered and not fetched. An empty param follows to the first
// answer that is no redirect, and answers nil.
//
// An address that names no host is read beside where the forms are, as a page
// there would read it.
func (w *walk) follow(ctx context.Context, from, param string) (*url.URL, error) {
	base := w.base
	if base == nil {
		base = &url.URL{}
	}
	u, err := base.Parse(from)
	if err != nil {
		return nil, errors.New("the sign-in leads to what is no address")
	}
	for range hops {
		q := u.Query()
		if param != "" && q.Get(param) != "" {
			return u, nil
		}
		if e := q.Get("error"); e != "" {
			words := q.Get("error_description")
			if words == "" {
				words = e
			}

			return nil, &Refused{Status: http.StatusForbidden, Words: words}
		}
		a, err := w.get(ctx, u)
		if err != nil {
			return nil, err
		}
		to := a.header.Get("Location")
		if a.status < 300 || a.status > 399 || to == "" {
			if param == "" && a.status < 300 {
				return nil, nil
			}

			return nil, fmt.Errorf("the sign-in stopped at %s: %w", u.Host, a.refused())
		}
		if u, err = u.Parse(to); err != nil {
			return nil, errors.New("the sign-in leads to what is no address")
		}
	}

	return nil, errors.New("the sign-in goes round and round")
}

// first is the first form.
func (s *SignIn) first(ctx context.Context, who, password string) (Step, error) {
	body := map[string]string{"password": password}
	if who = strings.TrimSpace(who); strings.Contains(who, "@") {
		body["address"] = who
	} else {
		body["alias"] = who
	}
	a, err := s.w.post(ctx, s.w.at("session"), body)
	if err != nil {
		return Step{}, err
	}
	switch a.status {
	case http.StatusUnauthorized:
		return Step{}, ErrPassword
	case http.StatusForbidden:
		var v struct {
			Connection string `json:"connection"`
			Said       string `json:"said"`
		}
		if a.json(&v) == nil && v.Said != "" {
			return Step{}, &Routed{Connection: v.Connection, Said: v.Said}
		}
	}

	return s.proved(ctx, a)
}

// second is the second form.
func (s *SignIn) second(ctx context.Context, kind, name, secret string) (Step, error) {
	secret = strings.TrimSpace(secret)
	if kind == Totp {
		// An app shows its six digits in two halves.
		secret = strings.ReplaceAll(secret, " ", "")
	}
	body := map[string]string{"kind": kind, "secret": secret}
	if name != "" {
		body["name"] = name
	}
	a, err := s.w.post(ctx, s.w.at("session/continue"), body)
	if err != nil {
		return Step{}, err
	}
	if a.status == http.StatusUnauthorized {
		return Step{}, ErrCode
	}
	step, err := s.proved(ctx, a)
	if err != nil && (a.status == http.StatusNoContent || a.status == http.StatusOK) {
		// The code was taken: an app it was the first code of is confirmed,
		// and its recovery codes are good, whatever comes of what follows.
		return Step{}, &Proved{Err: err}
	}

	return step, err
}

type factorAnswer struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func factorsOf(vs []factorAnswer) []Factor {
	out := make([]Factor, 0, len(vs))
	for _, v := range vs {
		out = append(out, Factor{Kind: v.Kind, Name: v.Name, Here: v.Kind == Totp || v.Kind == Recovery})
	}

	return out
}

// proved is what follows either form: signed in, or one more to prove, or one to
// set up.
func (s *SignIn) proved(ctx context.Context, a answer) (Step, error) {
	switch a.status {
	case http.StatusNoContent:
		if s.Road == Issuer {
			return s.issuerAccept(ctx)
		}

		return s.accountApprove(ctx)
	case http.StatusOK:
	default:
		return Step{}, a.refused()
	}

	var half struct {
		Factors []factorAnswer `json:"factors"`
		Enrol   []string       `json:"enrol"`
	}
	if err := a.json(&half); err != nil {
		return Step{}, err
	}
	if len(half.Factors) > 0 {
		return Step{Next: Prove, Factors: factorsOf(half.Factors)}, nil
	}
	if !slices.Contains(half.Enrol, Totp) {
		return Step{}, ErrSetUp
	}

	a, err := s.w.post(ctx, s.w.at("session/enrol"), map[string]string{"kind": Totp})
	if err != nil {
		return Step{}, err
	}
	switch a.status {
	case http.StatusOK:
	case http.StatusForbidden:
		return Step{}, ErrSetUp
	case http.StatusUnauthorized:
		return Step{}, ErrCode
	default:
		return Step{}, a.refused()
	}
	var made struct {
		Seed    string         `json:"seed"`
		Uri     string         `json:"uri"`
		Factors []factorAnswer `json:"factors"`
		Codes   []string       `json:"codes"`
	}
	if err := a.json(&made); err != nil {
		return Step{}, err
	}

	return Step{
		Next:    SetUp,
		Factors: factorsOf(made.Factors),
		SetUp:   &NewFactor{Secret: made.Seed, Uri: made.Uri, Codes: made.Codes},
	}, nil
}

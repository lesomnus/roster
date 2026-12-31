// Package terminal is a client of the account app's terminal sign-in: the
// `POST /device/begin` and `POST /device/poll` of `account/device.go`, RFC
// 8628's device grant with the request in the account app's own shape.
//
// # Why it is a package
//
// `standing`'s reason, D22's: the half that is the same in every app, written
// once and shipped as something apps import. roster's own client of it was in
// `cli/signin.go`, beside the command, and `cli` as a package links everything
// roster is -- so an app that wanted one wrote its own. Two did, and one of
// them shipped polling in a way the account app refuses, since nothing held
// its copy to the wire. This is the client `roster sign-in` uses, and the
// account app's own tests drive it against the real app (`account/`), so a
// change to either end is found at the other.
//
// It imports the standard library and nothing else, of roster's or of
// payday's: an app's command line or its server takes it without taking
// roster. A test holds it to that.
//
// # What it is
//
//   - [Account.Begin] asks for a key, or a delegation, with every field the
//     beginning takes ([Asking]), and answers the codes ([Begun]).
//   - [Account.Poll] asks once whether anybody has answered, and reads the
//     answer by its status as well as its body.
//   - [Account.Wait] polls until it is over, at the interval it was told and
//     slower when it is told to be.
//   - [Account.End] ends the key, by presenting it.
//
// And where a terminal signs in at all, as an app's server answers it: [Way],
// its handler, and [AskWay], which reads one. The client that walks a whole
// sign-in from there -- a password, a second proof, a browser -- is `signin`,
// which is built on this and on payday.
//
// Begin and Wait are apart, so that an app's server can begin one, hand the
// code to the page in front of the person, and wait for the approval in a
// request of its own. A page does not begin one itself: a browser's request
// from another origin is refused by the account app's guard
// (`frontdoor.Guard`), and what the poll hands over is a credential the
// server keeps, not the page.
//
// # Whose the address is
//
// A begin carries what a key will be made from, and a poll carries the key
// away; so [Account.At] is an address the caller trusts. Nothing here asks
// that it be `https`: where an address came from, and what to take of it, is
// the caller's -- `roster sign-in` takes `https`, or this machine, of what
// somebody typed.
package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Account is the account app a terminal signs in at.
type Account struct {
	At   string       // its own address, as a person's browser reaches it
	Http *http.Client // nil is http.DefaultClient
}

// Asking is what a terminal asks for: every field of a begin.
//
// A zero field is left out of the body: the account app refuses a field it
// does not know, and reads one that is absent as unset, so what is sent is
// exactly what is said here.
//
// Allow left out is a key that names nothing, which is asked for with App
// alone: it says who its person is at the app, and Scope. Without SignIn an app
// that holds a key to its methods refuses it every call. For no app, and with
// Delegate, the account app refuses it.
//
// SignIn is that a person is signing in at whatever asks, and the key is their
// being signed in there (`ApiKey.sign_in`): it ends when they sign out
// everywhere, and an app may take one with no Allow as them. A key made for
// anything that is to go on after that, a script's, leaves it unset. The person
// approving is told which it is, and with Delegate the account app refuses it.
type Asking struct {
	Name        string
	App         string
	Allow       []string
	Scope       string
	DateExpired time.Time // zero is none
	Delegate    bool
	SignIn      bool
}

// Begun is what the account app answered a begin with.
type Begun struct {
	DeviceCode              string
	UserCode                string
	VerificationUri         string
	VerificationUriComplete string
	Expires                 time.Time // now + expires_in, by this process's clock
	Interval                time.Duration
}

// The answers of a poll that are not a key, by RFC 8628 §3.5's words. Each is
// matched with [errors.Is].
var (
	// ErrPending is `authorization_pending`: nobody has answered yet.
	ErrPending = errors.New("nobody has answered yet")

	// ErrSlowDown is `slow_down`: asked again sooner than the interval.
	ErrSlowDown = errors.New("asked again sooner than the interval")

	// ErrDenied is `access_denied`: the person said no.
	ErrDenied = errors.New("somebody said no")

	// ErrExpired is `expired_token`: the code ran out, was never one, or was
	// answered and told already. [Account.Wait] answers it at [Begun.Expires]
	// too.
	ErrExpired = errors.New("the code ran out before anybody approved it")
)

// SlowDown is what [Account.Wait] adds to the interval, for good, each time it
// is told `slow_down` (RFC 8628 §3.5). A client that does not is one the
// account app stops answering.
const SlowDown = 5 * time.Second

// Refused is the account app's no in its own words: what a begin refuses, and
// a poll's answer where it is not the JSON the contract says, or is the
// `refused` it says -- somebody said yes and roster would not make it -- with
// roster's sentence in [Refused.Words] and [Refused.Status] 400.
type Refused struct {
	Status int    // the status it was answered with
	Words  string // the body, trimmed; for `refused`, its `error_description`

	// RetryAfter is what `Retry-After` said, zero where it said nothing: a
	// front door holding as many terminals as it holds (503), or an address
	// past its allowance (429).
	RetryAfter time.Duration
}

func (r *Refused) Error() string {
	if r.Words == "" {
		return fmt.Sprintf("%d %s", r.Status, http.StatusText(r.Status))
	}

	return r.Words
}

// The two things [Account.Wait] asks of a clock, so that its own test can turn
// one rather than wait for it.
var (
	now   = time.Now
	sleep = func(ctx context.Context, d time.Duration) error {
		t := time.NewTimer(d)
		defer t.Stop()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	}
)

// Begin asks the account app to sign a terminal in, with what `v` says and
// nothing else, and answers the codes it was given.
//
// What the account app refuses is a [*Refused], in its words; one that could
// not be reached is the transport's error, wrapped.
func (a Account) Begin(ctx context.Context, v Asking) (Begun, error) {
	body := map[string]any{}
	if v.Name != "" {
		body["name"] = v.Name
	}
	if v.App != "" {
		body["app"] = v.App
	}
	if len(v.Allow) > 0 {
		body["allow"] = v.Allow
	}
	if v.Scope != "" {
		body["scope"] = v.Scope
	}
	if !v.DateExpired.IsZero() {
		body["date_expired"] = v.DateExpired.UTC().Format(time.RFC3339Nano)
	}
	if v.Delegate {
		body["delegate"] = true
	}
	if v.SignIn {
		body["sign_in"] = true
	}

	res, err := a.post(ctx, "/device/begin", body)
	if err != nil {
		return Begun{}, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return Begun{}, refused(res)
	}

	// RFC 8628 §3.2.
	var out struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationUri         string `json:"verification_uri"`
		VerificationUriComplete string `json:"verification_uri_complete"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return Begun{}, fmt.Errorf("%s: %w", a.at(), err)
	}

	return Begun{
		DeviceCode:              out.DeviceCode,
		UserCode:                out.UserCode,
		VerificationUri:         out.VerificationUri,
		VerificationUriComplete: out.VerificationUriComplete,
		Expires:                 now().Add(time.Duration(out.ExpiresIn) * time.Second),
		// A second at least, as `roster sign-in` always waited: an interval of
		// none is a poll as fast as the loop turns.
		Interval: time.Duration(max(out.Interval, 1)) * time.Second,
	}, nil
}

// Poll asks once whether anybody has answered the code `deviceCode` names,
// and answers the token, once.
//
// Or one of [ErrPending], [ErrSlowDown], [ErrDenied], [ErrExpired]; a
// [*Refused] with roster's sentence where somebody said yes and roster would
// not make it (`refused`, status 400), and a [*Refused] for an answer that is
// not the JSON the contract says, by its status and its body -- a method the
// account app does not take (405), terminals not signed in there (501), a
// request it could not read (400, in plain text). One that could not be
// reached is the transport's error, wrapped.
//
// Posted, with the code in the body: it is the whole of what a poll is held
// to, and an address is what every log between here and there keeps
// (`account/device.go`, `devicePoll`).
func (a Account) Poll(ctx context.Context, deviceCode string) (string, error) {
	res, err := a.post(ctx, "/device/poll", map[string]string{"device_code": deviceCode})
	if err != nil {
		return "", err
	}
	defer res.Body.Close()

	// What the contract says is JSON at 200 and at 400, and anything else is
	// the account app saying no in its own words.
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusBadRequest {
		return "", refused(res)
	}
	if t, _, _ := mime.ParseMediaType(res.Header.Get("content-type")); t != "application/json" {
		return "", refused(res)
	}

	raw, _ := io.ReadAll(io.LimitReader(res.Body, maxBody))
	var out struct {
		Token       string `json:"token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", &Refused{Status: res.StatusCode, Words: strings.TrimSpace(string(raw))}
	}

	if res.StatusCode == http.StatusOK {
		if out.Token == "" {
			return "", &Refused{Status: res.StatusCode, Words: strings.TrimSpace(string(raw))}
		}

		return out.Token, nil
	}

	switch out.Error {
	case "authorization_pending":
		return "", ErrPending
	case "slow_down":
		return "", ErrSlowDown
	case "access_denied":
		return "", ErrDenied
	case "expired_token":
		return "", ErrExpired
	case "refused":
		return "", &Refused{Status: res.StatusCode, Words: out.Description}
	}

	// A word the contract does not say.
	return "", &Refused{Status: res.StatusCode, Words: strings.TrimSpace(string(raw))}
}

// Wait polls for the code `b` is until it is over, and answers the token.
//
// At [Begun.Interval], and [SlowDown] more for good after each [ErrSlowDown]
// (RFC 8628 §3.5). It goes on at [ErrPending], and at an account app it could
// not reach: the code is good until it expires, and a moment's outage is not
// the end of the flow. It ends at a token; at [ErrDenied], [ErrExpired] or a
// [*Refused]; at [Begun.Expires], with [ErrExpired]; and when `ctx` ends, with
// `ctx.Err()`, which cuts the wait between two polls as well as a poll.
func (a Account) Wait(ctx context.Context, b Begun) (string, error) {
	every := b.Interval
	for {
		left := b.Expires.Sub(now())
		if left <= 0 {
			return "", ErrExpired
		}
		if err := sleep(ctx, min(every, left)); err != nil {
			return "", err
		}
		if !now().Before(b.Expires) {
			return "", ErrExpired
		}

		token, err := a.Poll(ctx, b.DeviceCode)
		if err == nil {
			return token, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}

		var no *Refused
		switch {
		case errors.Is(err, ErrPending):
		case errors.Is(err, ErrSlowDown):
			every += SlowDown
		case errors.Is(err, ErrDenied), errors.Is(err, ErrExpired), errors.As(err, &no):
			return "", err
		default:
			// Not reached, which is a reason to wait rather than to stop.
		}
	}
}

// maxBody is the most of an answer that is read: the account app's are a few
// hundred bytes, and one that is not the account app is not read to its end.
const maxBody = 64 << 10

func (a Account) at() string { return strings.TrimSuffix(a.At, "/") }

func (a Account) client() *http.Client {
	if a.Http == nil {
		return http.DefaultClient
	}

	return a.Http
}

func (a Account) post(ctx context.Context, path string, body any) (*http.Response, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.at()+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")

	res, err := a.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", a.at(), err)
	}

	return res, nil
}

// refused is an answer that is no, in the account app's words.
func refused(res *http.Response) *Refused {
	raw, _ := io.ReadAll(io.LimitReader(res.Body, maxBody))

	return &Refused{
		Status:     res.StatusCode,
		Words:      strings.TrimSpace(string(raw)),
		RetryAfter: retryAfter(res.Header.Get("retry-after")),
	}
}

// retryAfter is what a `Retry-After` says, in seconds or as a date, and zero
// for nothing.
func retryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(max(n, 0)) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now()), 0)
	}

	return 0
}

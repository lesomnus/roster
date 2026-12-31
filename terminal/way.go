package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Way is where a person signs in to an app from a terminal, as the app's own
// server answers it ([WayPath]).
//
// With it a command line is configured with the address of its server and
// nothing else, and which address the terminal then talks to is nothing the
// app writes: it hands its server's address to `signin`, which asks this.
//
// Two roads, and a deployment may have either or both:
//
//   - Issuer, ClientId, Audience and Scopes are the issuer's, where the
//     deployment has one: a sign-in ends with the issuer's tokens.
//   - Account and App are the account app's: a sign-in ends with a key of
//     roster's for the app. It is the road where there is no issuer, and, where
//     there is one, the road for a sign-in narrowed to some methods, which an
//     issuer's token is not.
//
// Nothing in it is a secret: the client is a public one, and the rest is what
// any sign-in shows in an address bar. So it is answered to anybody.
//
// # Why it is not payday's document
//
// payday has one, `authoidc.TerminalWay` at `/.well-known/payday-terminal`,
// and the first four fields are its, by its names. It is an issuer's alone: a
// server with none answers 404, and `authoidc.AskTerminalWay` refuses a
// document that names none. A deployment with no issuer is the one the other
// two fields are for, so written there they would be an answer payday's reader
// calls broken, where it now calls it what it is. So this is a document of
// roster's own at an address of its own, and a server may answer both.
type Way struct {
	Issuer   string   `json:"issuer,omitempty"`
	ClientId string   `json:"client_id,omitempty"`
	Audience string   `json:"audience,omitempty"`
	Scopes   []string `json:"scopes,omitempty"`

	// Account is the address of the tenant's account app, as a person's
	// browser reaches it, and App is the app's alias in that tenant: whom the
	// key is for.
	Account string `json:"account,omitempty"`
	App     string `json:"app,omitempty"`
}

// Check validates a server's sign-in settings before it starts. An empty Way
// disables terminal sign-in. The issuer and the account app can each stand
// alone, or be offered together.
//
// Supply the deployment's other OAuth client IDs, such as its browser and
// server clients. Each must be distinct from the terminal client and the
// API audience. These IDs are only checked for collisions. This neither
// publishes them nor gives those clients access to the API.
func (w Way) Check(otherClientIDs ...string) error {
	if w.Issuer != "" || w.ClientId != "" || w.Audience != "" || len(w.Scopes) != 0 {
		if w.Issuer == "" || w.ClientId == "" || w.Audience == "" {
			return errors.New("terminal: specify issuer, client_id and audience together, including when requesting scopes")
		}
		if !wayAddress(w.Issuer) {
			return errors.New("terminal: issuer must be an HTTPS address without credentials, query or fragment (HTTP allowed on loopback)")
		}
		if !identifier(w.ClientId) || !identifier(w.Audience) || w.ClientId == w.Audience {
			return errors.New("terminal: client_id and audience must be distinct identifiers without whitespace")
		}
		for _, id := range otherClientIDs {
			if !identifier(id) || id == w.ClientId || id == w.Audience {
				return errors.New("terminal: other OAuth client IDs must be individual identifiers distinct from client_id and audience")
			}
		}
		for _, scope := range w.Scopes {
			// RFC 6749 section 3.3, one scope-token per entry.
			if scope == "" || strings.IndexFunc(scope, func(r rune) bool {
				return r < '!' || r > '~' || r == '"' || r == '\\'
			}) >= 0 {
				return errors.New("terminal: each entry in scopes must be a single OAuth scope")
			}
		}
	}
	if w.Account != "" || w.App != "" {
		if w.Account == "" || !identifier(w.App) {
			return errors.New("terminal: specify account and the app alias together")
		}
		if !wayAddress(w.Account) {
			return errors.New("terminal: account must be an HTTPS address without credentials, query or fragment (HTTP allowed on loopback)")
		}
	}
	return nil
}

func identifier(s string) bool {
	return s != "" && s != "*" && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

func wayAddress(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || !Private(u) || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(raw, "?#") || strings.ContainsFunc(raw, unicode.IsSpace) || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		v, err := strconv.ParseUint(port, 10, 16)
		return err == nil && v != 0
	}
	return true
}

// WayPath is where an app's server answers its [Way].
const WayPath = "/.well-known/roster-terminal"

// ErrNoWay is a server that says nowhere for a terminal to sign in, or that is
// not one that says.
var ErrNoWay = errors.New("the server names nowhere to sign in to it from a terminal")

// Handler answers the way to GET and HEAD, and 404 where it names neither an
// issuer nor an account app. Call [Way.Check] at startup so a configuration
// error is reported before the first request.
//
//	mux.Handle(terminal.WayPath, way.Handler())
func (w Way) Handler() http.Handler {
	return WayOf(func(*http.Request) (Way, error) { return w, nil })
}

// WayOf is [Way.Handler] for a server whose answer is the request's: one
// instance serving several tenants, each at a name of its own, whose account
// apps are at names of their own too. It checks each answer before sending it.
// A tenant with additional clients calls [Way.Check] with their IDs when
// constructing the answer. An error is logged and answered with 500.
func WayOf(of func(*http.Request) (Way, error)) http.Handler {
	return http.HandlerFunc(func(res http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			res.Header().Set("Allow", "GET, HEAD")
			http.Error(res, "GET or HEAD", http.StatusMethodNotAllowed)
			return
		}
		w, err := of(r)
		if err == nil {
			err = w.Check()
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "terminal: where a terminal signs in", "err", err)
			http.Error(res, "where a terminal signs in could not be read", http.StatusInternalServerError)
			return
		}
		if w.Issuer == "" && w.Account == "" {
			http.Error(res, "nobody signs in from a terminal here", http.StatusNotFound)
			return
		}
		res.Header().Set("Content-Type", "application/json")
		res.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(res).Encode(w)
	})
}

// wayTimeout is how long [AskWay] waits where the client has no limit of its
// own.
const wayTimeout = 10 * time.Second

// AskWay asks the app's server at `base`, `https://widget.example.com`, for its
// [Way]; [ErrNoWay] where it answers 404.
//
// What it answers is where a person's password goes, so it is held to more than
// the rest of this package: `base` and each address answered are `https`, or
// `http` to this machine; no redirect is followed; and an answer nobody could
// sign in with -- an issuer with no client, an account app with no app -- is
// refused here, where the server is the one to blame.
func AskWay(ctx context.Context, client *http.Client, base string) (Way, error) {
	u, err := url.Parse(base)
	if err != nil || !Private(u) {
		return Way{}, fmt.Errorf("%q: the address of the app's server is https; http is taken for this machine alone", base)
	}
	u.RawQuery, u.Fragment = "", ""

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.JoinPath(WayPath).String(), nil)
	if err != nil {
		return Way{}, err
	}
	req.Header.Set("Accept", "application/json")

	cl := http.Client{}
	if client != nil {
		cl = *client
	}
	if cl.Timeout == 0 {
		cl.Timeout = wayTimeout
	}
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := cl.Do(req)
	if err != nil {
		return Way{}, fmt.Errorf("where to sign in could not be asked: %w", err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return Way{}, ErrNoWay
	default:
		return Way{}, fmt.Errorf("%s answered %d when asked where to sign in", u.Host, res.StatusCode)
	}

	var w Way
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, maxBody)).Decode(&w); err != nil {
		return Way{}, fmt.Errorf("what %s says of where to sign in does not read: %w", u.Host, err)
	}
	if err := w.Check(); err != nil {
		return Way{}, fmt.Errorf("where %s says to sign in: %w", u.Host, err)
	}
	if w.Issuer == "" && w.Account == "" {
		return Way{}, ErrNoWay
	}

	return w, nil
}

// Private is whether what is sent to an address is read by nobody on the way:
// `https`, or `http` to this machine.
func Private(u *url.URL) bool {
	if u.Host == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		if u.Hostname() == "localhost" {
			return true
		}
		ip := net.ParseIP(u.Hostname())

		return ip != nil && ip.IsLoopback()
	}

	return false
}

// ErrNotAKey is what [Account.End] answers for a string that is no key of a
// tenant's to begin with.
var ErrNotAKey = errors.New("that is not a key of the account app's to end")

// End ends the key a terminal was handed, by presenting it: `POST /device/end`.
// Nil where it is no key now: ended by this, or ended already, or never one,
// which roster does not tell apart. Whoever held it may forget it.
//
// Anything else is a key that may be alive. A [*Refused] with 503 is an account
// app that could not ask roster, one with 404 an account app without the route;
// one that could not be reached is the transport's error, wrapped.
func (a Account) End(ctx context.Context, key string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.at()+"/device/end", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := a.client().Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", a.at(), err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusUnauthorized:
		return ErrNotAKey
	}

	return refused(res)
}

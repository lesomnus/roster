package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/terminal"
)

// Minting is a key made from the app's page, in two requests: `POST /begin`
// asks roster's front door for one ([Config.Account]) and answers where the
// person says yes to it, and `POST /poll` answers the key, once, to the person
// it is for. An app mounts it under a path of its choosing, behind whatever
// puts its session in the request's context, since [Config.Who] is asked with
// that:
//
//	mux.Handle("/keys/", http.StripPrefix("/keys", r.Minting()))
//
// Each takes a JSON body, said by its `content-type` -- which a page of another
// origin's cannot send without being let -- and is answered in JSON:
//
//	begin  {"name", "allow": […], "scope", "date_expired"}
//	       200 {"handle", "user_code", "verification_uri", "verification_uri_complete", "expires_in", "interval"}
//	poll   {"handle"}
//	       200 {"token"}
//	       400 {"error"}, or {"error": "refused", "error_description"}
//
// `allow` may be empty or left out, since the key is always for the app: such a
// key says who its person is there, and an app that holds a key to its methods
// refuses it every call. It is a key and no sign-in, so it goes on when its
// person signs out everywhere, and is ended by name.
//
// The names are the front door's (`account/device.go`), less the device code,
// which is what a poll is answered the key by and stays on the server. `error`
// is one of its words: `authorization_pending`, `slow_down`, `access_denied`,
// `expired_token` or `refused`.
//
// Any other answer is a sentence in plain text, as the front door's is: what
// the front door refused, by its own status and in its own words; `401`, with
// neither it nor roster asked, where nobody is signed in; `502` where one of
// the two could not be asked; `501` where the app named no front door; and
// `500` where the app's own session or [Pending] failed.
func (r *Relay) Minting() http.Handler {
	h := &minting{r: r, tokens: pdpb.NewTokenServiceClient(r.conn), keys: rstr.NewApiKeyServiceClient(r.conn)}
	m := http.NewServeMux()
	m.HandleFunc("POST /begin", h.asked(h.begin))
	m.HandleFunc("POST /poll", h.asked(h.poll))

	return m
}

type minting struct {
	r      *Relay
	tokens pdpb.TokenServiceClient
	keys   rstr.ApiKeyServiceClient
}

// maxBegin and maxPoll are the most of a body that is read, the front door's
// own bounds of the same two.
const (
	maxBegin = 8 << 10
	maxPoll  = 4 << 10
)

// somebodyElses is what the page is told of a key that was approved by anybody
// but the person signed in.
const somebodyElses = "the key was approved by somebody other than the person signed in here, and was ended"

// asked is what both requests are held to before either is read: a front door
// to ask, somebody signed in, and a body that says it is JSON.
func (h *minting) asked(f func(w http.ResponseWriter, r *http.Request, who pdid.Id)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("cache-control", "no-store")
		if h.r.account.At == "" {
			http.Error(w, "this deployment does not sign terminals in", http.StatusNotImplemented)
			return
		}

		ctx := r.Context()
		who, _, err := h.r.person(ctx)
		if errors.Is(err, ErrNobody) {
			http.Error(w, ErrNobody.Error(), http.StatusUnauthorized)
			return
		}
		if err != nil {
			log.From(ctx).WarnContext(ctx, "who is signed in could not be read", slog.Any("error", err))
			http.Error(w, "who is signed in could not be read", http.StatusInternalServerError)
			return
		}
		if t, _, _ := mime.ParseMediaType(r.Header.Get("content-type")); t != "application/json" {
			http.Error(w, "content-type: this is asked in application/json", http.StatusUnsupportedMediaType)
			return
		}

		f(w, r, who)
	}
}

func (h *minting) begin(w http.ResponseWriter, r *http.Request, who pdid.Id) {
	var in struct {
		Name        string   `json:"name"`
		Allow       []string `json:"allow"`
		Scope       string   `json:"scope"`
		DateExpired string   `json:"date_expired"`
	}
	if !strictly(w, r, maxBegin, &in, "a name and what to allow") {
		return
	}

	// Read here since `terminal` takes a time, and refused in the front door's
	// words. A time that is Go's zero is none to `terminal`, so passed on it
	// would be a key with no end for one asked to have ended long ago.
	var ends time.Time
	if in.DateExpired != "" {
		v, err := time.Parse(time.RFC3339, in.DateExpired)
		if err != nil {
			http.Error(w, "date_expired: when the key stops working, as RFC 3339 writes a time", http.StatusBadRequest)
			return
		}
		if v.IsZero() {
			http.Error(w, "date_expired: a key cannot have already expired", http.StatusBadRequest)
			return
		}
		ends = v
	}

	ctx := r.Context()
	door, cancel := context.WithTimeout(ctx, h.r.wait)
	defer cancel()

	// `SignIn` is left unsaid: nobody signs in here. The person is at the app's
	// page already and makes a key for something else to hold, a script or a
	// machine, which must go on when they sign out everywhere; and marked, one
	// that names nothing would be its whole person at an app (`relying.Api`)
	// in the hands of a script that was meant to be allowed nothing.
	b, err := h.r.account.Begin(door, terminal.Asking{
		Name: in.Name, App: h.r.app, Allow: in.Allow, Scope: in.Scope, DateExpired: ends,
	})
	if err == nil && b.DeviceCode == "" {
		err = errors.New("it answered a begin with no code")
	}
	if err != nil {
		doorSaid(ctx, w, err)
		return
	}

	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // it never fails: crypto/rand ends the program instead
	handle := base64.RawURLEncoding.EncodeToString(raw)
	if err := h.r.pending.Keep(ctx, handle, Waiting{Holder: who, DeviceCode: b.DeviceCode, Expires: b.Expires}); err != nil {
		log.From(ctx).WarnContext(ctx, "a code begun at the front door could not be kept", slog.Any("error", err))
		http.Error(w, "cannot begin", http.StatusInternalServerError)
		return
	}

	answered(w, http.StatusOK, map[string]any{
		"handle":                    handle,
		"user_code":                 b.UserCode,
		"verification_uri":          b.VerificationUri,
		"verification_uri_complete": b.VerificationUriComplete,
		"expires_in":                int(math.Round(time.Until(b.Expires).Seconds())),
		"interval":                  int(b.Interval.Seconds()),
	})
}

func (h *minting) poll(w http.ResponseWriter, r *http.Request, who pdid.Id) {
	var in struct {
		Handle string `json:"handle"`
	}
	if !strictly(w, r, maxPoll, &in, "handle") {
		return
	}

	// Not ended by a page that leaves. The front door hands a key over once, so
	// from the asking on this is seen through: a key of somebody else's is
	// ended whether or not anybody is there to be told.
	ctx := context.WithoutCancel(r.Context())
	v, ok, err := h.r.pending.Find(ctx, in.Handle)
	if err != nil {
		log.From(ctx).WarnContext(ctx, "a code begun at the front door could not be read", slog.Any("error", err))
		http.Error(w, "the code could not be read", http.StatusInternalServerError)
		return
	}
	if !ok || v.Holder != who || !time.Now().Before(v.Expires) {
		// One answer for the three, so that nobody learns a handle is
		// somebody's.
		no(w, "expired_token", "")
		return
	}

	door, cancel := context.WithTimeout(ctx, h.r.wait)
	defer cancel()
	token, err := h.r.account.Poll(door, v.DeviceCode)

	var refused *terminal.Refused
	switch {
	case err == nil:
		h.drop(ctx, in.Handle)
		h.handOver(ctx, w, who, token)
	case errors.Is(err, terminal.ErrPending):
		no(w, "authorization_pending", "")
	case errors.Is(err, terminal.ErrSlowDown):
		no(w, "slow_down", "")
	case errors.Is(err, terminal.ErrDenied):
		h.drop(ctx, in.Handle)
		no(w, "access_denied", "")
	case errors.Is(err, terminal.ErrExpired):
		h.drop(ctx, in.Handle)
		no(w, "expired_token", "")
	case errors.As(err, &refused) && refused.Status == http.StatusBadRequest:
		h.drop(ctx, in.Handle)
		no(w, "refused", refused.Words)
	default:
		// No word about the code, which may be answered yet.
		doorSaid(ctx, w, err)
	}
}

// handOver answers the key to `who` where it is theirs, and ends it where it is
// anybody else's: a begin names nobody, so the key is whoever's said yes, and
// the app is the only one that knows who asked. One that could not be checked,
// or not ended, is answered to nobody.
func (h *minting) handOver(ctx context.Context, w http.ResponseWriter, who pdid.Id, token string) {
	const unchecked = "a key was made and could not be checked just now, so it is not handed over"

	v, err := ask(ctx, h.r, h.tokens.Introspect, pdpb.TokenIntrospectRequest_builder{Token: token}.Build())
	if err != nil {
		log.From(ctx).WarnContext(ctx, "a key was made that could not be checked, and was not handed over", slog.Any("error", err))
		http.Error(w, unchecked, http.StatusBadGateway)
		return
	}
	if bytes.Equal(v.GetId(), who.Bytes()) {
		answered(w, http.StatusOK, map[string]any{"token": token})
		return
	}

	if _, err := ask(ctx, h.r, h.keys.Erase, rstr.ApiKeyRef_builder{Id: v.GetCredentialId()}.Build()); err != nil {
		key := fmt.Sprintf("%x", v.GetCredentialId())
		if id, err := pdid.From(v.GetCredentialId()); err == nil {
			key = id.String()
		}
		log.From(ctx).WarnContext(ctx, "a key was made for somebody other than who asked for it and could not be ended, and was not handed over",
			slog.String("key", key), slog.Any("error", err))
		http.Error(w, unchecked, http.StatusBadGateway)
		return
	}
	no(w, "refused", somebodyElses)
}

// drop forgets a code that is over. One that could not be is a code the front
// door has forgotten, so it is said in the log and changes no answer.
func (h *minting) drop(ctx context.Context, handle string) {
	if err := h.r.pending.Drop(ctx, handle); err != nil {
		log.From(ctx).WarnContext(ctx, "a code that is over could not be dropped", slog.Any("error", err))
	}
}

// doorSaid is what the front door refused, by its status and in its words, and
// `502` for one that could not be asked. Where it is dialed is for the log.
//
// An answer that is no refusal and not what the contract says is the second,
// and its body is in neither place: it may hold what a good one does.
func doorSaid(ctx context.Context, w http.ResponseWriter, err error) {
	var refused *terminal.Refused
	if errors.As(err, &refused) {
		if refused.Status >= http.StatusBadRequest {
			if s := refused.RetryAfter; s > 0 {
				w.Header().Set("retry-after", strconv.Itoa(int(math.Ceil(s.Seconds()))))
			}
			http.Error(w, refused.Error(), refused.Status)
			return
		}
		err = fmt.Errorf("it answered %d with what is not its contract", refused.Status)
	}
	if ctx.Err() == nil {
		log.From(ctx).WarnContext(ctx, "roster's front door could not be asked", slog.Any("error", err))
	}
	http.Error(w, "roster's front door cannot be asked just now", http.StatusBadGateway)
}

// strictly reads a JSON body into `v`, and refuses one that is none, in the
// words `what` it should be, and one with a field `v` does not have, by name:
// as the front door reads its own.
func strictly(w http.ResponseWriter, r *http.Request, most int64, v any, what string) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, most))
	d.DisallowUnknownFields()
	err := d.Decode(v)
	if err == nil {
		return true
	}
	if rest, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		if name, err := strconv.Unquote(rest); err == nil {
			what = name + ": this request has no such field"
		}
	}
	http.Error(w, what, http.StatusBadRequest)

	return false
}

// no is a poll that is not a key, in the front door's shape.
func no(w http.ResponseWriter, why, said string) {
	out := map[string]any{"error": why}
	if said != "" {
		out["error_description"] = said
	}
	answered(w, http.StatusBadRequest, out)
}

func answered(w http.ResponseWriter, code int, v any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

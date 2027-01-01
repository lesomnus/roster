package profilepull

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"
)

// SlackEvents accepts Slack's Events API for one workspace. The worker
// consumes only member IDs and fetches the current profile independently.
type SlackEvents struct {
	team    string
	secret  []byte
	now     func() time.Time
	members chan string

	mu     sync.Mutex
	recent [256]string // recently queued event IDs, including completed work
	next   int
}

const maxEvent = 1 << 20

var (
	teamID   = regexp.MustCompile(`^T[A-Z0-9]{1,63}$`)
	memberID = regexp.MustCompile(`^[UW][A-Z0-9]{1,63}$`)
)

// NewSlackEvents requires the workspace ID and the app's signing secret.
// A trailing line ending from a mounted secret file is allowed.
func NewSlackEvents(team string, secret []byte) (*SlackEvents, error) {
	if !teamID.MatchString(team) {
		return nil, errors.New("--slack-team: expected a Slack workspace ID")
	}
	secret = bytes.TrimSuffix(bytes.TrimSuffix(secret, []byte("\n")), []byte("\r"))
	if len(secret) == 0 || len(secret) > 4096 || bytes.ContainsAny(secret, " \t\r\n\x00") {
		return nil, errors.New("--slack-signing-secret-file: expected one nonempty line")
	}
	return &SlackEvents{team: team, secret: bytes.Clone(secret), now: time.Now, members: make(chan string, 64)}, nil
}

// Members supplies work for [Job.SyncSlackMember]. A full queue leaves Slack
// free to retry. The regular full pass covers missed notifications.
func (s *SlackEvents) Members() <-chan string { return s.members }

func (s *SlackEvents) enqueue(event, member string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.Contains(s.recent[:], event) {
		return true
	}
	select {
	case s.members <- member:
		s.recent[s.next] = event
		s.next = (s.next + 1) % len(s.recent)
		return true
	default:
		return false
	}
}

// Authenticate the raw bytes, before JSON decoding even for URL verification.
func (s *SlackEvents) signed(h http.Header, body []byte) bool {
	times, signatures := h.Values("X-Slack-Request-Timestamp"), h.Values("X-Slack-Signature")
	if len(times) != 1 || len(signatures) != 1 {
		return false
	}
	stamp, err := strconv.ParseInt(times[0], 10, 64)
	now := s.now().Unix()
	if err != nil || stamp < now-300 || stamp > now+300 {
		return false
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte("v0:" + times[0] + ":"))
	mac.Write(body)
	return hmac.Equal([]byte("v0="+hex.EncodeToString(mac.Sum(nil))), []byte(signatures[0]))
}

func (s *SlackEvents) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path != "/slack/events" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEvent))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		} else {
			w.WriteHeader(http.StatusBadRequest)
		}
		return
	}
	if !s.signed(r.Header, body) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var v struct {
		Type      string `json:"type"`
		Team      string `json:"team_id"`
		Challenge string `json:"challenge"`
		ID        string `json:"event_id"`
		Event     struct {
			Type string          `json:"type"`
			User json.RawMessage `json:"user"`
		} `json:"event"`
	}
	if json.Unmarshal(body, &v) != nil || v.Type == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// Slack verifies the URL before installation and omits team_id then.
	if v.Team != s.team && !(v.Type == "url_verification" && v.Team == "") {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if v.Type == "url_verification" {
		if v.Challenge == "" || len(v.Challenge) > 1024 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"challenge": v.Challenge})
		return
	}
	if v.Type == "event_callback" && v.Event.Type == "user_change" {
		var user struct {
			ID   string `json:"id"`
			Team string `json:"team_id"`
		}
		if json.Unmarshal(v.Event.User, &user) != nil || v.ID == "" || len(v.ID) > 128 || !memberID.MatchString(user.ID) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if user.Team != "" && user.Team != s.team {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !s.enqueue(v.ID, user.ID) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}

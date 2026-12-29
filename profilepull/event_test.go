package profilepull

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	fakeSigningSecret       = "synthetic-test-secret"
	eventTime         int64 = 1777777777
	changedUser             = `{"type":"event_callback", "team_id":"T01", "event_id":"Ev01",
		"event":{"type":"user_change","user":{"id":"U11","team_id":"T01","profile":{"display_name":"private-name"}}}}`
)

func eventHandler(t *testing.T) *SlackEvents {
	t.Helper()
	h, err := NewSlackEvents("T01", []byte(fakeSigningSecret+"\r\n"))
	require.NoError(t, err)
	h.now = func() time.Time { return time.Unix(eventTime, 0) }
	return h
}

func delivery(body string, stamp int64) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/slack/events", strings.NewReader(body))
	mac := hmac.New(sha256.New, []byte(fakeSigningSecret))
	fmt.Fprintf(mac, "v0:%d:%s", stamp, body)
	r.Header.Set("X-Slack-Request-Timestamp", fmt.Sprint(stamp))
	r.Header.Set("X-Slack-Signature", fmt.Sprintf("v0=%x", mac.Sum(nil)))
	return r
}

func deliver(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestSlackEventsRequireAWorkspaceAndSigningSecret(t *testing.T) {
	for _, team := range []string{"", "workspace", "T01,T02", "T01\n"} {
		_, err := NewSlackEvents(team, []byte(fakeSigningSecret))
		require.Error(t, err)
	}
	for _, key := range []string{"", " ", "one\ntwo", strings.Repeat("a", 4097)} {
		_, err := NewSlackEvents("T01", []byte(key))
		require.Error(t, err)
	}
}

func TestSlackAuthenticatesTheChallengeAndAnswersOnlyIt(t *testing.T) {
	h := eventHandler(t)
	const challenge = `{"type":"url_verification","challenge":"abc","token":"private-token"}`
	w := deliver(h, delivery(challenge, eventTime))
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, `{"challenge":"abc"}`, w.Body.String())
	require.Equal(t, "application/json", w.Header().Get("Content-Type"))
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	for _, modify := range []func(*http.Request){
		func(r *http.Request) { r.Header.Del("X-Slack-Signature") },
		func(r *http.Request) { r.Header.Add("X-Slack-Signature", r.Header.Get("X-Slack-Signature")) },
		func(r *http.Request) { r.Header.Add("X-Slack-Request-Timestamp", fmt.Sprint(eventTime)) },
		func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader(challenge + " ")) },
	} {
		r := delivery(challenge, eventTime)
		modify(r)
		w := deliver(h, r)
		require.Equal(t, 401, w.Code)
		require.Empty(t, w.Body.String())
	}
	require.Empty(t, h.Members())
}

func TestSlackNotificationChecksTheEnvelopeBeforeScheduling(t *testing.T) {
	h := eventHandler(t)
	for _, tc := range []struct {
		body string
		want int
	}{
		{"{", 400},
		{`{"type":"url_verification"}`, 400},
		{`{"type":"url_verification","team_id":"T02","challenge":"abc"}`, 403},
		{strings.Replace(changedUser, "T01", "T02", 1), 403},
		{strings.Replace(changedUser, "T01", "", 1), 403},
		{strings.Replace(changedUser, `"U11","team_id":"T01"`, `"U11","team_id":"T02"`, 1), 403},
		{strings.Replace(changedUser, "U11", "", 1), 400},
		{strings.Replace(changedUser, "Ev01", "", 1), 400},
		{`{"type":"event_callback","team_id":"T01","event":{"type":"message","user":"U11"}}`, 200},
		{strings.Repeat("x", maxEvent+1), 413},
	} {
		w := deliver(h, delivery(tc.body, eventTime))
		require.Equal(t, tc.want, w.Code)
		require.Empty(t, w.Body.String())
	}
	for _, stamp := range []int64{eventTime - 301, eventTime + 301} {
		require.Equal(t, 401, deliver(h, delivery(changedUser, stamp)).Code)
	}
	wrongPath := delivery(changedUser, eventTime)
	wrongPath.URL.Path = "/"
	require.Equal(t, 404, deliver(h, wrongPath).Code)
	wrongMethod := delivery(changedUser, eventTime)
	wrongMethod.Method = http.MethodGet
	require.Equal(t, 405, deliver(h, wrongMethod).Code)
	require.Empty(t, h.Members())
}

func TestSlackRetriesQueueOnlyOneMemberAndNeverWaitForRefresh(t *testing.T) {
	h := eventHandler(t)
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			w := deliver(h, delivery(changedUser, eventTime))
			if w.Code != 200 || w.Body.Len() != 0 {
				t.Error("expected an empty acknowledgement")
			}
		})
	}
	group.Wait()
	require.Len(t, h.Members(), 1)
	require.Equal(t, "U11", <-h.Members())
	require.Equal(t, 200, deliver(h, delivery(changedUser, eventTime+5)).Code)
	require.Empty(t, h.Members())

	for i := 0; i < cap(h.Members()); i++ {
		body := strings.Replace(changedUser, "Ev01", fmt.Sprintf("Ev%d", 100+i), 1)
		require.Equal(t, 200, deliver(h, delivery(body, eventTime)).Code)
	}
	body := strings.Replace(changedUser, "Ev01", "EvMore", 1)
	require.Equal(t, 503, deliver(h, delivery(body, eventTime)).Code)
	<-h.Members()
	require.Equal(t, 200, deliver(h, delivery(body, eventTime)).Code)
	require.Len(t, h.Members(), cap(h.Members()))
}

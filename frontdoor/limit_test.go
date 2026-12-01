package frontdoor

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// limitedDoor is a door that counts `POST /session` by address as `c` says,
// with `held` addresses remembered, in front of a handler that counts what
// reached it.
func limitedDoor(t *testing.T, c AddressLimit, held int) (http.Handler, *atomic.Int64) {
	t.Helper()
	l, err := newLimiter(c, held)
	require.NoError(t, err)

	reached := &atomic.Int64{}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	})

	return l.Only(next, "POST /session"), reached
}

// tryFrom is one `POST /session` from `remote`, with `header` set to `from`
// where `from` is not empty.
func tryFrom(h http.Handler, remote, header, from string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "http://login.example.com/session", nil)
	r.RemoteAddr = remote
	if from != "" {
		r.Header.Set(header, from)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	return w
}

// frozen is a clock that stands still until it is moved.
type frozen struct{ at time.Time }

func (f *frozen) now() time.Time { return f.at }

// TestAnIPv6AddressIsCountedWithItsSlash64: a host on IPv6 has the whole of
// its /64 to send from, so two addresses of one /64 are one bucket and two of
// different ones are two. Counted by the address alone, a host was as many
// senders as it liked.
func TestAnIPv6AddressIsCountedWithItsSlash64(t *testing.T) {
	x := require.New(t)
	clock := &frozen{at: time.Unix(1_800_000_000, 0)}
	h, _ := limitedDoor(t, AddressLimit{From: "X-Client", Burst: 1, Every: time.Hour, Now: clock.now}, RememberedAddresses)

	x.Equal(http.StatusUnauthorized, tryFrom(h, "10.0.0.1:1", "X-Client", "2001:db8:1:2::1").Code)
	x.Equal(http.StatusTooManyRequests, tryFrom(h, "10.0.0.1:1", "X-Client", "2001:db8:1:2:ffff::9").Code,
		"another address of the same /64 was a bucket of its own")
	x.Equal(http.StatusUnauthorized, tryFrom(h, "10.0.0.1:1", "X-Client", "2001:db8:1:3::1").Code,
		"an address of another /64 was counted with the first")

	// And an IPv4 address written as IPv6 is the IPv4 address.
	x.Equal(http.StatusUnauthorized, tryFrom(h, "10.0.0.1:1", "X-Client", "192.0.2.7").Code)
	x.Equal(http.StatusTooManyRequests, tryFrom(h, "10.0.0.1:1", "X-Client", "::ffff:192.0.2.7").Code)
}

// TestARequestWithNoAddressUnderTheHeaderIsCountedWithTheOthersLikeIt: where
// the header the deployment named is missing, or says nothing that is an
// address, the request is counted in one bucket with every other such -- so
// a proxy that stops writing it does not open the door to as many tries as
// anybody likes.
func TestARequestWithNoAddressUnderTheHeaderIsCountedWithTheOthersLikeIt(t *testing.T) {
	x := require.New(t)
	clock := &frozen{at: time.Unix(1_800_000_000, 0)}
	h, reached := limitedDoor(t, AddressLimit{From: "X-Client", Burst: 2, Every: time.Hour, Now: clock.now}, RememberedAddresses)

	x.Equal(http.StatusUnauthorized, tryFrom(h, "198.51.100.1:1", "X-Client", "").Code)
	x.Equal(http.StatusUnauthorized, tryFrom(h, "198.51.100.2:1", "X-Client", "not an address").Code)
	x.Equal(http.StatusTooManyRequests, tryFrom(h, "198.51.100.3:1", "X-Client", "").Code,
		"a request with no address under the header was not counted")
	x.Equal(int64(2), reached.Load())

	// A list is read by its first address.
	x.Equal(http.StatusUnauthorized, tryFrom(h, "198.51.100.1:1", "X-Client", "203.0.113.5, 10.0.0.1").Code)
	x.Equal(http.StatusUnauthorized, tryFrom(h, "198.51.100.1:1", "X-Client", "203.0.113.5:443").Code)
	x.Equal(http.StatusTooManyRequests, tryFrom(h, "198.51.100.1:1", "X-Client", "203.0.113.5").Code)
}

// TestPeerCountsTheConnectionsOwnAddress: `peer` is the address the
// connection came from, and a header a client wrote is not read.
func TestPeerCountsTheConnectionsOwnAddress(t *testing.T) {
	x := require.New(t)
	clock := &frozen{at: time.Unix(1_800_000_000, 0)}
	h, _ := limitedDoor(t, AddressLimit{From: Peer, Burst: 1, Every: time.Hour, Now: clock.now}, RememberedAddresses)

	x.Equal(http.StatusUnauthorized, tryFrom(h, "192.0.2.1:5000", "X-Forwarded-For", "203.0.113.1").Code)
	x.Equal(http.StatusTooManyRequests, tryFrom(h, "192.0.2.1:5001", "X-Forwarded-For", "203.0.113.2").Code,
		"a header a client wrote made it another address")
	x.Equal(http.StatusUnauthorized, tryFrom(h, "192.0.2.2:5000", "", "").Code)
	x.Equal(http.StatusUnauthorized, tryFrom(h, "[2001:db8::1]:5000", "", "").Code)
	x.Equal(http.StatusTooManyRequests, tryFrom(h, "[2001:db8::2]:5000", "", "").Code)
}

// TestAtMostSoManyAddressesAreRemembered: the addresses are the sender's to
// invent, so the table is bounded by its size, and the address idle longest
// is forgotten first -- which costs it nothing but a full bucket, the one an
// address never seen has.
func TestAtMostSoManyAddressesAreRemembered(t *testing.T) {
	x := require.New(t)
	clock := &frozen{at: time.Unix(1_800_000_000, 0)}
	l, err := newLimiter(AddressLimit{From: "X-Client", Burst: 1, Every: time.Hour, Now: clock.now}, 3)
	x.NoError(err)
	h := l.Only(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }), "POST /session")

	for _, v := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"} {
		x.Equal(http.StatusUnauthorized, tryFrom(h, "10.0.0.1:1", "X-Client", v).Code)
	}
	// The first is asked again, so the second is now the one idle longest.
	x.Equal(http.StatusTooManyRequests, tryFrom(h, "10.0.0.1:1", "X-Client", "192.0.2.1").Code)

	for i := range 1000 {
		tryFrom(h, "10.0.0.1:1", "X-Client", fmt.Sprintf("198.51.%d.%d", i/256, i%256))
	}
	x.LessOrEqual(len(l.at), 3)
	x.Equal(len(l.at), l.idle.Len())

	x.Equal(http.StatusUnauthorized, tryFrom(h, "10.0.0.1:1", "X-Client", "192.0.2.1").Code,
		"an address forgotten was not a full bucket")

	// And bounded with nothing forgotten too soon: three addresses, each
	// asked in turn, stay three empty buckets.
	l2, err := newLimiter(AddressLimit{From: "X-Client", Burst: 1, Every: time.Hour, Now: clock.now}, 3)
	x.NoError(err)
	h2 := l2.Only(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }), "POST /session")
	for _, v := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"} {
		tryFrom(h2, "10.0.0.1:1", "X-Client", v)
	}
	x.Equal(http.StatusTooManyRequests, tryFrom(h2, "10.0.0.1:1", "X-Client", "192.0.2.1").Code)
	x.Equal(http.StatusTooManyRequests, tryFrom(h2, "10.0.0.1:1", "X-Client", "192.0.2.2").Code)
	x.Equal(http.StatusTooManyRequests, tryFrom(h2, "10.0.0.1:1", "X-Client", "192.0.2.3").Code)

	x.Equal(RememberedAddresses, 65536)
}

// TestOnlyTheRoadsNamedAreCounted: what a door does not name -- its page,
// its assets, a `GET` of the same path -- is answered however often it is
// asked.
func TestOnlyTheRoadsNamedAreCounted(t *testing.T) {
	x := require.New(t)
	clock := &frozen{at: time.Unix(1_800_000_000, 0)}
	h, _ := limitedDoor(t, AddressLimit{From: Peer, Burst: 1, Every: time.Hour, Now: clock.now}, RememberedAddresses)

	x.Equal(http.StatusUnauthorized, tryFrom(h, "192.0.2.1:1", "", "").Code)
	x.Equal(http.StatusTooManyRequests, tryFrom(h, "192.0.2.1:1", "", "").Code)
	for _, path := range []string{"/", "/assets/index.js", "/session"} {
		r := httptest.NewRequest(http.MethodGet, "http://login.example.com"+path, nil)
		r.RemoteAddr = "192.0.2.1:1"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		x.Equal(http.StatusUnauthorized, w.Code, "GET %s was counted", path)
	}
}

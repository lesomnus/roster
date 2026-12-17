package frontdoor

import (
	"container/list"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A front door on the internet, and what one address may try there.
//
// # What stood in the way, and what did not
//
// The lockout counts on the **account**: ten wrong answers and it is closed
// for a quarter of an hour, whoever typed them and from wherever. So whoever
// can name an account can close it, as often as they like, and from one
// machine name every account they know of. roster's own rate limit
// (`server.limit`) counts by tenant and by process and is off unless said,
// and a door's calls are all its tenant's. Nothing counted by who is asking:
// no address was read, and the provider round trips a door holds open
// (`arrives.StatesHeld`) were there for one sender to fill.
//
// # What this counts, and by what
//
// A request of the kinds a door names ([Limiter.Only]): those by somebody not
// signed in that try a secret, start a provider's round trip or have mail
// sent. Each is counted against the address it came from, in a bucket of
// [AddressLimit.Burst] tries that fills by one every [AddressLimit.Every], and
// one past it is answered `429` with `Retry-After` and nothing else happens:
// nothing is asked of roster or Hydra, no secret is compared, nothing counts
// against anybody's lockout, no round trip is begun, no mail is sent. So one
// address closes no more accounts than its allowance reaches.
//
// # Which address, and why it is the deployment's to say
//
// Behind an ingress every request arrives from the ingress, so the
// connection's own address counted is one bucket for everybody: the first
// stranger to spend it is everybody refused. The address the deployment's
// proxy saw is in a header the proxy writes, and which header that is, is the
// deployment's to know -- so it is said ([AddressLimit.From]), and nothing is
// counted until it is. There is no list of trusted proxies and no walk of
// `X-Forwarded-For`: naming a header says every request reaches this door
// through a proxy that writes it. Where that is not so, whoever reaches the
// door another way writes the header themselves, and is counted as whatever
// address they wrote.
//
// # In this process, and how many
//
// A bucket an address, an IPv6 address counted with its /64 as the directory
// counts connections (`ldap/wire`), since a host there has the whole of that
// to send from. At most [RememberedAddresses] of them, the one idle longest
// forgotten first: the addresses are the sender's to invent, so what bounds the
// table is its size and not silence, which is why payday's limiter
// (`grpcx.MemLimiter`, forgotten as its keys go quiet and counting by tenant
// at gRPC's door) is not this one. A forgotten bucket is a full one, which is
// what an address never seen has. Two replicas are two counts.

// Peer is [AddressLimit.From] for the connection's own address.
const Peer = "peer"

// RememberedAddresses is how many addresses a [Limiter] holds a bucket for.
const RememberedAddresses = 1 << 16

// AddressLimit is what a deployment says about counting by address
// (`login.limit.address`, `account.limit.address`).
type AddressLimit struct {
	// From is where the address is: the name of the header the deployment's
	// proxy writes the client's address in, whose first address is read where
	// it holds a list, or [Peer]. Empty counts nothing.
	From string

	// Burst is how many tries one address may make at once, and Every how
	// often one more is allowed after that.
	Burst int
	Every time.Duration

	// Now is the clock the buckets fill by. Nil is `time.Now`.
	Now func() time.Time
}

// Set is whether anything is counted.
func (c AddressLimit) Set() bool { return c.From != "" }

// Limiter counts the tries of each address, as an [AddressLimit] says.
//
// A nil one counts nothing, which is what a door told nothing has.
type Limiter struct {
	c    AddressLimit
	held int

	mu      sync.Mutex
	at      map[netip.Addr]*list.Element
	idle    *list.List // of *bucket, the most recently asked first
	unread  time.Time  // when a request with no address was last said
	unreads int        // and how many since
}

type bucket struct {
	from   netip.Addr
	tokens float64
	at     time.Time
}

// NewLimiter is the limiter an [AddressLimit] says, or nil where it says
// nothing is counted.
func NewLimiter(c AddressLimit) (*Limiter, error) {
	return newLimiter(c, RememberedAddresses)
}

func newLimiter(c AddressLimit, held int) (*Limiter, error) {
	if !c.Set() {
		if c.Burst != 0 || c.Every != 0 {
			return nil, errors.New("frontdoor: AddressLimit.From: where the address is, a header or peer; a burst and a pace count nothing without it")
		}

		return nil, nil
	}
	if c.From != Peer && !headerName(c.From) {
		return nil, fmt.Errorf("frontdoor: AddressLimit.From: %q is neither %s nor the name of a header", c.From, Peer)
	}
	if c.Burst < 1 {
		return nil, errors.New("frontdoor: AddressLimit.Burst: how many tries an address may make at once, at least one")
	}
	if c.Every <= 0 {
		return nil, errors.New("frontdoor: AddressLimit.Every: how often one more try is allowed, a positive duration")
	}
	if c.Now == nil {
		c.Now = time.Now
	}

	return &Limiter{c: c, held: max(held, 1), at: map[netip.Addr]*list.Element{}, idle: list.New()}, nil
}

// headerName is whether `v` is a header's name as RFC 9110 spells a token.
func headerName(v string) bool {
	if v == "" {
		return false
	}
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", r):
		default:
			return false
		}
	}

	return true
}

// Only counts the requests `roads` match -- patterns as [http.ServeMux] reads
// them, `POST /session` -- and hands every request on to `next`, counted or
// not. It is outermost, so a request past its address's allowance is answered
// before anything `next` would do.
//
// A nil limiter is `next`.
func (l *Limiter) Only(next http.Handler, roads ...string) http.Handler {
	if l == nil {
		return next
	}

	counted := l.counted(next)
	m := http.NewServeMux()
	for _, road := range roads {
		m.Handle(road, counted)
	}
	m.Handle("/", next)

	return m
}

func (l *Limiter) counted(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wait, ok := l.allow(r)
		if !ok {
			seconds := int(math.Ceil(wait.Seconds()))
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			http.Error(w, tooMany(seconds), http.StatusTooManyRequests)

			return
		}

		next.ServeHTTP(w, r)
	})
}

// allow takes a try from the bucket of the address `r` is from, and answers
// how long until there is one where there is none.
func (l *Limiter) allow(r *http.Request) (time.Duration, bool) {
	from := l.from(r)
	now := l.c.Now()

	l.mu.Lock()
	defer l.mu.Unlock()

	if !from.IsValid() {
		l.unaddressed(r, now)
	}

	var b *bucket
	if e, ok := l.at[from]; ok {
		l.idle.MoveToFront(e)
		b = e.Value.(*bucket)
	} else {
		// Forgotten, or never seen: a full bucket either way.
		if l.idle.Len() >= l.held {
			oldest := l.idle.Back()
			l.idle.Remove(oldest)
			delete(l.at, oldest.Value.(*bucket).from)
		}
		b = &bucket{from: from, tokens: float64(l.c.Burst), at: now}
		l.at[from] = l.idle.PushFront(b)
	}

	if d := now.Sub(b.at); d > 0 {
		b.tokens = min(float64(l.c.Burst), b.tokens+float64(d)/float64(l.c.Every))
		b.at = now
	}
	if b.tokens >= 1 {
		b.tokens--

		return 0, true
	}

	return time.Duration((1 - b.tokens) * float64(l.c.Every)), false
}

// from is the address a request is counted against: what [AddressLimit.From]
// says, the IPv4 address or the /64 of the IPv6 one, and the zero address --
// one bucket of its own -- where nothing there can be read.
func (l *Limiter) from(r *http.Request) netip.Addr {
	v := r.RemoteAddr
	if l.c.From != Peer {
		v, _, _ = strings.Cut(r.Header.Get(l.c.From), ",")
	}
	v = strings.TrimSpace(v)

	a, err := netip.ParseAddr(v)
	if err != nil {
		p, err := netip.ParseAddrPort(v)
		if err != nil {
			return netip.Addr{}
		}
		a = p.Addr()
	}
	a = a.WithZone("").Unmap()
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.Addr()
		}
	}

	return a
}

// unaddressed says, once a minute at most, that requests are arriving with no
// address where the deployment said one would be. They are counted together
// rather than not at all, so a proxy that stops writing the header does not
// open the door; and said, since everybody behind it then shares one bucket.
func (l *Limiter) unaddressed(r *http.Request, now time.Time) {
	l.unreads++
	if !l.unread.IsZero() && now.Sub(l.unread) < time.Minute {
		return
	}
	slog.WarnContext(r.Context(), "frontdoor: requests arrived with no address where the limit reads one; they are counted together, as one address",
		"from", l.c.From, "requests", l.unreads)
	l.unread, l.unreads = now, 0
}

// tooMany is what a person is told past their address's allowance, in the
// words the shipped pages say it in (`ts/lib/signin.tsx`, `tooMany`): what a
// page that posts a form and draws the answer shows -- a mailed link's -- and
// what `roster sign-in` prints. A page that reads `Retry-After` says the same
// from the seconds (`web/frontdoor.js`, `limited`).
func tooMany(seconds int) string {
	const said = "too many tries were made from here; try again "
	switch {
	case seconds <= 0:
		return said + "in a moment"
	case seconds == 1:
		return said + "in a second"
	case seconds < 120:
		return said + "in " + strconv.Itoa(seconds) + " seconds"
	default:
		return said + "in " + strconv.Itoa((seconds+59)/60) + " minutes"
	}
}

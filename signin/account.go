package signin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/lesomnus/payday/slug"

	"github.com/lesomnus/roster/terminal"
)

func (c *Client) account(at string) terminal.Account {
	return terminal.Account{At: at, Http: c.client()}
}

// accountWays asks the account app what its own page asks it.
func (s *SignIn) accountWays(ctx context.Context) (waysAnswer, error) {
	no := waysAnswer{}
	w, err := s.c.walk()
	if err != nil {
		return no, err
	}
	if w.base, err = url.Parse(strings.TrimSuffix(s.way.Account, "/") + "/"); err != nil {
		return no, err
	}

	a, err := w.get(ctx, w.at("providers"))
	if err != nil {
		return no, err
	}
	if a.status != http.StatusOK {
		return no, a.refused()
	}
	var v struct {
		Tenant struct {
			Alias string `json:"alias"`
			Name  string `json:"name"`
		} `json:"tenant"`
		Password  bool       `json:"password"`
		Terminal  bool       `json:"terminal"`
		Providers []provider `json:"providers"`
	}
	if err := a.json(&v); err != nil {
		return no, err
	}
	// Before anybody types anything: what they would be signed in for could
	// not be made.
	if !v.Terminal {
		return no, ErrTerminalOff
	}
	s.w = w
	tenant := v.Tenant.Name
	if tenant == "" {
		tenant = v.Tenant.Alias
	}

	return waysAnswer{tenant: tenant, password: v.Password, providers: v.Providers}, nil
}

// begin asks for the key, as any terminal does.
func (s *SignIn) begin(ctx context.Context) (terminal.Begun, kept, error) {
	life := s.asking.Life
	if life == 0 {
		life = DefaultLife
	}
	k := kept{
		Road: Key, Way: s.way, Name: s.asking.Name, Allow: s.asking.Allow, Scope: s.asking.Scope,
		Ends: time.Now().Add(life).UTC(),
	}
	if k.Name == "" {
		k.Name = nameOf(s.way.App)
	}
	b, err := s.c.account(s.way.Account).Begin(ctx, terminal.Asking{
		Name: k.Name, App: s.way.App, Allow: k.Allow, Scope: k.Scope, DateExpired: k.Ends,

		// It is the person signing in here, and not a key for a script: ended
		// with their other sign-ins, and served by the app as them where it
		// names no method (`ApiKey.sign_in`).
		SignIn: true,
	})
	if err != nil {
		return b, k, accountRefusal(err)
	}
	for _, v := range []string{b.VerificationUri, b.VerificationUriComplete} {
		if u, err := url.Parse(v); err != nil || v != "" && !terminal.Private(u) {
			return b, k, errors.New("the account app names an address to approve at that is not https")
		}
	}

	return b, k, nil
}

// nameOf is a name for a key, unique among the person's: the app, this machine,
// and a few letters that are another each time, since signing in again before
// the last key is ended would otherwise be refused for its name.
func nameOf(app string) string {
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(host, ".")
	name := slug.Slugify(app + "-" + host)
	if len(name) > 48 {
		name = name[:48]
	}

	return strings.TrimRight(name, "-") + "-" + slug.RandomAliasN(5)
}

func accountRefusal(err error) error {
	var no *terminal.Refused
	if !errors.As(err, &no) {
		return err
	}
	switch no.Status {
	case http.StatusNotImplemented:
		return ErrTerminalOff
	case http.StatusTooManyRequests:
		return &TooMany{After: no.RetryAfter}
	}

	return refusedIn(no.Status, no.Error())
}

// accountApprove is what the person's page does with a code, done by the one who
// is both ends of it: the key is asked for, approved as the person who has just
// signed in, and collected.
func (s *SignIn) accountApprove(ctx context.Context) (Step, error) {
	// The browser this was is over whatever comes of it, and its session with
	// it: what goes on is the key.
	defer func() {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()
		_, _ = s.w.do(c, http.MethodDelete, s.w.at("session"), "", nil)
	}()

	// Who they are, by roster's identifier: said by [Client.State], and no
	// reason to stop where it is not answered.
	var me struct {
		Id string `json:"id"`
	}
	if a, err := s.w.get(ctx, s.w.at("session")); err == nil && a.status == http.StatusOK {
		_ = a.json(&me)
	}

	b, k, err := s.begin(ctx)
	if err != nil {
		return Step{}, err
	}
	k.Subject = me.Id
	a, err := s.w.post(ctx, s.w.at("device/approve"), map[string]string{"user_code": b.UserCode})
	if err != nil {
		return Step{}, err
	}
	if a.status != http.StatusOK {
		return Step{}, a.refused()
	}
	if k.Key, err = s.c.account(s.way.Account).Poll(ctx, b.DeviceCode); err != nil {
		return Step{}, accountRefusal(err)
	}

	return Step{Next: Done}, s.c.keep(ctx, k)
}

func (s *SignIn) accountBrowser(ctx context.Context) (Code, error) {
	p, ok := s.c.pending()
	fresh := !ok || p.Road != Key || p.Server != s.c.c.Server || !reflect.DeepEqual(p.Way, s.way) ||
		!reflect.DeepEqual(p.Asking, s.asking) || !time.Now().Before(p.Expires)
	if fresh {
		b, k, err := s.begin(ctx)
		if err != nil {
			return Code{}, err
		}
		p = pending{
			Server: s.c.c.Server, Way: s.way, Road: Key, Asking: s.asking, Expires: b.Expires,
			Key: &k, Begun: &b, Interval: b.Interval,
		}
		if err := s.c.writePending(p); err != nil {
			return Code{}, err
		}
	}

	return Code{
		Address: p.Begun.VerificationUri, Complete: p.Begun.VerificationUriComplete,
		Code: p.Begun.UserCode, Expires: p.Expires, Fresh: fresh,
	}, nil
}

// arriving is how long past the end of what a caller said to wait an answer has
// that had begun to arrive by then.
const arriving = 5 * time.Second

// pollBy is one poll that is over by until; zero is no end but ctx's and the
// client's own. cut says that it was ended for until, and err is then none of
// the account app's.
//
// The account app hands a key over once and forgets the code with it, so an
// answer that is given up on may be a key nobody holds, alive in the person's
// list. So this errs towards the key: an answer whose first byte is here is read
// to its end, a little past until where it has to be. One that is still on its
// way when until comes is given up on, and can be such a key: the next run is
// then told that the code is over, and the person signs in again. That is the
// price of an end that is kept, and it is a moment wide, where no poll is begun
// with nothing left.
func (s *SignIn) pollBy(ctx context.Context, until time.Time, p pending) (key string, cut bool, err error) {
	a := s.c.account(p.Way.Account)
	if until.IsZero() {
		key, err = a.Poll(ctx, p.Begun.DeviceCode)

		return key, false, err
	}
	by, cancel := context.WithCancel(ctx)
	defer cancel()
	t := time.AfterFunc(time.Until(until), cancel)
	defer t.Stop()
	key, err = a.Poll(httptrace.WithClientTrace(by, &httptrace.ClientTrace{
		GotFirstResponseByte: func() { t.Reset(time.Until(until) + arriving) },
	}), p.Begun.DeviceCode)

	return key, err != nil && by.Err() != nil, err
}

// accountWait polls no faster than it was told, whichever run polled last, as
// `authoidc.Terminal.Finish` does at the issuer. What is in flight is held to
// until as the time between two polls is ([SignIn.pollBy]), and nothing is sent
// once it has passed.
func (s *SignIn) accountWait(ctx context.Context, until time.Time) error {
	over := func(err error) error { return errors.Join(err, s.c.removePending()) }
	for {
		p, ok := s.c.pending()
		if !ok || p.Road != Key {
			return ErrNothingPending
		}
		now := time.Now()
		if !now.Before(p.Expires) {
			return over(terminal.ErrExpired)
		}
		if !until.IsZero() && !now.Before(until) {
			return ErrPending
		}

		// No longer than the interval, whatever a clock set back says.
		if wait := min(p.Next.Sub(now), p.Interval); wait > 0 {
			late := false
			if !until.IsZero() && until.Sub(now) < wait {
				wait, late = max(until.Sub(now), 0), true
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("nobody approved the code in time: %w", ctx.Err())
			case <-time.After(wait):
			}
			if late {
				return ErrPending
			}
		}

		key, cut, err := s.pollBy(ctx, until, p)
		var no *terminal.Refused
		switch {
		case err == nil:
			p.Key.Key = key

			return s.c.keep(ctx, *p.Key)
		case ctx.Err() != nil:
			return fmt.Errorf("nobody approved the code in time: %w", ctx.Err())
		case errors.Is(err, terminal.ErrSlowDown):
			p.Interval += terminal.SlowDown
		case errors.Is(err, terminal.ErrDenied):
			return over(ErrDeclined)
		case errors.Is(err, terminal.ErrExpired):
			return over(err)
		case cut:
			// Not the account app's word, though an answer cut in its middle
			// reads as a refusal of it. The next run asks again, no sooner than
			// after any poll.
		case errors.As(err, &no) && (no.Status < 500 && no.Status != http.StatusTooManyRequests || no.Status == http.StatusNotImplemented):
			return over(accountRefusal(err))
		default:
			// Nobody has answered yet, or the account app could not be
			// reached: the code is good until it runs out.
		}
		p.Next = time.Now().Add(p.Interval)
		if err := s.c.writePending(p); err != nil {
			return err
		}
	}
}

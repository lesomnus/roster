package signin

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/lesomnus/roster/terminal"
)

// checkPinned refuses a [Config.Pinned] that pins less than it reads as: what
// is somewhere is pinned with where that is. Otherwise a server that named
// another issuer with the pinned client would be taken at its word.
func checkPinned(p terminal.Way) error {
	if p.Issuer == "" && (p.ClientId != "" || p.Audience != "" || len(p.Scopes) > 0) {
		return errors.New("signin: pinned: a client, an audience or scopes, and not the issuer they are at")
	}
	if p.Account == "" && p.App != "" {
		return errors.New("signin: pinned: an app, and not the account app its key is made at")
	}

	return nil
}

// elsewhere is [ErrElsewhere] where the server's answer is not what
// [Config.Pinned] says, for a sign-in on this road. In its words are the hosts
// and nothing else of the answer: the rest was written by whoever answered.
func (c *Client) elsewhere(w terminal.Way, road Road) error {
	p := c.c.Pinned
	if p.Issuer == "" && p.Account == "" {
		return nil
	}
	no := func(format string, vs ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrElsewhere}, vs...)...)
	}
	for _, v := range []struct {
		what           string
		road           Road
		pinned, answer string
	}{
		{"issuer", Issuer, p.Issuer, w.Issuer},
		{"account app", Key, p.Account, w.Account},
	} {
		at, want := hostOf(v.answer), hostOf(v.pinned)
		switch {
		case v.pinned == "" && v.road == road:
			// Not pinned, beside one that is: taken, a server that named both
			// would lead a person past the pinned one.
			return no("the %s at %s, and this command line knows of none", v.what, at)
		case v.pinned == "" || samePlace(v.pinned, v.answer):
		case v.answer == "":
			return no("no %s, and not the one at %s", v.what, want)
		case at == want:
			return no("another %s at %s", v.what, at)
		default:
			return no("the %s at %s, and not the one at %s", v.what, at, want)
		}
	}

	switch {
	case p.ClientId != "" && p.ClientId != w.ClientId:
		return no("another client of the issuer at %s", hostOf(w.Issuer))
	case p.Audience != "" && p.Audience != w.Audience:
		return no("another API at the issuer at %s", hostOf(w.Issuer))
	case len(p.Scopes) > 0 && !sameScopes(p.Scopes, w.Scopes):
		return no("other scopes at the issuer at %s", hostOf(w.Issuer))
	case p.App != "" && p.App != w.App:
		return no("another app at the account app at %s", hostOf(w.Account))
	}

	return nil
}

// samePlace is whether two addresses are one, a slash at the end aside.
func samePlace(a, b string) bool { return strings.TrimSuffix(a, "/") == strings.TrimSuffix(b, "/") }

func sameScopes(a, b []string) bool {
	return slices.Equal(slices.Compact(slices.Sorted(slices.Values(a))), slices.Compact(slices.Sorted(slices.Values(b))))
}

func hostOf(v string) string {
	u, err := url.Parse(v)
	if err != nil {
		return ""
	}

	return u.Host
}

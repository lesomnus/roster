package door

import (
	"fmt"
	"strings"
)

// Scope is where a key is good: what a key for the door carries as
// `ApiKey.scope`, which roster keeps and does not read. The zero value is good
// nowhere.
type Scope struct {
	hosts    []string // whole
	under    []string // each `.` and a host: every host that ends with it
	readOnly bool
}

// ParseScope reads a key's scope: words apart by ASCII whitespace, each
// `read-only`, a host, or `*.` and a host, which is every host under it and not
// that host itself. A host is written as it is compared, lowered and with no
// port: labels of `a-z`, `0-9` and `-`, joined by `.`. One label is a host,
// `localhost`; after `*.` there are two at least, so that `*.com` is not a scope.
//
// A word that is none of these refuses the whole of it. Skipped, a word that
// was meant to narrow the key would leave it wider than whoever made it said.
// An empty scope is one, and names no host.
func ParseScope(v string) (Scope, error) {
	var s Scope
	for _, w := range strings.FieldsFunc(v, func(c rune) bool { return strings.ContainsRune(" \t\n\v\f\r", c) }) {
		under, wild := strings.CutPrefix(w, "*.")
		switch {
		case w == readOnly:
			s.readOnly = true
		case !isHost(under), wild && !strings.Contains(under, "."):
			return Scope{}, fmt.Errorf("door: %q is not a word of a scope: a host, `*.` and a host, or `%s`", w, readOnly)
		case wild:
			s.under = append(s.under, "."+under)
		default:
			s.hosts = append(s.hosts, w)
		}
	}

	return s, nil
}

const readOnly = "read-only"

func isHost(v string) bool {
	for l := range strings.SplitSeq(v, ".") {
		if l == "" || strings.Trim(l, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
			return false
		}
	}

	return true
}

// Covers says whether a key of this scope is good at `host`, however it is
// written: in capitals, with a port or with its last dot.
func (s Scope) Covers(host string) bool {
	host = hostname(host)
	for _, v := range s.hosts {
		if host == v {
			return true
		}
	}
	for _, v := range s.under {
		if len(host) > len(v) && strings.HasSuffix(host, v) {
			return true
		}
	}

	return false
}

// ReadOnly says whether a key of this scope is taken with `GET`, `HEAD` and
// `OPTIONS` alone.
func (s Scope) ReadOnly() bool { return s.readOnly }

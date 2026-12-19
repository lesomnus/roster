package bearer

import (
	"testing"
	"time"
)

// Covers is the pattern rule, held to payday's.
func Covers(held, want string) bool { return covers(held, want) }

// MaxKept is how many answers are kept before refusals are let go of.
const MaxKept = maxKept

// Kept is how many tokens are kept.
func (c *Callers) Kept() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.keys)
}

// Messages are the messages as this package reads them, by the name of the one
// at roster each is.
var Messages = map[string]any{
	"payday.TokenIntrospectRequest":  introspectRequest{},
	"payday.TokenIntrospectResponse": introspectResponse{},
	"payday.Grant":                   grant{},
	"roster.HolderReachesRequest":    reachesRequest{},
	"roster.HolderReachesResponse":   reachesResponse{},
	"roster.HolderGetRequest":        getRequest{},
	"roster.HolderRef":               holderRef{},
	"roster.HolderSelect":            holderSelect{},
	"roster.TenantSelect":            tenantSelect{},
	"roster.Holder":                  holder{},
	"roster.Tenant":                  tenant{},
}

// Waiting makes roster's time to answer `d`, for the length of a test.
func Waiting(t testing.TB, d time.Duration) {
	was := wait
	wait = d
	t.Cleanup(func() { wait = was })
}

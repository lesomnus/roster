package bearer

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/lesomnus/roster/rstr/wire"
)

// ValidID reports whether v is a nonzero UUID in the canonical form returned
// by roster. Roster itself checks which holder the identifier names.
func ValidID(v string) bool {
	id, err := parseId(v)
	return err == nil && [idSize]byte(id) != [idSize]byte{} && formatId(id) == v
}

const ident = `[A-Za-z_][A-Za-z_0-9]*`

var exactPermission = regexp.MustCompile(`^/(` + ident + `\.)+` + ident + `/` + ident + `$`)

// ValidPermission accepts a concrete /package.Service/Method. A grant may
// contain patterns. The permission required by a service must be exact.
func ValidPermission(v string) bool { return exactPermission.MatchString(v) }

// Allows asks for the holder's current tenant-wide permission. An empty app
// means the calling app. To ask about another app by holder UUID, the caller
// must be allowed to list its bindings. Every check goes to roster so a
// service grant removed since the last request stops working at once.
//
// Authenticate the holder first. For a key, also check its expiry and scope
// and apply [Caller.AllowsServiceKey].
func (c *Callers) Allows(ctx context.Context, holder, app, permission string) (bool, error) {
	ok, _, err := c.AllowsUntil(ctx, holder, app, permission)
	return ok, err
}

// AllowsUntil performs the same live check as [Callers.Allows] and
// returns the holder's exclusive access deadline. Zero means no set end.
func (c *Callers) AllowsUntil(ctx context.Context, holder, app, permission string) (bool, time.Time, error) {
	if !ValidID(holder) {
		return false, time.Time{}, fmt.Errorf("%w: invalid holder", ErrRefused)
	}
	if (app != "" && !ValidID(app)) || !ValidPermission(permission) {
		return false, time.Time{}, fmt.Errorf("%w: invalid service policy", ErrUnreachable)
	}
	holds, err := c.roster.reaches(ctx, holder, app)
	if err != nil {
		return false, time.Time{}, err
	}
	ok := wire.InWindow(c.now(), holds.DateStarted, holds.DateExpired) && covered(holds.Everywhere, permission)
	return ok, holds.DateExpired, nil
}

// AllowsServiceKey checks only the key's method restriction for service
// entry. An identity-only Door key names no methods. Named actions apply
// only at the app the key was issued for. In both cases the holder also
// needs the current grant checked by [Callers.Allows].
func (c Caller) AllowsServiceKey(app, permission string) bool {
	if !c.byKey || !ValidID(c.Holder) || !ValidPermission(permission) || (app != "" && !ValidID(app)) {
		return false
	}
	return len(c.key) == 0 || app == "" && covered(c.key, permission)
}

// IdentityOnlyKey reports whether a key identifies its holder while
// granting no actions. A service with no entry permission cannot check
// a list of named actions against one.
func (c Caller) IdentityOnlyKey() bool {
	return c.byKey && !c.whole && len(c.key) == 0
}

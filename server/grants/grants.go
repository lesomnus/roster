// Package grants describes external OAuth authorizations as seen by a
// holder. The issuer owns the credentials. No token or issuer-specific
// HTTP representation crosses this boundary.
package grants

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ValidClientID applies the same limits when listing an issuer's clients
// and when acting on a selected ID. Preserve the issuer's exact spelling.
func ValidClientID(id string) bool {
	return id != "" && len(id) <= 255 && utf8.ValidString(id) &&
		strings.TrimSpace(id) == id && !strings.ContainsFunc(id, unicode.IsControl)
}

// Subject is resolved by Roster from a holder visible to the caller.
// Both IDs are canonical UUIDs, independent of any editable alias.
type Subject struct {
	Tenant string
	Holder string
}

// Grant groups a holder's authorizations for one OAuth client. A zero
// time means the issuer did not provide a reliable value.
type Grant struct {
	ClientID  string
	Name      string
	Scopes    []string
	Audiences []string
	GrantedAt time.Time
	ExpiresAt time.Time
	LastUsed  time.Time
}

type Capabilities struct {
	Issuer       string
	Partial      bool
	CanRevoke    bool
	CanRevokeAll bool
}

// GrantManager keeps listing and revocation independent of the sign-in
// flow. Revoke targets every authorization of this subject for one client.
// RevokeAll includes grants that an incomplete issuer inventory omits.
// Neither operation changes the holder's eligibility to sign in again.
type GrantManager interface {
	Capabilities() Capabilities
	List(context.Context, Subject) ([]Grant, error)
	Revoke(context.Context, Subject, string) error
	RevokeAll(context.Context, Subject) error
}

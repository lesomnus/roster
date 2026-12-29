package door

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/lesomnus/roster/bearer"
)

// Says is one thing a header tells the app behind the proxy.
type Says int

const (
	// Identifier is the holder UUID, the issuer's sub.
	Identifier Says = iota + 1
	// VerifiedEmail requires exactly one verified address under [EmailPolicy].
	VerifiedEmail
	// Alias is the current holder alias for display. It may be absent.
	Alias
)

// EmailPolicy selects the work address for a deployment or service.
// Domain is an exact lowercase domain. Subdomains need their own policy.
type EmailPolicy struct {
	Domain string `yaml:"domain"`
}

// ParseHeaders reads the same mapping at the door and at a service.
// An omitted map inherits. An explicit empty map selects no fields.
func ParseHeaders(raw map[string]string) (map[string]Says, error) {
	if raw == nil {
		return nil, nil
	}
	fields := make(map[string]Says, len(raw))
	for name, word := range raw {
		switch word {
		case "id":
			fields[name] = Identifier
		case "verified_email":
			fields[name] = VerifiedEmail
		case "alias":
			fields[name] = Alias
		default:
			return nil, fmt.Errorf("door: Headers: %s: unknown field %q, use id, verified_email or alias", name, word)
		}
	}
	return fields, nil
}

// identityHeaders is a snapshot of one complete policy. It holds no
// personal values, only which ones to request on a successful sign-in.
type identityHeaders struct {
	fields map[string]Says
	alias  bool
	domain string
}

func (h identityHeaders) needsProfile() bool { return h.alias || h.domain != "" }

func compileHeaders(fields map[string]Says, email *EmailPolicy, sessions bool) (identityHeaders, error) {
	h := identityHeaders{fields: make(map[string]Says, len(fields))}
	needsEmail := false
	for name, says := range fields {
		if !token(name) {
			return identityHeaders{}, fmt.Errorf("door: Headers: %q is not a header's name", name)
		}
		if assertionHeader(name) {
			return identityHeaders{}, fmt.Errorf("door: Headers: %s is reserved for signed assertions", AssertionHeader)
		}
		name = http.CanonicalHeaderKey(name)
		if prev, ok := h.fields[name]; ok && prev != says {
			return identityHeaders{}, fmt.Errorf("door: Headers: %s has conflicting mappings", name)
		}
		switch name {
		case "Authorization":
			return identityHeaders{}, errors.New("door: Headers: Authorization is a credential's, and says nothing of the person")
		case "X-Auth-Request-User":
			if says != Identifier {
				return identityHeaders{}, errors.New("door: Headers: X-Auth-Request-User must carry id")
			}
		case "X-Auth-Request-Email":
			if says == Alias {
				return identityHeaders{}, errors.New("door: Headers: X-Auth-Request-Email cannot carry an alias")
			}
		}
		switch says {
		case Identifier:
		case Alias:
			h.alias = true
		case VerifiedEmail:
			needsEmail = true
		default:
			return identityHeaders{}, fmt.Errorf("door: Headers: %s says nothing the door knows (%d)", name, says)
		}
		h.fields[name] = says
	}
	switch {
	case needsEmail && email == nil:
		return identityHeaders{}, errors.New("door: Email: verified_email requires an explicit domain")
	case !needsEmail && email != nil:
		return identityHeaders{}, errors.New("door: Email: an email policy requires a verified_email header here")
	case needsEmail:
		if !bearer.ValidEmailDomain(email.Domain) {
			return identityHeaders{}, errors.New("door: Email.Domain: expected an exact lowercase address domain")
		}
		h.domain = email.Domain
	}
	if sessions || h.needsProfile() {
		for _, name := range []string{"Cookie", "Set-Cookie"} {
			if _, ok := h.fields[name]; ok {
				return identityHeaders{}, fmt.Errorf("door: Headers: %s is reserved for browser sessions", name)
			}
		}
	}
	return h, nil
}

func serviceHeadersFor(s Service) (identityHeaders, error) {
	fields, err := ParseHeaders(s.Headers)
	var h identityHeaders
	if err == nil {
		h, err = compileHeaders(fields, s.Email, true)
	}
	if err != nil {
		return identityHeaders{}, fmt.Errorf("door: Services: %s: %s", s.ID, strings.TrimPrefix(err.Error(), "door: "))
	}
	return h, nil
}

func (h identityHeaders) write(out http.Header, id string, profile bearer.Profile) {
	for name, field := range h.fields {
		switch field {
		case Identifier:
			out.Set(name, id)
		case VerifiedEmail:
			out.Set(name, profile.Email)
		case Alias:
			if profile.Alias == "" {
				out.Del(name)
			} else {
				out.Set(name, profile.Alias)
			}
		}
	}
}

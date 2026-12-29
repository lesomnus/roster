package bearer

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"regexp"
	"strings"
)

// Profile contains the personal fields requested for one authenticated
// holder. Neither field is a stable identifier.
type Profile struct {
	Alias string
	Email string
}

// ValidEmailDomain accepts a single DNS name in the spelling roster stores.
// Like roster it permits single labels and ASCII A-labels, and rejects IPs.
func ValidEmailDomain(domain string) bool {
	if len(domain) == 0 || len(domain) > 253 {
		return false
	}
	if _, err := netip.ParseAddr(domain); err == nil {
		return false
	}
	for _, label := range strings.Split(domain, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// Profile reads a fresh profile as the app in its configured tenant. Check
// the holder's access first and pass the authenticated tenant UUID if known.
// A missing alias is optional. A domain requires exactly one matching
// verified address. This read requires HolderService/Get, and when a domain
// is supplied, EmailService/List. No profile is kept between calls.
func (c *Callers) Profile(ctx context.Context, holder, tenant string, wantAlias bool, emailDomain string) (Profile, error) {
	if !ValidID(holder) || tenant != "" && !ValidID(tenant) {
		return Profile{}, ErrRefused
	}
	if emailDomain != "" && !ValidEmailDomain(emailDomain) {
		return Profile{}, ErrUnreachable
	}

	// One deadline includes every page. Upstream responses can include
	// personal details, including in error text. Expose only the outcome.
	within, cancel := context.WithTimeout(ctx, c.roster.wait)
	defer cancel()
	id, _ := parseId(holder)
	v, err := c.roster.account(within, id, wantAlias)
	if err != nil {
		return Profile{}, profileError(ctx, err)
	}
	st := v.standing()
	if !bytes.Equal(v.Id, id) || !ValidID(st.tenant) {
		return Profile{}, ErrUnreachable
	}
	if tenant != "" && tenant != st.tenant || !st.active(c.now()) {
		return Profile{}, ErrRefused
	}
	var out Profile
	if wantAlias && v.Alias != "" {
		if len(v.Alias) > 63 || !profileAlias.MatchString(v.Alias) {
			return Profile{}, ErrUnreachable
		}
		out.Alias = v.Alias
	}
	if emailDomain != "" {
		out.Email, err = c.roster.emailAt(within, id, v.Tenant.Id, emailDomain)
		if err != nil {
			return Profile{}, profileError(ctx, err)
		}
	}
	if within.Err() != nil {
		return Profile{}, profileError(ctx, within.Err())
	}
	if !st.active(c.now()) {
		return Profile{}, ErrRefused
	}
	return out, nil
}

func profileError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, ErrRefused) {
		return ErrRefused
	}
	return ErrUnreachable
}

// Match roster's canonical aliases and the plain, folded mailboxes it stores.
// Never put a display name or a second address in a forwarded header.
var profileAlias = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

func mailboxDomain(address string) string {
	local, domain, _ := strings.Cut(address, "@")
	if len(address) > 254 || len(local) > 64 || !ValidEmailDomain(domain) {
		return ""
	}
	for _, part := range strings.Split(local, ".") {
		if part == "" {
			return ""
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-/=?^_`{|}~", c)) {
				return ""
			}
		}
	}
	return domain
}

func (r roster) emailAt(ctx context.Context, id, tenant []byte, domain string) (string, error) {
	req := emailListRequest{
		Filters: []emailFilter{{Holder: holderRef{Id: id}}},
		Size:    100,
		// Selecting holder with an empty mask asks for its identifier.
		Select: emailSelect{Address: true, DateVerified: true, DateErased: true, TenantId: true},
	}
	var found string
	seen := map[string]bool{}
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		page, err := call[*emailListResponse](ctx, r, listEmails, req)
		if err != nil {
			return "", err
		}
		if page == nil || len(page.Items) > int(req.Size) {
			return "", ErrUnreachable
		}
		for _, row := range page.Items {
			// Never use a partial answer from a server that did not read
			// the holder filter, even for rows we would otherwise skip.
			if !bytes.Equal(row.Holder.Id, id) || !bytes.Equal(row.TenantId, tenant) {
				return "", ErrUnreachable
			}
			if !row.DateErased.IsZero() {
				continue
			}
			got := mailboxDomain(row.Address)
			if got == "" {
				return "", ErrUnreachable
			}
			if !row.DateVerified.IsZero() && got == domain {
				if found != "" {
					return "", ErrRefused
				}
				found = row.Address
			}
		}
		if page.Next == "" {
			break
		}
		if len(page.Items) == 0 || seen[page.Next] {
			return "", ErrUnreachable
		}
		seen[page.Next] = true
		req.After = page.Next
	}
	if found == "" {
		return "", ErrRefused
	}
	return found, nil
}

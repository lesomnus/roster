package bearer

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lesomnus/roster/rstr/wire"
)

const (
	appAccount      = "/roster.MeService/Get"
	listMemberships = "/roster.GroupMembershipService/List"
	listExposures   = "/roster.GroupExposureService/List"
	listIdentities  = "/roster.IdentityService/List"
	claimPageSize   = 100
	// A GroupExposure list in roster accepts at most 32 filters.
	exposureFilters = 32
)

// ValidGroupClient accepts exactly one client identifier as GroupExposure does.
// Identifiers are compared byte for byte, including case.
func ValidGroupClient(v string) bool {
	return v != "" && len(v) <= 255 && utf8.ValidString(v) && !strings.ContainsFunc(v, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

// ValidIdentityProvider accepts a canonical provider alias.
func ValidIdentityProvider(v string) bool {
	return len(v) <= 63 && profileAlias.MatchString(v)
}

// AssertionClaims reads the current groups shown to groupClient and the
// accounts linked at the requested providers. Authenticate and authorize
// the holder first. A nil list means the field was not requested. A requested
// field is empty only after all applicable reads have succeeded. No answers
// are cached, and a failure returns neither list.
func (c *Callers) AssertionClaims(ctx context.Context, holder, tenant, groupClient string, identityProviders []string) (groups, identities []string, err error) {
	if groupClient == "" && len(identityProviders) == 0 {
		return nil, nil, nil
	}
	if !ValidID(holder) || !ValidID(tenant) {
		return nil, nil, ErrRefused
	}
	if groupClient != "" && !ValidGroupClient(groupClient) {
		return nil, nil, ErrUnreachable
	}
	providers := make(map[string]bool, len(identityProviders))
	for _, provider := range identityProviders {
		if !ValidIdentityProvider(provider) || providers[provider] {
			return nil, nil, ErrUnreachable
		}
		providers[provider] = true
	}

	within, cancel := context.WithTimeout(ctx, c.roster.wait)
	defer cancel()
	id, _ := parseId(holder)
	v, err := c.roster.account(within, id, false)
	if err != nil {
		return nil, nil, profileError(ctx, err)
	}
	st := v.standing()
	if !bytes.Equal(v.Id, id) || !ValidID(st.tenant) {
		return nil, nil, ErrUnreachable
	}
	if st.tenant != tenant || !st.active(c.now()) {
		return nil, nil, ErrRefused
	}

	required := []string{get}
	if groupClient != "" {
		required = append(required, listMemberships, listExposures)
	}
	if len(providers) != 0 {
		required = append(required, listIdentities)
	}
	if err := c.assertionGrants(within, v.Tenant.Id, required); err != nil {
		return nil, nil, profileError(ctx, ErrUnreachable)
	}
	if groupClient != "" {
		groups, err = c.roster.groupsFor(within, id, v.Tenant.Id, groupClient)
		if err != nil {
			return nil, nil, profileError(ctx, ErrUnreachable)
		}
	}
	if len(providers) != 0 {
		identities, err = c.roster.linkedAccounts(within, id, v.Tenant.Id, providers)
		if err != nil {
			return nil, nil, profileError(ctx, ErrUnreachable)
		}
	}
	if err := within.Err(); err != nil {
		return nil, nil, profileError(ctx, err)
	}
	if !st.active(c.now()) {
		return nil, nil, ErrRefused
	}
	return groups, identities, nil
}

// A successful List may be limited to an app's own rows. Check the app's
// effective grants, including its credential restrictions, before interpreting
// an empty page as an empty claim. When the holder also has site or app grants,
// Me's union alone cannot establish which methods are tenant-wide. Checking
// those via Reaches at roster additionally requires BindingService/List.
func (c *Callers) assertionGrants(ctx context.Context, tenant []byte, required []string) error {
	me, err := call[appGrants](ctx, c.roster, appAccount, struct{}{})
	if err != nil || !ValidID(formatId(me.Id)) || !bytes.Equal(tenant, me.Tenant) || !me.EverySite {
		return ErrUnreachable
	}
	for _, method := range required {
		if !covered(me.Methods, method) {
			return ErrUnreachable
		}
	}
	// Only GroupMembership/List among these reads may be held for an
	// individual app. In particular, the app-administrator grant that an
	// installation may already have cannot read identities.
	if len(me.Sites) == 0 && (len(me.Apps) == 0 || !slices.Contains(required, listMemberships)) {
		return nil
	}
	wide, err := call[reachesResponse](ctx, c.roster, reaches, reachesRequest{Ref: holderRef{Id: me.Id}, Roster: true})
	if err != nil || !wire.InWindow(c.now(), wide.DateStarted, wide.DateExpired) {
		return ErrUnreachable
	}
	for _, method := range required {
		if !covered(wide.Everywhere, method) {
			return ErrUnreachable
		}
	}
	return nil
}

// Follow every cursor within the original deadline. A partial list never
// authorizes an assertion, including when a later page cannot be fetched.
func claimPages(ctx context.Context, read func(after string) (count int, next string, err error)) error {
	seen := map[string]bool{}
	after := ""
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		count, next, err := read(after)
		if err != nil {
			return err
		}
		if count > claimPageSize || next != "" && (count == 0 || seen[next]) {
			return ErrUnreachable
		}
		if next == "" {
			return nil
		}
		seen[next] = true
		after = next
	}
}

func (r roster) groupsFor(ctx context.Context, id, tenant []byte, client string) ([]string, error) {
	req := membershipListRequest{
		Filters: []membershipFilter{{Holder: holderRef{Id: id}}},
		Size:    claimPageSize,
		Select:  membershipSelect{DateErased: true},
	}
	groups := []string{}
	err := claimPages(ctx, func(after string) (int, string, error) {
		req.After = after
		page, err := call[*membershipListResponse](ctx, r, listMemberships, req)
		if err != nil || page == nil || len(page.Items) > claimPageSize {
			return 0, "", ErrUnreachable
		}
		var ids [][]byte
		for _, row := range page.Items {
			if !bytes.Equal(row.Holder.Id, id) || !ValidID(formatId(row.Group.Id)) {
				return 0, "", ErrUnreachable
			}
			if row.DateErased.IsZero() {
				ids = append(ids, row.Group.Id)
			}
		}
		for batch := range slices.Chunk(ids, exposureFilters) {
			shown, err := r.shownTo(ctx, tenant, batch, client)
			if err != nil {
				return 0, "", err
			}
			groups = append(groups, shown...)
		}
		return len(page.Items), page.Next, nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(groups)
	return slices.Compact(groups), nil
}

// Read only exposures for this client and these membership IDs. The nested
// selection checks the current group, its tenant and its alias together.
func (r roster) shownTo(ctx context.Context, tenant []byte, ids [][]byte, client string) ([]string, error) {
	req := exposureListRequest{
		Size: claimPageSize,
		Select: exposureSelect{
			Group:  groupSelect{Tenant: tenantSelect{DateClosed: true}, Alias: true, DateErased: true},
			Client: true, DateErased: true,
		},
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[string(id)] = true
		key := carried{Group: groupRef{Id: id}, Client: client}
		req.Filters = append(req.Filters, exposureFilter{Ref: exposureRef{Carried: key}})
	}
	var names []string
	err := claimPages(ctx, func(after string) (int, string, error) {
		req.After = after
		page, err := call[*exposureListResponse](ctx, r, listExposures, req)
		if err != nil || page == nil {
			return 0, "", ErrUnreachable
		}
		for _, row := range page.Items {
			g := row.Group
			if !want[string(g.Id)] || row.Client != client || !bytes.Equal(tenant, g.Tenant.Id) || !g.Tenant.DateClosed.IsZero() {
				return 0, "", ErrUnreachable
			}
			if !row.DateErased.IsZero() || !g.DateErased.IsZero() {
				continue
			}
			if len(g.Alias) > 63 || !profileAlias.MatchString(g.Alias) {
				return 0, "", ErrUnreachable
			}
			delete(want, string(g.Id))
			names = append(names, g.Alias)
		}
		return len(page.Items), page.Next, nil
	})
	return names, err
}

func (r roster) linkedAccounts(ctx context.Context, id, tenant []byte, providers map[string]bool) ([]string, error) {
	req := identityListRequest{
		Filters: []identityFilter{{Holder: holderRef{Id: id}}},
		Size:    claimPageSize,
		Select:  identitySelect{TenantId: true, Provider: true, Subject: true, DateErased: true},
	}
	accounts := []string{}
	err := claimPages(ctx, func(after string) (int, string, error) {
		req.After = after
		page, err := call[*identityListResponse](ctx, r, listIdentities, req)
		if err != nil || page == nil {
			return 0, "", ErrUnreachable
		}
		for _, row := range page.Items {
			if !bytes.Equal(row.Holder.Id, id) || !bytes.Equal(row.TenantId, tenant) {
				return 0, "", ErrUnreachable
			}
			if !row.DateErased.IsZero() {
				continue
			}
			if !ValidIdentityProvider(row.Provider) {
				return 0, "", ErrUnreachable
			}
			if !providers[row.Provider] {
				continue
			}
			// Preserve the opaque subject, including any further colons, in
			// the exact account form accepted by the downstream policy.
			account := row.Provider + ":" + row.Subject
			if row.Subject == "" || len(account) > 256 || strings.Contains(row.Subject, "@") ||
				strings.ContainsFunc(row.Subject, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) {
				return 0, "", ErrUnreachable
			}
			accounts = append(accounts, account)
		}
		return len(page.Items), page.Next, nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(accounts)
	return slices.Compact(accounts), nil
}

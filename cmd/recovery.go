package cmd

import (
	"context"
	"slices"
	"time"
	"uuid"

	"github.com/protobuf-orm/ent/dialect"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/connection"
	"github.com/lesomnus/roster/internal/ent/credential"
	"github.com/lesomnus/roster/internal/ent/group"
	"github.com/lesomnus/roster/internal/ent/groupmembership"
	"github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/ent/identity"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/vouch"
)

// Recovery reads the same bindings as [Administered], then checks how each
// person could sign in. Every read uses the transaction that holds the tenant.
// It cannot depend on which rows a directory's key can see.
func Recovery(db *ent.Client) core.Recovery {
	return func(ctx context.Context, tx dialect.Driver, tenant, target pdid.Id) (map[pdid.Id]core.RecoveryAdmin, error) {
		c := db
		if tx != nil {
			c = ent.NewClient(ent.Driver(tx))
		}

		now := time.Now()
		admins, err := currentAdmins(ctx, c, tenant, now)
		if err != nil || len(admins) == 0 {
			return admins, err
		}
		if _, ok := admins[target]; !target.IsZero() && !ok {
			return nil, nil
		}

		s, err := pd.NewSink(c)
		if err != nil {
			return nil, err
		}
		t, err := s.Tenant().Get(ctx, app.TenantGetById(tenant.Bytes()))
		if err != nil {
			return nil, err
		}
		if t.HasDateClosed() || t.HasDateDestroyed() {
			return map[pdid.Id]core.RecoveryAdmin{}, nil
		}
		cs, err := c.Connection.Query().
			Where(connection.TenantIdEQ(tenant.Uuid()), connection.DateErasedIsNil()).
			Select(connection.FieldName, connection.FieldProvisions, connection.FieldIssuer).
			All(ctx)
		if err != nil {
			return nil, err
		}

		doors := make(map[string]*ent.Connection, len(cs))
		var directory string
		for _, v := range cs {
			doors[v.Name] = v
			if v.Provisions {
				directory = v.Issuer
			}
		}

		ids := make([]uuid.UUID, 0, len(admins))
		for id := range admins {
			ids = append(ids, id.Uuid())
		}
		// A group can carry the role to more people than a query can
		// name at once. Fetch only the columns that say what is usable.
		for page := range slices.Chunk(ids, 500) {
			links, err := c.Identity.Query().
				Where(identity.TenantIdEQ(tenant.Uuid()), identity.HolderIdIn(page...), identity.DateErasedIsNil()).
				Select(identity.FieldHolderId, identity.FieldProvider).
				All(ctx)
			if err != nil {
				return nil, err
			}
			providers := map[uuid.UUID][]*ent.Connection{}
			for _, v := range links {
				if door := doors[v.Provider]; door != nil {
					providers[v.HolderId] = append(providers[v.HolderId], door)
				}
			}

			passwords, err := recoveryPasswords(ctx, c, t, page, now)
			if err != nil {
				return nil, err
			}
			for _, id := range page {
				who := pdid.Id(id)
				route, err := vouch.Routed(ctx, s, t, who.Bytes())
				if err != nil {
					return nil, err
				}
				a := admins[who]
				a.Independent = passwords[id] && !route.Holds()
				for _, door := range providers[id] {
					a.Managed = a.Managed || door.Provisions
					// Vouch.Accept can hand a person into the user console
					// only where their tenant has named its front door.
					if t.GetConfig().GetFrontDoor() == "" || !route.Through(door.Name) {
						continue
					}
					a.SignIn = true
					if !door.Provisions && core.IndependentIssuer(door.Issuer, directory) {
						a.Independent = true
					}
				}
				a.SignIn = a.SignIn || a.Independent
				a.Eligible = a.Independent && !a.Scheduled
				admins[who] = a
			}
		}

		return admins, nil
	}
}

func currentAdmins(ctx context.Context, c *ent.Client, tenant pdid.Id, now time.Time) (map[pdid.Id]core.RecoveryAdmin, error) {
	out := map[pdid.Id]core.RecoveryAdmin{}
	across, err := administering(ctx, c, tenant, core.EveryMethod)
	if err != nil || len(across) == 0 {
		return out, err
	}

	add := func(q *ent.HolderQuery, direct bool) error {
		people, err := q.Where(
			holder.TenantIdEQ(tenant.Uuid()), holder.DateErasedIsNil(), holder.DateDisabledIsNil(),
			holder.Or(holder.DateStartedIsNil(), holder.DateStartedLTE(now)),
			holder.Or(holder.DateExpiredIsNil(), holder.DateExpiredGT(now)),
		).Select(holder.FieldId, holder.FieldAlias, holder.FieldLabels, holder.FieldDateExpired).All(ctx)
		if err != nil {
			return err
		}
		for _, h := range people {
			if (app.Holder_builder{Labels: h.Labels}).Build().NoPerson() {
				continue
			}
			who := pdid.Id(h.Id)
			out[who] = core.RecoveryAdmin{
				Alias: h.Alias, Direct: direct || out[who].Direct, Scheduled: h.DateExpired != nil,
			}
		}

		return nil
	}
	if err := add(c.Binding.Query().Where(across...).QueryHolder(), true); err != nil {
		return nil, err
	}

	gs, err := c.Binding.Query().Where(across...).QueryGroup().
		Where(group.TenantIdEQ(tenant.Uuid()), group.DateErasedIsNil()).Ids(ctx)
	if err != nil {
		return nil, err
	}
	for ids := range slices.Chunk(gs, 500) {
		members := c.GroupMembership.Query().Where(groupmembership.GroupIdIn(ids...), groupmembership.DateErasedIsNil())
		if err := add(members.QueryHolder(), false); err != nil {
			return nil, err
		}
	}

	return out, nil
}

// A password must be offered and unlocked. Where a second factor is
// enrolled, it must be possible to finish on the user console itself. Its
// second form takes an authenticator app or a recovery code. A security key
// needs the origin where it was registered (ts/lib/second.tsx). Where there
// is no factor yet the user console offers setup if the tenant requires it.
// No verifier, seed or code is needed to answer this.
func recoveryPasswords(ctx context.Context, c *ent.Client, t *app.Tenant, ids []uuid.UUID, now time.Time) (map[uuid.UUID]bool, error) {
	if !vouch.Offers(t, vouch.KindPassword) {
		return nil, nil
	}
	rows, err := c.Credential.Query().
		Where(credential.HolderIdIn(ids...), credential.DateErasedIsNil()).
		Select(credential.FieldHolderId, credential.FieldKind, credential.FieldLastStep, credential.FieldDateUnlocked).
		All(ctx)
	if err != nil {
		return nil, err
	}
	password := map[uuid.UUID]bool{}
	enrolled := map[uuid.UUID]bool{}
	available := map[uuid.UUID]bool{}
	for _, v := range rows {
		open := v.DateUnlocked == nil || !v.DateUnlocked.After(now)
		switch {
		case v.Kind == vouch.KindPassword:
			password[v.HolderId] = open
		case vouch.OwnFactor(v.Kind, v.LastStep):
			enrolled[v.HolderId] = true
			if v.Kind == vouch.KindTotp && open {
				available[v.HolderId] = true
			}
		case v.Kind == vouch.KindRecovery && vouch.RecoveryCodesOn(t) && open:
			available[v.HolderId] = true
		}
	}
	for id := range enrolled {
		if !available[id] {
			delete(password, id)
		}
	}

	return password, nil
}

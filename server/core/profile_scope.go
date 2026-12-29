package core

import (
	"context"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/ent/predicate"
	"github.com/lesomnus/roster/internal/ent/profileprovider"
	"github.com/lesomnus/roster/internal/ent/profilesource"
	"github.com/lesomnus/roster/server/bare"
)

// ProfileScope keeps personal definitions and source rows out of ordinary
// reads, including nested selects. It is applied alongside the tenant wall.
// Resolution narrows an internal read to a holder already read through that
// wall. Only cleanup of a shared definition needs all affected holders.
func ProfileScope() bare.Scope { return profileScope{} }

type profileScope struct{ bare.Unscoped }
type profileReadKey struct{}
type profileRead struct {
	holder  pdid.Id
	cleanup bool
}

func (profileScope) ProfileProviderScope(ctx context.Context) (predicate.ProfileProvider, error) {
	p, _ := ctx.Value(profileReadKey{}).(profileRead)
	if p.cleanup || deployment(ctx) {
		return nil, nil
	}
	shared := profileprovider.OwnerIdIsNil()
	if p.holder != pdid.Nil {
		return profileprovider.Or(shared, profileprovider.OwnerIdEQ(p.holder.Uuid())), nil
	}
	return shared, nil
}

func (profileScope) ProfileSourceScope(ctx context.Context) (predicate.ProfileSource, error) {
	p, _ := ctx.Value(profileReadKey{}).(profileRead)
	if p.cleanup || deployment(ctx) {
		return nil, nil
	}
	if p.holder != pdid.Nil {
		return profilesource.HolderIdEQ(p.holder.Uuid()), nil
	}
	return profilesource.IdIn(), nil
}

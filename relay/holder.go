package relay

import (
	"context"

	rstr "github.com/lesomnus/roster/rstr"
)

// Holders is `roster.HolderService` for the person signed in: who they are
// (`Get`) and their picture (`Portrait`). Every other method is `Unimplemented`.
//
// The row answered is what `person` reads and nothing else, whatever was
// selected: `id`, `tenant.id`, `alias`, `name`, `profile.title` and
// `profile.department`. Its `name` is what they are called (the package's
// § *What `name` is*).
func (r *Relay) Holders() rstr.HolderServiceServer {
	return &holders{r: r, holders: rstr.NewHolderServiceClient(r.conn)}
}

type holders struct {
	rstr.UnimplementedHolderServiceServer

	r       *Relay
	holders rstr.HolderServiceClient
}

// Get is who the person is, as `person` answers it: kept for `person.Kept`, so a
// page that asks again within it is no second read at roster and no second row
// of its access record, and a name may be that old. `name` is **what they are
// called** -- their display name, and where that is blank the name they were
// added with -- and not the name they were added with, which roster's own row
// says there. The request's select is not read.
//
// `person`'s errors are the answer as they are: `NotFound` for nobody, and
// `Unavailable` for a roster that cannot be asked, which is in the app's log.
func (s *holders) Get(ctx context.Context, req *rstr.HolderGetRequest) (*rstr.Holder, error) {
	holder, _, err := s.r.person(ctx)
	if err != nil {
		return nil, err
	}
	if err := themselves(holder, req.GetRef(), "ref: this is whoever is signed in"); err != nil {
		return nil, err
	}

	p, err := s.r.people.Of(ctx, holder)
	if err != nil {
		return nil, err
	}
	v := rstr.Holder_builder{
		Id:      p.Id.Bytes(),
		Alias:   p.Alias,
		Name:    p.Name,
		Profile: rstr.Profile_builder{Title: p.Title, Department: p.Department}.Build(),
	}.Build()
	if !p.Tenant.IsZero() {
		v.SetTenant(rstr.Tenant_builder{Id: p.Tenant.Bytes()}.Build())
	}

	return v, nil
}

// Portrait is the person's picture, at the size asked for. Somebody with none is
// roster's `NotFound`. Nothing is kept: each call asks roster.
func (s *holders) Portrait(ctx context.Context, req *rstr.HolderPortraitRequest) (*rstr.HolderPortraitResponse, error) {
	holder, _, err := s.r.person(ctx)
	if err != nil {
		return nil, err
	}
	if err := themselves(holder, req.GetRef(), "ref: this is the picture of whoever is signed in"); err != nil {
		return nil, err
	}

	return ask(ctx, s.r, s.holders.Portrait, rstr.HolderPortraitRequest_builder{
		Ref:  rstr.HolderRef_builder{Id: holder.Bytes()}.Build(),
		Size: req.GetSize(),
	}.Build())
}

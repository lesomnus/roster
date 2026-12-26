package relay

import (
	"context"
	"errors"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/person"
	rstr "github.com/lesomnus/roster/rstr"
)

// Holders is `roster.HolderService` for the person signed in: who they are
// (`Get`) and their picture (`Portrait`). Every other method is `Unimplemented`.
//
// The row answered is what `person` reads and nothing else, whatever was
// selected, seven fields: `id`, `tenant.id`, `alias`, `name`, `profile.title`,
// `profile.department` and `portrait.variants`. Its `name` is what they are
// called (the package's § *What `name` is*).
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
// `portrait` says whether there is a picture, so that a page need not ask
// `Portrait` to find out: its `variants`, each file by its digest with its size
// and its sides, none where there is no picture, and never its `original` or its
// `crop`, which are for whoever edits it. It is always set, for roster's own
// reason (`Holder.portrait`): a page's store reads a field absent from an answer
// as one that was not selected. It may be as old as the name: for that long
// somebody who has just put a picture up is drawn with none, and somebody who
// has just taken theirs away is asked for and answered `NotFound`.
//
// `person`'s errors are the answer as they are: `NotFound` for nobody, and
// `Unavailable` for a roster that cannot be asked, which is in the app's log. So
// is nobody, here and each time: roster does not say whether the app may not
// read people or there is no such person, and this is about somebody the app has
// signed in.
func (s *holders) Get(ctx context.Context, req *rstr.HolderGetRequest) (*rstr.Holder, error) {
	holder, _, err := s.r.person(ctx)
	if err != nil {
		return nil, err
	}
	if err := themselves(holder, req.GetRef(), "ref: this is whoever is signed in"); err != nil {
		return nil, err
	}

	p, err := s.r.people.Of(ctx, holder)
	if errors.Is(err, person.ErrNoPerson) {
		log.From(ctx).WarnContext(ctx, "roster answers that the person signed in is nobody: they were erased since they signed in, or this app does not hold HolderService/Get across their tenant (relay.HoldersMethods)")
	}
	if err != nil {
		return nil, err
	}
	variants := make([]*pdpb.Image, 0, len(p.Portrait))
	for _, f := range p.Portrait {
		variants = append(variants, pdpb.Image_builder{
			File:  pdpb.Asset_builder{Ref: pdpb.Asset_Ref_builder{Digest: f.Digest, Size: f.Size}.Build()}.Build(),
			Width: f.Width, Height: f.Height,
		}.Build())
	}
	v := rstr.Holder_builder{
		Id:       p.Id.Bytes(),
		Alias:    p.Alias,
		Name:     p.Name,
		Profile:  rstr.Profile_builder{Title: p.Title, Department: p.Department}.Build(),
		Portrait: pdpb.EditableImage_builder{Variants: variants}.Build(),
	}.Build()
	if !p.Tenant.IsZero() {
		v.SetTenant(rstr.Tenant_builder{Id: p.Tenant.Bytes()}.Build())
	}

	return v, nil
}

// Portrait is the person's picture, at the size asked for. Somebody with none is
// roster's `NotFound`, and a page that reads `portrait` off [holders.Get]'s
// answer first asks only where there is one. Nothing is kept: each call asks
// roster.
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

package core

import (
	"bytes"
	"context"
	"strings"

	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/protobuf/types/known/emptypb"

	app "github.com/lesomnus/roster/rstr"
)

// Re-read the holder and the tenant policy after taking both locks. A
// choice and a provider removal must see one another's committed work.
func (s coreProfileProvider) editMine(ctx context.Context, fn func(context.Context, app.Server, *app.Holder) error) error {
	h, err := profileOwner(ctx, s.Next())
	if err != nil {
		return err
	}
	id, err := pdid.From(h.GetId())
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, profileReadKey{}, profileRead{holder: id})
	return s.only(ctx, h.GetId(), func(next app.Server, tx dialect.Driver) error {
		return s.locked(ctx, tx, next, h.GetTenant().GetId(), func(next app.Server, _ dialect.Driver) error {
			current, err := profileOwner(ctx, next)
			if err != nil {
				return err
			}
			return fn(ctx, next, current)
		})
	})
}

func selectProfile(ctx context.Context, next app.Server, h *app.Holder, choice string) error {
	if h.GetProfileProvider() == choice {
		return nil
	}
	_, err := versioned(next.Holder().Patch(ctx, app.HolderPatchRequest_builder{
		Ref: h.Ref(), ProfileProvider: z.Ptr(choice), DateUpdated: h.GetDateUpdated(),
	}.Build()))
	return err
}

func (s coreProfileProvider) Choose(ctx context.Context, req *app.ProfileProviderChooseRequest) (*emptypb.Empty, error) {
	err := s.editMine(ctx, func(ctx context.Context, next app.Server, h *app.Holder) error {
		c, err := catalogFor(ctx, next, h.GetTenant(), h.GetId())
		if err != nil {
			return err
		}
		if err := c.ValidateChoice(h, req.GetProvider()); err != nil {
			return pderr.Invalidf("provider", "%s", err)
		}
		return selectProfile(ctx, next, h, req.GetProvider())
	})
	if err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

func (s coreProfileProvider) SaveMine(ctx context.Context, req *app.ProfileProviderSaveMineRequest) (*app.ProfileProvider, error) {
	if strings.TrimSpace(req.GetName()) == "" {
		return nil, pderr.Invalidf("name", "a personal profile needs a name")
	}
	if !req.HasSpec() {
		return nil, pderr.Invalidf("spec", "a personal profile needs a definition")
	}
	if (len(req.GetId()) > 0) != req.HasDateUpdated() {
		return nil, pderr.Invalidf("date_updated", "supply the existing version only when updating a personal provider")
	}
	var out *app.ProfileProvider
	err := s.editMine(ctx, func(ctx context.Context, next app.Server, h *app.Holder) error {
		var err error
		if len(req.GetId()) == 0 {
			out, err = s.createDefinition(ctx, next, h.GetTenant(), h, app.ProfileProviderAddRequest_builder{
				Owner: h.Ref(), Name: req.GetName(), Spec: req.GetSpec(),
			}.Build())
		} else {
			out, err = versioned(s.changeDefinition(ctx, next, h.GetTenant(), h, app.ProfileProviderPatchRequest_builder{
				Ref: app.ProfileProviderById(req.GetId()), Name: z.Ptr(req.GetName()), Spec: req.GetSpec(), DateUpdated: req.GetDateUpdated(),
			}.Build()))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s coreProfileProvider) EraseMine(ctx context.Context, req *app.ProfileProviderEraseMineRequest) (*emptypb.Empty, error) {
	id, err := sentId(req.GetId())
	if err != nil {
		return nil, err
	}
	err = s.editMine(ctx, func(ctx context.Context, next app.Server, h *app.Holder) error {
		p, err := next.ProfileProvider().Get(ctx, app.ProfileProviderGetById(id.Bytes()))
		if err != nil {
			return err
		}
		if !bytes.Equal(p.GetOwner().GetId(), h.GetId()) || !bytes.Equal(p.GetTenant().GetId(), h.GetTenant().GetId()) {
			return noProvider
		}
		if h.GetProfileProvider() == id.String() {
			if err := selectProfile(ctx, next, h, ""); err != nil {
				return err
			}
		}
		_, err = removeDefinition(ctx, next, h.GetTenant(), p)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

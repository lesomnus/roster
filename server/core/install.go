package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/quote"
)

// An app the deployment declares, put into a tenant or brought up there, over
// the wire (#706).
//
// `roster app install --file` was a command at the box. An app that ships a
// release calling one more method had an operator run it for every tenant,
// and a portal that offers a second app to a workspace that is already there
// had nobody to ask. So `Install` is that command as the deployment's verb
// (`tenant_svc.ext.proto` says who may call it), from the documents the
// deployment names under `apps` and from nothing a caller sends: the caller
// names an app and the people who administer it, and never a method.
//
// # A key does not put back what a tenant took away
//
// The command puts back a nomination, a binding and a role of the app's that
// are gone: that is how an operator puts an app back after a tenant ended it.
// An app that brings itself up at its own start, through a key, would do that
// to every tenant that ended it, at every start. So the function that installs
// is told whether this caller mends ([Core.mends]), and of an app that was
// installed there -- its holder records a release of 1 or more; 0 is an
// install begun and stopped before its nomination, which a key's run finishes
// -- a key is refused where the nomination is gone, and leaves a binding or a
// role of the app's that is gone as the tenant has it, and says so.

// Install puts an app this deployment declares into a tenant, or brings it up
// there; see `tenant_svc.ext.proto`.
//
// # Who may, and whose work it is
//
// The deployment ([Core.deployment]), asked first, before anything is read;
// refused on the control plane. Then the tenant and the people named are read
// as the caller, and every row is written as the deployment's own work
// ([AsTheDeployment]) through the server [Rules.Installing] rebinds, with the
// caller kept for the trail. There is no row the caller writes, so a hook is
// asked about none of it: the holder's record of a release is a label no port
// may write, and what the rest says is the deployment's own document.
//
// # One transaction
//
// As `Provision`'s: a refusal anywhere leaves nothing, but for the app's
// holder at the control plane, another database, which an install makes where
// there is none and which the next install uses.
func (s coreTenant) Install(ctx context.Context, req *app.TenantInstallRequest) (*app.TenantInstallResponse, error) {
	if s.prefix != keys.PrefixTenant {
		return nil, status.Error(codes.FailedPrecondition,
			"the control plane's tenant is this deployment, and an app is installed in a tenant of the data plane")
	}
	if !s.deployment(ctx) {
		return nil, status.Error(codes.PermissionDenied,
			"TenantService/Install is the deployment's: a key of its own as itself, an operator at its admin port or a command at the box. "+
				"Somebody of a tenant, and a key narrowed to one, does not install apps, whatever their role names")
	}

	if req.GetApp() == "" {
		return nil, pderr.Invalidf("app", "which app: the name its document declares")
	}
	if req.GetRef() == nil {
		return nil, pderr.Invalidf("ref", "which tenant to install it in")
	}
	if s.rules.Installing == nil {
		return nil, status.Error(codes.Unimplemented, "this server reads no app's document, so it installs none")
	}

	t, err := s.Next().Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.TenantSelect_builder{
			Alias:         z.Ptr(true),
			DateClosed:    z.Ptr(true),
			DateDestroyed: z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	if when := t.GetDateDestroyed(); when != nil {
		return nil, gone("ref", when.AsTime())
	}
	if when := t.GetDateClosed(); when != nil {
		// A closed one too: an app brings up the tenants that are open, and
		// the next run after a restore finds this one.
		return nil, status.Errorf(codes.FailedPrecondition,
			"ref: @%s is closed since %s, and nothing is installed in a tenant its people are shut out of; "+
				"the next install after it is restored brings it up", t.GetAlias(), when.AsTime().Format(time.RFC3339))
	}
	id, err := pdid.From(t.GetId())
	if err != nil {
		return nil, err
	}

	admins, err := s.administering(ctx, id, t.GetAlias(), req.GetAdminister())
	if err != nil {
		return nil, err
	}

	var out Installed
	err = s.atomicallyOn(ctx, "install an app in a tenant as one write", func(_ app.Server, drv dialect.Driver) error {
		out, err = s.rules.Installing(AsTheDeployment(ctx), drv, id, t.GetAlias(), req.GetApp(), admins, s.mends(ctx))
		return err
	})
	if errors.Is(err, ErrUndeclared) {
		return nil, pderr.Invalidf("app", "this deployment declares no app called %s (apps)", quote.Sent(req.GetApp()))
	}
	if errors.Is(err, ErrServesNothing) {
		return nil, pderr.Invalidf("administer",
			"people hold the app's own methods, which %s's document's serves names; it names none", req.GetApp())
	}
	if err != nil {
		return nil, err
	}

	return app.TenantInstallResponse_builder{Release: int32(out.Release), Said: out.Said}.Build(), nil
}

// administering is each of `ids`, read as the caller and held to be a holder
// of the tenant `tenant`, once each.
func (s coreTenant) administering(ctx context.Context, tenant pdid.Id, alias string, ids [][]byte) ([][]byte, error) {
	out := make([][]byte, 0, len(ids))
	seen := map[pdid.Id]bool{}
	for i, v := range ids {
		field := fmt.Sprintf("administer[%d]", i)
		nobody := func(why string) error {
			return pderr.Invalidf(field, "names nobody of @%s: %s", alias, why)
		}

		id, err := pdid.From(v)
		if err != nil {
			return nil, nobody(err.Error())
		}
		if id.Domain() != pd.HolderDomain {
			return nil, nobody("not the identifier of a holder")
		}
		if seen[id] {
			continue
		}
		seen[id] = true

		h, err := s.Next().Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref:    app.HolderRef_builder{Id: id.Bytes()}.Build(),
			Select: app.HolderSelect_builder{Tenant: app.TenantSelect_builder{}.Build()}.Build(),
		}.Build())
		if status.Code(err) == codes.NotFound {
			return nil, nobody("no holder has that identifier, or the one who had it was erased")
		}
		if err != nil {
			return nil, err
		}
		if whose, err := pdid.From(h.GetTenant().GetId()); err != nil || whose != tenant {
			return nil, nobody("they are of another tenant")
		}

		out = append(out, id.Bytes())
	}

	return out, nil
}

// mends is whether this caller puts back what a tenant took away, as the
// command does: the deployment at work in its own process ([inProcess]) and an
// operator at `admin.addr` ([Core.operators]), and nobody else -- not a key,
// which [Core.deployment] takes for the deployment too.
func (s Core) mends(ctx context.Context) bool {
	return s.operators || inProcess(ctx)
}

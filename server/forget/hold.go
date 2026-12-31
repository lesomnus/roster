package forget

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lesomnus/z"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/trail"

	"github.com/lesomnus/roster/internal/ent"
	app "github.com/lesomnus/roster/rstr"
)

// An operator's hold on a tenant: a legal claim, a dispute, a regulator's
// letter -- anything that means *keep this as it is*.
//
// # Why roster needed one of its own
//
// payday's trail asks each app what holds a tenant (`trail.Tenant.Hold`), and
// roster answered nothing: `docs/operating.md` said so in as many words. So a
// hold was impossible to place on anything here, and once a tenant can be
// destroyed that is the missing half -- a destruction a court has asked to be
// stopped has to be stoppable by somebody who is not editing a config file.
//
// So it is a fact on the tenant's row (`Tenant.date_held`, `Tenant.hold`),
// written by `roster hold` from a shell and by nothing a caller reaches: a
// tenant's own administrator lifting the hold on their own records is the
// thing a hold exists to prevent. Through the server the wall was never
// installed on rather than through ent, so that placing and lifting it are in
// the trail.
//
// # What it stops
//
// Destroying the tenant, entirely: [DestroyTenant] refuses, the sweep passes
// it by, and both finish once it is lifted. The people of a held tenant whose
// own grace runs out are not forgotten on a clock either ([Due] leaves them),
// nor are their consents destroyed ([DueConsents]); and a destroyed tenant's
// alias is not given back while it is held, by the clock or by hand
// ([FreeAlias]). And the trail keeps what it holds of the tenant, as payday's
// holds do -- which is [Holds], answering `trail.Policy.Tenants`.
//
// # What it does not stop
//
// A person's own request to be forgotten (`roster forget @tenant/who`): their
// rows are destroyed and their own is blanked, as anybody's are, and what the
// hold keeps of them is the trail's lines, as they were, until it lifts. That
// is payday's answer to a legal claim against an erasure request
// (`trail.Hold`), and it is on purpose: the request has a regulator's clock on
// it that a dispute between two companies does not stop, and the record of
// what was done by and to the person is what a claim is about. It is not
// *nothing of the tenant is destroyed*, which five sentences said (#280); the
// command says what it is when it happens.
//
// Nor the tenant's own grace. `tenant.restore_within` is counted from the
// close whatever holds the tenant, so one held for longer than the window can
// no longer be restored, and the pass after the hold lifts destroys it.
// `roster hold place` says so of a closed tenant, while a restore is still an
// operator's to make.

// Hold places an operator's hold on a tenant. Holding one already held says
// what the hold is for again, and does not move when it began.
func Hold(ctx context.Context, at app.Server, t pdid.Id, why string) error {
	why = strings.TrimSpace(why)
	if why == "" {
		return errors.New("what the hold is for: a case, a demand -- somebody will read it later")
	}

	v, err := at.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    app.TenantRef_builder{Id: t.Bytes()}.Build(),
		Select: app.TenantSelect_builder{DateHeld: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return err
	}

	patch := app.TenantPatchRequest_builder{
		Ref:              app.TenantRef_builder{Id: t.Bytes()}.Build(),
		Hold:             z.Ptr(why),
		DateUpdatedForce: z.Ptr(true),
	}
	if v.GetDateHeld() == nil {
		patch.DateHeld = timestamppb.Now()
	}

	_, err = at.Tenant().Patch(ctx, patch.Build())

	return err
}

// Lift takes an operator's hold off a tenant. What it stopped carries on from
// there, and the clocks from where they are now, not from where they were
// when it was placed: the sweep destroys a tenant whose grace ran out while
// it was held, on its next pass.
func Lift(ctx context.Context, at app.Server, t pdid.Id) error {
	v, err := at.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    app.TenantRef_builder{Id: t.Bytes()}.Build(),
		Select: app.TenantSelect_builder{DateHeld: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return err
	}
	if v.GetDateHeld() == nil {
		return fmt.Errorf("%s is not held, so there is nothing to lift", t)
	}

	_, err = at.Tenant().Patch(ctx, app.TenantPatchRequest_builder{
		Ref:              app.TenantRef_builder{Id: t.Bytes()}.Build(),
		DateHeldNull:     z.Ptr(true),
		Hold:             z.Ptr(""),
		DateUpdatedForce: z.Ptr(true),
	}.Build())

	return err
}

// Holds answers payday's question about one tenant -- `trail.Policy.Tenants`
// -- with roster's one answer: held or not. Every tenant keeps the
// deployment's windows; a held one keeps everything of its trail besides.
func Holds(db *ent.Client) func(ctx context.Context, t pdid.Id) (trail.Tenant, error) {
	return func(ctx context.Context, t pdid.Id) (trail.Tenant, error) {
		// Forget asks inside the write that destroys the person's rows.
		// Use its connection for that read too. In a worker the pool has
		// one connection, already held by the transaction. A later Pay
		// or a pass outside it checks the hold on the ordinary client.
		source := db
		if tx := ent.TxFromContext(ctx); tx != nil {
			source = tx.Client()
		}
		v, err := source.Tenant.Get(ctx, t.Uuid())
		if ent.IsNotFound(err) {
			return trail.Tenant{}, nil
		}
		if err != nil {
			return trail.Tenant{}, err
		}
		if v.DateHeld == nil {
			return trail.Tenant{}, nil
		}

		return trail.Tenant{Hold: &trail.Hold{
			Why: fmt.Sprintf("roster hold since %s: %s", v.DateHeld.Format(time.RFC3339), v.Hold),
		}}, nil
	}
}

// Held is `p` answering to roster's holds.
func Held(p trail.Policy, db *ent.Client) trail.Policy {
	p.Tenants = Holds(db)

	return p
}

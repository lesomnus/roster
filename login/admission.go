package login

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/login/admission"
	"github.com/lesomnus/roster/reach"
	"github.com/lesomnus/roster/rstr"
)

const admissionDenied = "this account cannot sign in to this client"

// admits uses the tenant and client from Hydra's challenge and the subject
// the delegated read verified. Neither the scopes nor a claim (which the
// holder might hide from this very client) takes part in the decision.
func (a *App) admits(ctx context.Context, tenantID pdid.Id, me *rstr.MeGetResponse, clientID, stage string) (bool, error) {
	// A host may have changed hands since it was resolved. A cached
	// tenant without a policy must not exempt a newly selected tenant.
	home, tenantErr := pdid.From(me.GetTenant())
	if !a.admission.Enabled(tenantID) && !a.admission.Enabled(home) {
		return true, nil
	}
	who, err := pdid.From(me.GetId())
	if err != nil || !admission.ValidHolder(who) || tenantErr != nil || home != tenantID {
		slog.WarnContext(ctx, "login: invalid subject for client admission",
			"tenant", tenantID.String(), "client", clientID, "stage", stage, "decision", "unavailable")
		return false, errors.New("login: invalid subject for client admission")
	}

	required, restricted := a.admission.Required(tenantID, who, clientID)
	if !restricted {
		return true, nil
	}

	allowed := false
	if required != "" {
		var methods []string
		methods, err = a.entryGrants(ctx, tenantID, who)
		allowed = err == nil && entryCovers(methods, required) && a.eligible(who, me)
	}
	decision := "denied"
	switch {
	case err != nil:
		decision = "unavailable"
	case allowed:
		decision = "allowed"
	}
	slog.InfoContext(ctx, "login: client admission",
		"tenant", tenantID.String(), "holder", who.String(), "client", clientID,
		"stage", stage, "decision", decision)
	return allowed, err
}

// entryGrants asks as the Login App's nominee in this tenant, never as
// the holder. A change between login and consent must be seen at consent,
// so each decision gets a fresh answer, including a remembered one.
func (a *App) entryGrants(ctx context.Context, tenantID, holderID pdid.Id) ([]string, error) {
	ctx, cancel := context.WithTimeout(withAt(ctx, rstr.AtTenant(tenantID.String())), 5*time.Second)
	defer cancel()
	v, err := a.roster.Holder().Reaches(ctx, rstr.HolderReachesRequest_builder{
		Ref: rstr.HolderRef_builder{Id: holderID.Bytes()}.Build(),
	}.Build())
	if err != nil {
		return nil, fmt.Errorf("login: could not read client permissions (%s)", status.Code(err))
	}
	if !rstr.InWindow(a.now(), instant(v.GetDateStarted()), instant(v.GetDateExpired())) {
		return nil, nil
	}

	// This app has no site wall to enforce a site-specific grant.
	return v.GetEverywhere(), nil
}

func entryCovers(methods []string, permission string) bool {
	return (reach.Reach{Everywhere: methods}).Covers(permission)
}

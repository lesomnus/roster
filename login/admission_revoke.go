package login

import (
	"context"
	"log/slog"
	"net/url"
	"time"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/login/admission"
)

// One worker per Watch. A burst of role edits may fill this queue, but a
// slow roster or Hydra must leave the stream and full sign-outs running.
const (
	admissionBacklog  = 1024
	admissionAttempts = 3
)

type admissionCheck struct {
	tenant pdid.Id
	holder pdid.Id
}

// queueAdmission returns false only when a needed check was dropped.
// The stream carries no grants. Keep just the two stable identifiers.
func (a *App) queueAdmission(tenant []byte, holder pdid.Id) bool {
	if a.rechecks == nil || !admission.ValidHolder(holder) {
		return true
	}
	id, err := pdid.From(tenant)
	if err != nil || !a.admission.NeedsReaches(id) {
		return true
	}
	if _, restricted := a.admission.Required(id, holder, ""); !restricted {
		return true
	}

	select {
	case a.rechecks <- admissionCheck{tenant: id, holder: holder}:
		return true
	default:
		return false
	}
}

func (a *App) recheckAdmissions(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case check := <-a.rechecks:
			a.recheckAdmission(ctx, check)
		}
	}
}

// A refresh can bypass login and consent. Ask Hydra to forget just the
// affected subject/client pairs, leaving the browser and other clients
// alone. Read grants afresh on every retry in case one was restored while
// Hydra was down. A grant can still change between the read and the DELETE.
func (a *App) recheckAdmission(ctx context.Context, check admissionCheck) {
	pending := a.admission.Clients(check.tenant, check.holder)
	subject := check.holder.String()
	var stage string
	for n := range admissionAttempts {
		if n > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(carryFirst << (n - 1)):
			}
		}

		attempt, cancel := context.WithTimeout(ctx, adminTimeout)
		stage = "lookup"
		methods, err := a.entryGrants(attempt, check.tenant, check.holder)
		if err == nil {
			stage = "revoke"
			// Clients returns a private copy. Drop completed work.
			failed := pending[:0]
			for i, c := range pending {
				if attempt.Err() != nil {
					// Give untried clients the next deadline first. A slow
					// first DELETE must not consume every attempt.
					failed = append(pending[i:], failed...)
					break
				}
				if entryCovers(methods, c.Permission) {
					continue
				}
				q := url.Values{"subject": {subject}, "client": {c.ID}}
				if err := a.admin.forget(attempt, "consent", q.Encode()); err != nil {
					failed = append(failed, c)
				}
			}
			pending = failed
		}
		cancel()
		if len(pending) == 0 || ctx.Err() != nil {
			return
		}
	}

	// An upstream error may contain credentials or request details.
	slog.WarnContext(ctx, "login: admission recheck failed, existing consents may survive",
		"tenant", check.tenant.String(), "subject", subject, "stage", stage,
		"pending", len(pending), "attempts", admissionAttempts)
}

package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/trail"

	"github.com/lesomnus/roster/server/forget"
)

// Forget is what `roster forget @tenant/alias` does for one person, without
// the printing: the trail's policy read as the command reads it, with
// roster's holds on it (`forget.Held`), what the trail keeps of each kind, and
// `forget.Forget` with what this deployment queues for the stream. The
// command and embedded.Roster.Forget share the same holds and queue.
//
// For an unknown holder it wraps forget.ErrNobody with the identifier.
// Forgetting the same person twice destroys nothing more.
func Forget(ctx context.Context, s *Server, c Config, who pdid.Id) (forget.Result, error) {
	p, cs, err := Forgetting(ctx, s, c)
	if err != nil {
		return forget.Result{}, err
	}

	res, err := forget.Forget(ctx, s.Ent, s.Assets, who, p, cs, s.Queue)
	if err != nil {
		// Once: a forget that lost a race to a restore says who already, and
		// so does one of an identifier nobody has (`forget.ErrNobody`).
		if strings.HasPrefix(err.Error(), who.String()) {
			return res, err
		}

		return res, fmt.Errorf("%s: %w", who, err)
	}

	return res, nil
}

// Forgetting is what a destruction answers to, read as `roster forget` reads
// it: the trail's policy with roster's holds on it, and what the trail keeps
// of each kind.
func Forgetting(ctx context.Context, s *Server, c Config) (trail.Policy, audit.Contents, error) {
	p, err := c.Holder.Trail(ctx, c)
	if err != nil {
		return trail.Policy{}, audit.Contents{}, err
	}
	// What a hold keeps, it keeps from this as well. See `forget.Hold`.
	p = forget.Held(p, s.Ent)

	// What a destruction leaves is on the trail as the act it is.
	cs, err := c.Audit.Contents()
	if err != nil {
		return trail.Policy{}, audit.Contents{}, fmt.Errorf("audit: %w", err)
	}

	return p, cs, nil
}

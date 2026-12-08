package core

import (
	"context"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// Who may change a team's membership.
//
// # Why it is here and not in the policy
//
// `gate.Policy` answers "may this actor call this method", and that is all it
// can answer: `gate.Call` carries the actor, their tenant, the actor's own row
// and the method, and **never the request**. "May you add somebody to *this*
// team" is a question about the request, so it is asked where the request is --
// a layer.
//
// The two halves are written to be read together. The gate lets a team's
// administrator through for `TeamMembership.Add` at all, because it is
// outermost and a refusal there means they never reach here. So this refusing
// the wrong team is not a second opinion, it is the other half of one answer.
//
// # Why it is built in rather than configured
//
// "The administrator of a team manages its members" is true of every deployment
// there will be. A configurable invariant is one that every deployment
// configures identically until one of them gets it wrong, and the one that gets
// it wrong is not the one that reads this comment.
//
// So it is roster's rule, tested once, and there is no row anywhere that turns
// it off.

// Holds answers what somebody may do, and is **given** to this package rather
// than queried here.
//
// The reason is not tidiness. What a caller holds is read out of bindings,
// group memberships and team memberships at once, and `cmd` already does that
// for `gate.Policy` -- against ent, because working out what somebody may do
// cannot itself require permission. Asking again here would be a second
// implementation of one question, and the two would drift.
//
// `scope` is which team -- or which group, for its managers (`group.go`) -- the
// call is about, told apart by its identifier, and `pdid.Nil` asks only about
// the scopes that are neither. A nil `Holds` refuses everything a frame
// carries, which is the safe direction for a stack somebody built without it.
type Holds func(ctx context.Context, who pdid.Id, method string, scope pdid.Id) (bool, error)

// mayChangeTeam refuses somebody who holds nothing for this team.
//
// Two ways to pass, and they are the two scopes a role is referenced at:
//
//   - a `Binding`, which is the tenant or a site, and reaches every team in it
//   - a `TeamMembership` of **this** team, whose role names the method, or
//     which carries an appointment and the method is one of [TeamManaging]
//
// A request with no frame is the deployment's own work through an unwalled
// server, and there is nobody to refuse; that is the door `init` and the key
// command come through, and it is a line of wiring rather than a privilege.
func (s Core) mayChangeTeam(ctx context.Context, method string, ref *app.TeamRef) error {
	f, ok := frame.From(ctx)
	if !ok {
		return nil
	}
	if ref == nil {
		return nil
	}
	if s.rules.Holds == nil {
		return statusDenied(method)
	}

	k, err := s.teamOf(ctx, ref)
	if err != nil {
		return err
	}

	ok, err = s.rules.Holds(ctx, f.Actor, method, k)
	if err != nil {
		return err
	}
	if !ok {
		return statusDenied(method)
	}

	return nil
}

// TeamManaging is what an appointment gives on the team the place is on
// (`TeamMembership.date_appointed`): putting people into it and taking them
// out, and nothing else. It is counted wherever a role held in a team is, and
// for the same reasons (`cmd/policy.go`): the gate lets a manager through for
// these two, and [Core.mayChangeTeam] refuses every team but theirs.
//
// Not `ChangeRole`: a member's role is a grant of its own, and somebody
// appointed to keep a list of people would be handing roles out. Not `Promote`
// or `Demote`: a manager who could appoint another could appoint whoever they
// liked, and one who could stand somebody down could stand down whoever
// appointed them. Nothing of `TeamService`'s: what the team is called and
// whether it is there are its administrator's. And no read: a
// manager sees the team's site by being on the team, as every member does.
//
// What is put in or taken out with the pair is still held to what the manager
// holds through a binding (`escalate.go`, `takeaway.go`): a manager adds
// somebody with a role only where they could have granted it, and takes out
// only a place whose role they could have.
var TeamManaging = []string{
	app.TeamMembershipService_Add_FullMethodName,
	app.TeamMembershipService_Erase_FullMethodName,
}

// teamOf is the identifier a `TeamRef` names, read when it named something
// else.
func (s Core) teamOf(ctx context.Context, ref *app.TeamRef) (pdid.Id, error) {
	if b := ref.GetId(); len(b) > 0 {
		return sentId(b)
	}

	v, err := s.Next().Team().Get(ctx, app.TeamGetRequest_builder{
		Ref:    ref,
		Select: app.TeamSelect_builder{All: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return pdid.Nil, err
	}

	return pdid.From(v.GetId())
}

func statusDenied(method string) error {
	return status.Errorf(codes.PermissionDenied,
		"%s: you hold nothing for that team", method)
}

package cmd_test

import (
	"context"
	"testing"

	"github.com/lesomnus/payday/pdid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	app "github.com/lesomnus/roster/rstr"
)

// managedTeams is a tenant with two sites, two teams in Seoul and one in
// Busan, and the calls a test of a team's managers makes on them over the
// wire, which is where the gate, the wall and `server/core` all stand.
type managedTeams struct {
	b    *built
	ctx  context.Context
	conn *grpc.ClientConn

	seoul, busan    pdid.Id
	ops, desk, port pdid.Id // ops and desk in Seoul, port in Busan

	// admin administers the tenant.
	admin context.Context
}

func managedTeamsOf(t *testing.T) managedTeams {
	t.Helper()
	b, ctx := build(t)

	m := managedTeams{b: b, ctx: ctx}
	m.seoul, m.busan = b.site(t, ctx, b.Contoso, "seoul"), b.site(t, ctx, b.Contoso, "busan")
	m.ops, m.desk = b.team(t, ctx, m.seoul, "ops"), b.team(t, ctx, m.seoul, "desk")
	m.port = b.team(t, ctx, m.busan, "port")

	b.mayAnything(b.ContosoUser, b.Contoso)
	m.conn = served(t, b.Server)
	m.admin = asOverTheWire(ctx, b.ContosoUser)

	return m
}

func (m managedTeams) client() app.TeamMembershipServiceClient {
	return app.NewTeamMembershipServiceClient(m.conn)
}

// person is somebody of a site, holding nothing.
func (m managedTeams) person(t *testing.T, alias string, site pdid.Id) pdid.Id {
	t.Helper()
	k := m.b.holder(t, m.ctx, m.b.Contoso, alias)
	m.b.joins(t, m.ctx, k, site)

	return k
}

// place puts somebody on a team, as `as`, naming a role or none.
func (m managedTeams) place(as context.Context, who, team pdid.Id, role *pdid.Id) (*app.TeamMembership, error) {
	req := app.TeamMembershipAddRequest_builder{
		Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(),
		Team:   app.TeamRef_builder{Id: team.Bytes()}.Build(),
	}
	if role != nil {
		req.Role = roleRef(*role)
	}

	return m.client().Add(as, req.Build())
}

func (m managedTeams) placed(t *testing.T, who, team pdid.Id, role *pdid.Id) *app.TeamMembership {
	t.Helper()
	v, err := m.place(m.admin, who, team, role)
	require.NoError(t, err)

	return v
}

func placeRef(v *app.TeamMembership) *app.TeamMembershipRef {
	return app.TeamMembershipRef_builder{Id: v.GetId()}.Build()
}

func (m managedTeams) promote(as context.Context, v *app.TeamMembership) (*app.TeamMembership, error) {
	return m.client().Promote(as, placeRef(v))
}

func (m managedTeams) demote(as context.Context, v *app.TeamMembership) (*app.TeamMembership, error) {
	return m.client().Demote(as, placeRef(v))
}

func (m managedTeams) takeOut(as context.Context, v *app.TeamMembership) error {
	_, err := m.client().Erase(as, placeRef(v))

	return err
}

// manager is somebody of Seoul appointed to manage `team` by the tenant's
// administrator, holding no binding and no role there: what they may do is
// what the appointment gives.
func (m managedTeams) manager(t *testing.T, alias string, team pdid.Id) (pdid.Id, *app.TeamMembership, context.Context) {
	t.Helper()
	k := m.person(t, alias, m.seoul)
	v, err := m.promote(m.admin, m.placed(t, k, team, nil))
	require.NoError(t, err)
	require.NotNil(t, v.GetDateAppointed())

	return k, v, asOverTheWire(m.ctx, k)
}

func (m managedTeams) row(t *testing.T, v *app.TeamMembership) *app.TeamMembership {
	t.Helper()
	got, err := m.b.Ungated.TeamMembership().Get(m.ctx, app.TeamMembershipGetRequest_builder{Ref: placeRef(v)}.Build())
	require.NoError(t, err)

	return got
}

func denied(t *testing.T, err error, msg string) {
	t.Helper()
	require.Equal(t, codes.PermissionDenied, status.Code(err), "%s: %v", msg, err)
}

// TestATeamsManagerIsAppointedAndStoodDownWithNoRole is #678's first and last
// criteria. A manager was a member whose role named a team's membership writes,
// so appointing one was choosing a role -- and a role replaced the one they
// had. An appointment is a fact beside the role: `Promote` stamps it and
// `Demote` clears it, and the member's place, role and the moment they joined
// are what they were. Each is idempotent and writes nothing the second time:
// a manager promoted again keeps the moment they were appointed.
func TestATeamsManagerIsAppointedAndStoodDownWithNoRole(t *testing.T) {
	m := managedTeamsOf(t)
	reader := m.b.role(t, m.ctx, "reader", getHolder)
	member := m.placed(t, m.person(t, "mira", m.seoul), m.ops, &reader)

	x := require.New(t)
	x.Nil(member.GetDateAppointed(), "a place is made a plain member's")

	same := func(t *testing.T, v *app.TeamMembership) {
		t.Helper()
		x := require.New(t)
		x.Equal(member.GetId(), v.GetId(), "the place is the one it was")
		x.Equal(reader.Bytes(), v.GetRole().GetId(), "their role is the one they had")
		x.True(proto.Equal(member.GetDateCreated(), v.GetDateCreated()), "they joined when they joined")
	}

	var appointed *app.TeamMembership
	t.Run("promoted, they manage the team and keep their role", func(t *testing.T) {
		var err error
		appointed, err = m.promote(m.admin, member)
		require.NoError(t, err)
		require.NotNil(t, appointed.GetDateAppointed())
		same(t, appointed)
		same(t, m.row(t, member))
	})

	t.Run("promoted again, nothing is written and the moment stays", func(t *testing.T) {
		x := require.New(t)
		again, err := m.promote(m.admin, member)
		x.NoError(err)
		x.True(proto.Equal(appointed.GetDateAppointed(), again.GetDateAppointed()), "the moment of the appointment moved")
		x.True(proto.Equal(appointed.GetDateUpdated(), again.GetDateUpdated()), "a promotion of a manager wrote the row")
		same(t, again)
	})

	var stood *app.TeamMembership
	t.Run("demoted, they are a member with the role they had", func(t *testing.T) {
		var err error
		stood, err = m.demote(m.admin, member)
		require.NoError(t, err)
		require.Nil(t, stood.GetDateAppointed())
		same(t, stood)
		require.Nil(t, m.row(t, member).GetDateAppointed())
	})

	t.Run("demoted again, nothing is written", func(t *testing.T) {
		x := require.New(t)
		again, err := m.demote(m.admin, member)
		x.NoError(err)
		x.Nil(again.GetDateAppointed())
		x.True(proto.Equal(stood.GetDateUpdated(), again.GetDateUpdated()), "a demotion of a member wrote the row")
		same(t, again)
	})

	t.Run("a member with no role is promoted and keeps none", func(t *testing.T) {
		x := require.New(t)
		plain := m.placed(t, m.person(t, "jules", m.seoul), m.ops, nil)
		v, err := m.promote(m.admin, plain)
		x.NoError(err)
		x.NotNil(v.GetDateAppointed())
		x.Empty(v.GetRole().GetId())
	})
}

// TestAnAddThatSaysAnAppointmentIsRefused: when somebody was appointed is
// stamped by `Promote`, so an `Add` that asserts it is refused by the
// generated gate, whoever sends it.
func TestAnAddThatSaysAnAppointmentIsRefused(t *testing.T) {
	m := managedTeamsOf(t)
	who := m.person(t, "mira", m.seoul)

	_, err := m.client().Add(m.admin, app.TeamMembershipAddRequest_builder{
		Holder:        app.HolderRef_builder{Id: who.Bytes()}.Build(),
		Team:          app.TeamRef_builder{Id: m.ops.Bytes()}.Build(),
		DateAppointed: timestamppb.Now(),
	}.Build())
	require.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)
	require.Contains(t, status.Convert(err).Message(), "date_appointed")
}

// TestATeamsManagerChangesWhoIsInTheirTeamAlone is #678's second criterion:
// a manager adds and takes out members of the team they manage, and of no
// other -- not another of the same site, not one of another. They hold no
// binding: the gate lets them through for the two methods by the appointment
// (`cmd.policy.of`), and `server/core` refuses every team but theirs.
func TestATeamsManagerChangesWhoIsInTheirTeamAlone(t *testing.T) {
	m := managedTeamsOf(t)
	_, _, asMgr := m.manager(t, "mgr", m.ops)
	newcomer := m.person(t, "newcomer", m.seoul)

	t.Run("they put somebody with no role into their team, and take them out", func(t *testing.T) {
		x := require.New(t)
		v, err := m.place(asMgr, newcomer, m.ops, nil)
		x.NoError(err)
		x.NoError(m.takeOut(asMgr, v))
	})

	t.Run("and not into another team of the same site", func(t *testing.T) {
		_, err := m.place(asMgr, newcomer, m.desk, nil)
		denied(t, err, "a manager of one team changed another of its site")
	})

	t.Run("nor of another site", func(t *testing.T) {
		// Somebody of both sites. The appointment reaches the team's site and
		// no other (`cmd.policy.of`), and a call is narrowed to where its
		// caller holds the method it is: a team of Busan is not there for
		// the manager's `Add`, which is the gate's `NotFound` for a row out
		// of reach.
		m.b.joins(t, m.ctx, newcomer, m.busan)
		_, err := m.place(asMgr, newcomer, m.port, nil)
		require.Equal(t, codes.NotFound, status.Code(err), "a manager of one team changed one of another site: %v", err)
	})

	t.Run("nor take anybody out of another team", func(t *testing.T) {
		there := m.placed(t, m.person(t, "there", m.seoul), m.desk, nil)
		denied(t, m.takeOut(asMgr, there), "a manager took somebody out of another team")
	})
}

// TestATeamsManagerHandsOutNothingTheyDoNotHold: the appointment gives the two
// writes, and what is handed out or taken away with them is held to what the
// manager holds through a binding, as it is for anybody (`escalate.go`,
// `takeaway.go`). So a manager who holds no role by a binding puts nobody in
// with one, takes nobody out whose place gave one, and takes out no other
// manager -- the appointment being what the place gave -- nor themselves.
func TestATeamsManagerHandsOutNothingTheyDoNotHold(t *testing.T) {
	m := managedTeamsOf(t)
	_, own, asMgr := m.manager(t, "mgr", m.ops)
	_, other, _ := m.manager(t, "other", m.ops)

	// A role of Seoul's, which the manager sees by being on a team there.
	r, err := m.b.Ungated.Role().Add(m.ctx, app.RoleAddRequest_builder{
		Tenant:  app.TenantRef_builder{Id: m.b.Contoso.Bytes()}.Build(),
		Site:    app.SiteRef_builder{Id: m.seoul.Bytes()}.Build(),
		Alias:   "seoul-reader",
		Methods: []string{getHolder},
	}.Build())
	require.NoError(t, err)
	reader := mustId(t, r.GetId())

	t.Run("naming a role they do not hold is refused", func(t *testing.T) {
		_, err := m.place(asMgr, m.person(t, "newcomer", m.seoul), m.ops, &reader)
		denied(t, err, "a manager handed out a role they hold by no binding")
	})

	t.Run("taking out somebody whose place gives a role they do not hold is refused", func(t *testing.T) {
		v := m.placed(t, m.person(t, "reading", m.seoul), m.ops, &reader)
		denied(t, m.takeOut(asMgr, v), "a manager took away a role they hold by no binding")
	})

	t.Run("another manager is not theirs to take out", func(t *testing.T) {
		denied(t, m.takeOut(asMgr, other), "a manager took out another manager")
	})

	t.Run("nor are they themselves", func(t *testing.T) {
		denied(t, m.takeOut(asMgr, own), "a manager took themselves out with the appointment")
	})

	t.Run("and they stand nobody down, themselves included", func(t *testing.T) {
		_, err := m.demote(asMgr, other)
		denied(t, err, "a manager stood another down")
		_, err = m.demote(asMgr, own)
		denied(t, err, "a manager stood themselves down")
	})

	t.Run("where they hold the role by a binding, they hand it out", func(t *testing.T) {
		x := require.New(t)
		mgr := mustId(t, m.row(t, own).GetHolder().GetId())
		m.b.binds(t, mgr, reader, &m.seoul)
		v, err := m.place(asMgr, m.person(t, "reader2", m.seoul), m.ops, &reader)
		x.NoError(err)
		x.NoError(m.takeOut(asMgr, v))
	})
}

// TestAnAppointmentGivesNothingButTheTwoWrites is #678's third criterion: the
// appointment alone does not change a member's role, appoint or stand down a
// manager, or write or erase the team -- on their own team, where it gives
// the most.
func TestAnAppointmentGivesNothingButTheTwoWrites(t *testing.T) {
	m := managedTeamsOf(t)
	_, own, asMgr := m.manager(t, "mgr", m.ops)
	member := m.placed(t, m.person(t, "member", m.seoul), m.ops, nil)
	team := app.TeamRef_builder{Id: m.ops.Bytes()}.Build()

	_, err := m.client().ChangeRole(asMgr, app.TeamMembershipChangeRoleRequest_builder{
		Ref: placeRef(member), DateUpdated: member.GetDateUpdated(),
		Role: roleRef(m.b.role(t, m.ctx, "nothing-much", getHolder)),
	}.Build())
	denied(t, err, "ChangeRole")
	_, err = m.client().ChangeRole(asMgr, app.TeamMembershipChangeRoleRequest_builder{
		Ref: placeRef(member), DateUpdated: member.GetDateUpdated(),
	}.Build())
	denied(t, err, "ChangeRole, clearing")
	_, err = m.promote(asMgr, member)
	denied(t, err, "Promote")
	_, err = m.demote(asMgr, own)
	denied(t, err, "Demote")
	// A team has no verb that renames it, and the general write is served on
	// no port; the gate refuses it first, for want of the method.
	_, err = app.NewTeamServiceClient(m.conn).Patch(asMgr, app.TeamPatchRequest_builder{
		Ref: team, Name: proto.String("renamed"), DateUpdatedForce: proto.Bool(true),
	}.Build())
	denied(t, err, "TeamService/Patch")
	_, err = app.NewTeamServiceClient(m.conn).Erase(asMgr, team)
	denied(t, err, "TeamService/Erase")

	require.Nil(t, m.row(t, member).GetDateAppointed(), "the member was appointed")
	require.NotNil(t, m.row(t, own).GetDateAppointed(), "the manager was stood down")
}

// TestAnAppointmentIsHeldToWhatTheAppointerHolds: appointing somebody is
// granting the two writes at the team's site, so `Promote` asks whether the
// caller may change the team and whether they hold both through a binding that
// reaches it; standing somebody down is held to the mirror. Erasing a place
// that carries an appointment takes both what its role gave and the
// appointment; `ChangeRole` takes the role alone, and the appointment stays.
func TestAnAppointmentIsHeldToWhatTheAppointerHolds(t *testing.T) {
	m := managedTeamsOf(t)
	member := m.placed(t, m.person(t, "member", m.seoul), m.ops, nil)

	as := func(t *testing.T, alias string, site *pdid.Id, methods ...string) context.Context {
		t.Helper()
		k := m.person(t, alias, m.seoul)
		m.b.binds(t, k, m.b.role(t, m.ctx, alias, methods...), site)

		return asOverTheWire(m.ctx, k)
	}
	promote := app.TeamMembershipService_Promote_FullMethodName
	demote := app.TeamMembershipService_Demote_FullMethodName
	add, erase := app.TeamMembershipService_Add_FullMethodName, app.TeamMembershipService_Erase_FullMethodName

	t.Run("somebody who may promote and does not hold the two may not", func(t *testing.T) {
		_, err := m.promote(as(t, "promoter", nil, promote, add), member)
		denied(t, err, "a promotion handed out a method its maker holds by no binding")
	})

	t.Run("nor somebody who holds them in another site", func(t *testing.T) {
		k := m.b.holder(t, m.ctx, m.b.Contoso, "busan-promoter")
		m.b.binds(t, k, m.b.role(t, m.ctx, "promotes", promote), nil)
		m.b.binds(t, k, m.b.role(t, m.ctx, "busan-pair", add, erase), &m.busan)
		_, err := m.promote(asOverTheWire(m.ctx, k), member)
		denied(t, err, "a promotion was made by somebody who holds the two in another site")
	})

	t.Run("somebody who holds them where the team is may", func(t *testing.T) {
		v, err := m.promote(as(t, "seoul-lead", &m.seoul, promote, add, erase), member)
		require.NoError(t, err)
		require.NotNil(t, v.GetDateAppointed())
	})

	t.Run("somebody who may demote and does not hold the two may not stand them down", func(t *testing.T) {
		_, err := m.demote(as(t, "demoter", nil, demote), member)
		denied(t, err, "a demotion took away what its maker could not have given")
		require.NotNil(t, m.row(t, member).GetDateAppointed())
	})

	t.Run("and may stand down nobody, which takes nothing", func(t *testing.T) {
		plain := m.placed(t, m.person(t, "plain", m.seoul), m.ops, nil)
		_, err := m.demote(as(t, "demoter2", nil, demote), plain)
		require.NoError(t, err)
	})

	t.Run("ChangeRole leaves the appointment, and is not held to it", func(t *testing.T) {
		x := require.New(t)
		reader := m.b.role(t, m.ctx, "reader", getHolder)
		changer := as(t, "changer", nil, app.TeamMembershipService_ChangeRole_FullMethodName, getHolder)
		v, err := m.client().ChangeRole(changer, app.TeamMembershipChangeRoleRequest_builder{
			Ref: placeRef(member), Role: roleRef(reader), DateUpdated: m.row(t, member).GetDateUpdated(),
		}.Build())
		x.NoError(err)
		x.NotNil(v.GetDateAppointed(), "a change of role stood a manager down")
		v, err = m.client().ChangeRole(changer, app.TeamMembershipChangeRoleRequest_builder{
			Ref: placeRef(member), DateUpdated: v.GetDateUpdated(),
		}.Build())
		x.NoError(err)
		x.NotNil(v.GetDateAppointed(), "a role cleared stood a manager down")
	})

	t.Run("erasing the place is held to the appointment too", func(t *testing.T) {
		x := require.New(t)
		denied(t, m.takeOut(as(t, "eraser", nil, erase), member), "a place was erased with an appointment its eraser could not have given")
		x.NoError(m.takeOut(as(t, "both", nil, add, erase), member))
	})
}

// TestAnAppointmentOnAnErasedTeamGivesNothing: a place's row outlives its
// team, and what a role held there gave goes with the team (`liveTeam`), so
// does an appointment: the two methods are no longer theirs, and erasing the
// team is held to the appointments on it as taking each place out is.
func TestAnAppointmentOnAnErasedTeamGivesNothing(t *testing.T) {
	m := managedTeamsOf(t)
	_, _, asMgr := m.manager(t, "mgr", m.ops)
	me := app.NewMeServiceClient(m.conn)

	x := require.New(t)
	v, err := me.Get(asMgr, app.MeGetRequest_builder{}.Build())
	x.NoError(err)
	x.Subset(v.GetMethods(), []string{
		app.TeamMembershipService_Add_FullMethodName, app.TeamMembershipService_Erase_FullMethodName,
	})

	team := app.TeamRef_builder{Id: m.ops.Bytes()}.Build()
	k := m.person(t, "team-eraser", m.seoul)
	m.b.binds(t, k, m.b.role(t, m.ctx, "team-eraser", app.TeamService_Erase_FullMethodName), nil)
	_, err = app.NewTeamServiceClient(m.conn).Erase(asOverTheWire(m.ctx, k), team)
	denied(t, err, "a team was erased with a manager on it by somebody who could not have appointed them")

	_, err = app.NewTeamServiceClient(m.conn).Erase(m.admin, team)
	x.NoError(err)

	v, err = me.Get(asMgr, app.MeGetRequest_builder{}.Build())
	x.NoError(err)
	x.NotContains(v.GetMethods(), app.TeamMembershipService_Add_FullMethodName)
	x.NotContains(v.GetMethods(), app.TeamMembershipService_Erase_FullMethodName)
	x.Empty(v.GetTeams())
}

// TestSomebodyIsToldTheTeamsTheyManage: `Me.Get` says, of each team they are
// on, since when they manage it, beside the role they hold there.
func TestSomebodyIsToldTheTeamsTheyManage(t *testing.T) {
	m := managedTeamsOf(t)
	k, own, asMgr := m.manager(t, "mgr", m.ops)
	m.placed(t, k, m.desk, nil)

	v, err := app.NewMeServiceClient(m.conn).Get(asMgr, app.MeGetRequest_builder{}.Build())
	x := require.New(t)
	x.NoError(err)
	x.Len(v.GetTeams(), 2)
	for _, team := range v.GetTeams() {
		switch team.GetAlias() {
		case "ops":
			x.True(proto.Equal(m.row(t, own).GetDateAppointed(), team.GetDateAppointed()))
		case "desk":
			x.Nil(team.GetDateAppointed())
		}
	}
}

// TestAnAppointmentIsHeldWhenSomebodyWritesTheirCredential: a manager holds
// the two writes by any reading of what they hold (`cmd.Holding`), so
// somebody narrower does not reset their password -- the rule a role held in
// a team is held to (`TestARoleHeldThroughATeamIsStillHeld`), for the
// appointment beside it.
func TestAnAppointmentIsHeldWhenSomebodyWritesTheirCredential(t *testing.T) {
	m := managedTeamsOf(t)
	mgr, _, _ := m.manager(t, "mgr", m.ops)
	asOps := m.b.mayCall(t, m.ctx, m.person(t, "ops", m.seoul), "operator", getHolder)

	set := func(who pdid.Id) error {
		_, err := m.b.operated().Issue(asOps, app.CredentialIssueRequest_builder{
			Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(),
		}.Build())

		return err
	}

	x := require.New(t)
	err := set(mgr)
	x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
	x.Contains(status.Convert(err).Message(), "/roster.TeamMembershipService/")
	x.NoError(set(m.person(t, "joe", m.seoul)))
}

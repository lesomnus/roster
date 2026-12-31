package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/lesomnus/xli"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/ent/audit"
	"github.com/lesomnus/roster/internal/ent/event"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

// The CLI sends exactly the versions the operator saw. Capture the generated
// client's one call, including what it sends for a multi-page selection.
type protectionDial struct {
	grpc.ClientConnInterface
	calls []proto.Message
}

func (d *protectionDial) Connect(context.Context) (pdcmd.Conn, func(), error) {
	return d, func() {}, nil
}

func (d *protectionDial) Invoke(_ context.Context, _ string, req, _ any, _ ...grpc.CallOption) error {
	d.calls = append(d.calls, req.(proto.Message))
	return nil
}

func TestScimProtectionSendsOnlyTheSelectedVersions(t *testing.T) {
	x := require.New(t)
	d := new(protectionDial)
	run := func(args ...string) error {
		t.Helper()
		c := newCmdScimProtection(d)
		c.Writer, c.ErrWriter = io.Discard, io.Discard
		c.ReadCloser = io.NopCloser(strings.NewReader("approved by HR\n"))
		return c.Run(t.Context(), args)
	}
	first, second := pdid.New(pd.ScimDeactivationDomain), pdid.New(pd.ScimDeactivationDomain)
	one, two := first.String()+":2", second.String()+":9"
	holder := pdid.New(pd.HolderDomain)
	tenant := pdid.New(pd.TenantDomain)

	x.NoError(run("inspect", "--state", "held", "--page", "2", "@acme"))
	inspection := d.calls[0].(*app.TenantScimProtectionRequest)
	x.Equal("acme", inspection.GetRef().GetAlias())
	x.Equal("held", inspection.GetState())
	x.Equal(uint32(2), inspection.GetPage())
	x.NoError(run("history", "--review", first.String(), "--page", "1", tenant.String()))
	history := d.calls[1].(*app.TenantScimHistoryRequest)
	x.Equal(tenant.Bytes(), history.GetRef().GetId())
	x.Equal(first.Bytes(), history.GetReview())
	x.Equal(uint32(1), history.GetPage())

	write := func(action string, args ...string) error {
		return run(append([]string{action, "--revision", "7", "--reason", "-"}, args...)...)
	}
	x.NoError(write("approve", "--ttl", "10m", "--count", "2", "@acme", one, two))
	x.Len(d.calls, 3)
	approval := d.calls[2].(*app.TenantReviewScimRequest)
	x.Equal("approved by HR", approval.GetReason())
	x.Equal(uint32(7), approval.GetRevision())
	x.Equal(uint32(600), approval.GetTtlSeconds())
	x.Equal("approve", approval.GetDecision())
	x.Len(approval.GetItems(), 2)
	x.Equal(first.Bytes(), approval.GetItems()[0].GetId())
	x.Equal(uint32(2), approval.GetItems()[0].GetRevision())
	x.Equal(second.Bytes(), approval.GetItems()[1].GetId())
	x.Equal(uint32(9), approval.GetItems()[1].GetRevision())
	x.NoError(write("discard", "@acme", one))
	discard := d.calls[3].(*app.TenantReviewScimRequest)
	x.Equal("discard", discard.GetDecision())
	x.Zero(discard.GetTtlSeconds())
	x.Len(discard.GetItems(), 1)
	x.NoError(write("resume", "@acme"))
	resume := d.calls[4].(*app.TenantReviewScimRequest)
	x.Equal("resume", resume.GetDecision())
	x.Empty(resume.GetItems())

	for _, action := range []string{"designate", "drill", "remove", "suspend"} {
		x.NoError(write(action, "@acme", holder.String()))
		actionReq := d.calls[len(d.calls)-1].(*app.TenantRecoverScimRequest)
		x.Equal(action, actionReq.GetAction())
		x.Equal(holder.Bytes(), actionReq.GetHolder())
		x.Equal(uint32(7), actionReq.GetRevision())
		x.Equal("approved by HR", actionReq.GetReason())
	}

	for _, args := range [][]string{
		{"approve", "--ttl", "1m", "@acme", one, two},
		{"approve", "--ttl", "1m", "--count", "3", "@acme", one, two},
		{"approve", "--ttl", "1m", "--count", "2", "@acme", one, one},
		{"approve", "--ttl", "1m", "@acme", holder.String() + ":1"},
		{"approve", "--ttl", "1m", "@acme", first.String()},
		{"approve", "--ttl", "1m", "@acme", first.String() + ":0"},
		{"approve", "--ttl", "1m0.5s", "@acme", one},
		{"approve", "--ttl", "59s", "@acme", one},
		{"approve", "--ttl", "2h", "@acme", one},
		{"approve", "@acme", one},
		{"discard", "@acme"},
		{"suspend", "@acme", "@acme/kim"},
		{"remove", "@acme", first.String()},
		{"configure", "--window", "25h", "--maximum", "1", "--percent", "1", "@acme"},
	} {
		x.Equal(2, Status(write(args[0], args[1:]...)), "%v", args)
	}
	x.Equal(2, Status(run("resume", "--revision", "1", "--reason", " ", "@acme")))
	x.Equal(2, Status(run("resume", "--revision", "0", "--reason", "scope corrected", "@acme")))
	x.Equal(2, Status(run("resume", "--revision", "1", "--reason", strings.Repeat("가", 501), "@acme")))
	x.Equal(2, Status(run("history", "--review", holder.String(), "@acme")))
	x.Equal(2, Status(run("inspect", "--state", "pending", "@acme")))
	x.Len(d.calls, 9)
}

// Even with no tenant sign-in and an unreachable remote address the operator
// can act at the box. A stale attempt leaves an intent and no success event.
func TestScimProtectionAtTheBox(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	config, _ := initialised(t)
	s, err := cmd.Build(ctx, config)
	x.NoError(err)
	admin, err := cmd.OperatorNamed(ctx, s, "admin")
	x.NoError(err)
	tenant := pdid.Id(tenantCalled(t, s, "acme"))
	holder, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: app.TenantById(tenant.Bytes()), Alias: "kim"}.Build())
	x.NoError(err)
	who := pdid.Id(holder.GetId()).String()
	s.Close()

	config.Client.As = ""
	config.Client.Addr = "unused.invalid:443"
	run := func(args ...string) (string, error) {
		t.Helper()
		c := config
		cl := Cmd(&c)
		var out bytes.Buffer
		cl.Writer, cl.ErrWriter = &out, io.Discard
		err := cl.Run(ctx, args)
		return out.String(), err
	}
	limits := []string{"scim", "protection", "configure", "--window", "15m", "--maximum", "3", "--percent", "25", "--revision", "1", "--reason", "routine departures", "@acme"}
	_, err = run(append([]string{"--HAL"}, limits...)...)
	x.ErrorContains(err, "--as")
	local := func(args ...string) (string, error) {
		return run(append([]string{"--HAL", "--as", "admin"}, args...)...)
	}
	_, err = local(limits...)
	x.NoError(err)
	view, err := local("scim", "protection", "inspect", "--state", "held", "@acme")
	x.NoError(err)
	var overview struct {
		Tenant   string
		Revision uint32
		Policy   struct{ WindowSeconds, Maximum, Percent uint32 }
	}
	x.NoError(json.Unmarshal([]byte(view), &overview))
	x.Equal(tenant.String(), overview.Tenant)
	x.Equal(uint32(2), overview.Revision)
	x.Equal(uint32(900), overview.Policy.WindowSeconds)
	x.Equal(uint32(3), overview.Policy.Maximum)
	x.Equal(uint32(25), overview.Policy.Percent)
	_, err = local(limits...)
	x.Equal(codes.Aborted, status.Code(err), "%v", err)
	_, err = local("scim", "protection", "suspend", "--revision", "2", "--reason", "urgent departure", "@acme", who)
	x.NoError(err)
	account, err := local("holder", "window", who)
	x.NoError(err)
	x.Contains(account, `"state":"disabled"`)
	history, err := local("scim", "protection", "history", tenant.String())
	x.NoError(err)
	var page struct {
		Events []struct{ Actor, Kind, Reason, Holder string }
	}
	x.NoError(json.Unmarshal([]byte(history), &page))
	x.Len(page.Events, 2)
	x.Equal("scim.suspended", page.Events[0].Kind)
	x.Equal(who, page.Events[0].Holder)
	x.Equal(admin.Id.String(), page.Events[0].Actor)
	x.Equal("urgent departure", page.Events[0].Reason)
	x.Equal("scim.configured", page.Events[1].Kind)
	x.Equal(admin.Id.String(), page.Events[1].Actor)
	x.Equal("routine departures", page.Events[1].Reason)

	s, err = cmd.Build(ctx, config)
	x.NoError(err)
	defer s.Close()
	change, err := s.Ent.Event.Query().Where(event.TenantId(tenant.Uuid()), event.Kind("scim.configured")).Only(ctx)
	x.NoError(err)
	x.Len(change.TraceId, 16)
	intents := s.Control.Ent.Audit.Query().Where(audit.ActorId(admin.Id.Uuid()), audit.Action(app.TenantService_ConfigureScim_FullMethodName))
	n, err := intents.Clone().Count(ctx)
	x.NoError(err)
	x.Equal(2, n)
	_, err = intents.Where(audit.TraceId(change.TraceId)).Only(ctx)
	x.NoError(err)
}

func TestScimProtectionRowsHaveNoDirectCommand(t *testing.T) {
	root := Cmd(&cmd.Config{})
	for _, commands := range []xli.Commands{root.Commands, root.Commands.Get("control").Commands} {
		for _, name := range []string{"event", "fact", "scim-deactivation", "scim-protection"} {
			require.Nil(t, commands.Get(name), name)
		}
	}
}

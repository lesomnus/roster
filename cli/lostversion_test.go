package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/z"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/provision"
	rstr "github.com/lesomnus/roster/rstr"
)

// A patch an install's helpers make under a `date_updated` they read, refused
// because another writer moved the row in between, is read again and decided
// again (#793, [readAgainWhereLost]); a refusal where the row did not move is
// returned as it is. `cli/twoinstalls_test.go` holds two installs at once.

// patching is a server whose holders', roles' and bindings' `Patch` first
// calls `before`, and counts each call.
type patching struct {
	rstr.Server
	before  func(ctx context.Context) error
	patches int
}

func (s *patching) Holder() rstr.HolderServiceServer { return patchingHolders{s.Server.Holder(), s} }
func (s *patching) Role() rstr.RoleServiceServer     { return patchingRoles{s.Server.Role(), s} }
func (s *patching) Binding() rstr.BindingServiceServer {
	return patchingBindings{s.Server.Binding(), s}
}

func (s *patching) patched(ctx context.Context) error {
	s.patches++
	if s.before == nil {
		return nil
	}

	return s.before(ctx)
}

type patchingHolders struct {
	rstr.HolderServiceServer
	s *patching
}

func (v patchingHolders) Patch(ctx context.Context, r *rstr.HolderPatchRequest) (*rstr.Holder, error) {
	if err := v.s.patched(ctx); err != nil {
		return nil, err
	}

	return v.HolderServiceServer.Patch(ctx, r)
}

type patchingRoles struct {
	rstr.RoleServiceServer
	s *patching
}

func (v patchingRoles) Patch(ctx context.Context, r *rstr.RolePatchRequest) (*rstr.Role, error) {
	if err := v.s.patched(ctx); err != nil {
		return nil, err
	}

	return v.RoleServiceServer.Patch(ctx, r)
}

type patchingBindings struct {
	rstr.BindingServiceServer
	s *patching
}

func (v patchingBindings) Patch(ctx context.Context, r *rstr.BindingPatchRequest) (*rstr.Binding, error) {
	if err := v.s.patched(ctx); err != nil {
		return nil, err
	}

	return v.BindingServiceServer.Patch(ctx, r)
}

// patchingOver is `s` with its unwalled server's patches passed through `p`.
func patchingOver(s *cmd.Server, p *patching) *cmd.Server {
	p.Server = s.Ungated

	return &cmd.Server{Ungated: p}
}

// once is `f` the first time it is called, and nothing after.
func once(f func(ctx context.Context) error) func(ctx context.Context) error {
	done := false
	return func(ctx context.Context) error {
		if done {
			return nil
		}
		done = true

		return f(ctx)
	}
}

// refusedAsIs is a patch refused as a test of it that did not hold, with the
// row left as it was.
func refusedAsIs(context.Context) error {
	return status.Error(codes.FailedPrecondition, "a test in the patch did not hold")
}

func TestAVersionLostOnceInAHoldersLabelIsReadAgainAndWritten(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := deployment(t)
	at := rstr.TenantRef_builder{Id: tenantCalled(t, s, "contoso")}.Build()
	h, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "board"}.Build())
	x.NoError(err)
	ref := rstr.HolderRef_builder{Id: h.GetId()}.Build()

	p := &patching{before: once(func(ctx context.Context) error {
		got, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
			Ref: ref, Select: rstr.HolderSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return err
		}
		_, err = s.Ungated.Holder().Patch(ctx, rstr.HolderPatchRequest_builder{
			Ref: ref, Labels: map[string]string{"other": "theirs"}, DateUpdated: got.GetDateUpdated(),
		}.Build())
		return err
	})}
	_, err = provision.Labelled(ctx, patchingOver(s, p), ref, map[string]string{rstr.LabelApp: "board"})
	x.NoError(err)
	x.Equal(2, p.patches, "read again and patched again")

	got, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref: ref, Select: rstr.HolderSelect_builder{Labels: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.Equal(map[string]string{"other": "theirs", rstr.LabelApp: "board"}, got.GetLabels(), "the other writer's label is kept")
}

func TestAVersionLostOnceInARolesPatchIsReadAgainAndWritten(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := deployment(t)
	at := rstr.TenantRef_builder{Id: tenantCalled(t, s, "contoso")}.Build()
	r, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: at, Alias: "scim", Methods: []string{rstr.MeService_Get_FullMethodName}}.Build())
	x.NoError(err)
	ref := rstr.RoleRef_builder{Id: r.GetId()}.Build()

	p := &patching{before: once(func(ctx context.Context) error {
		got, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
			Ref: ref, Select: rstr.RoleSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return err
		}
		_, err = s.Ungated.Role().Patch(ctx, rstr.RolePatchRequest_builder{
			Ref: ref, Desc: z.Ptr("theirs"), DateUpdated: got.GetDateUpdated(),
		}.Build())
		return err
	})}
	methods := []string{rstr.HolderService_Get_FullMethodName}
	_, err = provision.EnsureRoleNamed(ctx, patchingOver(s, p), at, "scim", methods, map[string]string{"mine": "yes"})
	x.NoError(err)
	x.Equal(2, p.patches, "read again and patched again")

	got, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
		Ref: ref, Select: rstr.RoleSelect_builder{Methods: z.Ptr(true), Labels: z.Ptr(true), Desc: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.Equal(methods, got.GetMethods())
	x.Equal(map[string]string{"mine": "yes"}, got.GetLabels())
	x.Equal("theirs", got.GetDesc(), "the other writer's word is kept")
}

func TestAVersionLostOnceInABindingsLabelIsReadAgainAndWritten(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := deployment(t)
	at := rstr.TenantRef_builder{Id: tenantCalled(t, s, "contoso")}.Build()
	h, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "scim"}.Build())
	x.NoError(err)
	r, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: at, Alias: "scim", Methods: []string{rstr.MeService_Get_FullMethodName}}.Build())
	x.NoError(err)
	b, err := s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: r.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: h.GetId()}.Build(),
	}.Build())
	x.NoError(err)
	ref := rstr.BindingRef_builder{Id: b.GetId()}.Build()

	p := &patching{before: once(func(ctx context.Context) error {
		got, err := s.Ungated.Binding().Get(ctx, rstr.BindingGetRequest_builder{
			Ref: ref, Select: rstr.BindingSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return err
		}
		_, err = s.Ungated.Binding().Patch(ctx, rstr.BindingPatchRequest_builder{
			Ref: ref, Labels: map[string]string{"other": "theirs"}, DateUpdated: got.GetDateUpdated(),
		}.Build())
		return err
	})}
	x.NoError(provision.EnsureBinding(ctx, patchingOver(s, p), r.GetId(), h.GetId(), map[string]string{"mine": "yes"}))
	x.Equal(2, p.patches, "read again and patched again")

	got, err := s.Ungated.Binding().Get(ctx, rstr.BindingGetRequest_builder{
		Ref: ref, Select: rstr.BindingSelect_builder{Labels: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.Equal(map[string]string{"other": "theirs", "mine": "yes"}, got.GetLabels(), "the other writer's label is kept")
}

// TestARefusalOfAPatchThatIsNoLostVersionIsReturnedAsItIs: each helper's patch
// refused `FailedPrecondition` with the row's `date_updated` where it was is
// returned, after one patch.
func TestARefusalOfAPatchThatIsNoLostVersionIsReturnedAsItIs(t *testing.T) {
	ctx := t.Context()
	s := deployment(t)
	at := rstr.TenantRef_builder{Id: tenantCalled(t, s, "contoso")}.Build()
	h, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "scim"}.Build())
	require.NoError(t, err)
	r, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: at, Alias: "scim", Methods: []string{rstr.MeService_Get_FullMethodName}}.Build())
	require.NoError(t, err)
	_, err = s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: r.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: h.GetId()}.Build(),
	}.Build())
	require.NoError(t, err)

	for name, f := range map[string]func(s *cmd.Server) error{
		"a holder's label": func(s *cmd.Server) error {
			_, err := provision.Labelled(ctx, s, rstr.HolderRef_builder{Id: h.GetId()}.Build(), map[string]string{"mine": "yes"})
			return err
		},
		"a role's patch": func(s *cmd.Server) error {
			_, err := provision.EnsureRoleNamed(ctx, s, at, "scim", []string{rstr.HolderService_Get_FullMethodName}, nil)
			return err
		},
		"a binding's label": func(s *cmd.Server) error {
			return provision.EnsureBinding(ctx, s, r.GetId(), h.GetId(), map[string]string{"mine": "yes"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := &patching{before: refusedAsIs}
			err := f(patchingOver(s, p))
			require.Equal(t, codes.FailedPrecondition, status.Code(err), "%v", err)
			require.Equal(t, "a test in the patch did not hold", status.Convert(err).Message())
			require.Equal(t, 1, p.patches, "patched once")
		})
	}
}

// TestTwoInstallsOverTheWireAtOnceEachAnswerOrAreAbortedAndLeaveWhatOneLeaves:
// two `TenantService/Install` of one document in one tenant at the same
// moment, at the box. Over the wire an install is one attempt in one
// transaction ([provision.InstallAsked]): each answers, or is refused `Aborted` where it
// met the other's write, and never anything else; what is left is what one
// install leaves.
func TestTwoInstallsOverTheWireAtOnceEachAnswerOrAreAbortedAndLeaveWhatOneLeaves(t *testing.T) {
	ref := installingFor(t, nil)
	_, err := ref.atTheBox(t, "contoso", "loft", ref.erin)
	require.NoError(t, err)
	want := madeRows(t, ref.s, "contoso")

	runs := 5
	if v, err := strconv.Atoi(os.Getenv("ROSTER_TWO_INSTALLS_RUNS")); err == nil && v > 0 {
		runs = v
	}
	answered := map[string]int{}
	for i := range runs {
		t.Run(fmt.Sprintf("run %d", i), func(t *testing.T) {
			in := installingFor(t, nil)
			errs := [2]error{}
			start := make(chan struct{})
			var wg sync.WaitGroup
			for j := range 2 {
				wg.Go(func() {
					<-start
					_, errs[j] = in.atTheBox(t, "contoso", "loft", in.erin)
				})
			}
			close(start)
			wg.Wait()

			for _, err := range errs {
				answered[status.Code(err).String()]++
				if err != nil {
					require.Equal(t, codes.Aborted, status.Code(err), "%v", err)
				}
			}
			if errs[0] != nil && errs[1] != nil {
				// Both met the other's write, and neither was kept.
				_, err := in.atTheBox(t, "contoso", "loft", in.erin)
				require.NoError(t, err, "sent again")
			}
			require.Equal(t, want, madeRows(t, in.s, "contoso"), "what is left is what one install leaves")
		})
	}
	t.Logf("%d run(s): answered %v", runs, answered)
}

// appearing is a server whose holders' `Add` first makes, through the server
// under it, a holder of the same alias that holds nothing: a row that appears
// between an install's reading and its write.
type appearing struct {
	rstr.Server
	made int
}

func (s *appearing) Holder() rstr.HolderServiceServer { return appearingHolders{s.Server.Holder(), s} }

type appearingHolders struct {
	rstr.HolderServiceServer
	s *appearing
}

func (v appearingHolders) Add(ctx context.Context, r *rstr.HolderAddRequest) (*rstr.Holder, error) {
	if v.s.made == 0 {
		v.s.made++
		if _, err := v.HolderServiceServer.Add(ctx, rstr.HolderAddRequest_builder{Tenant: r.GetTenant(), Alias: r.GetAlias()}.Build()); err != nil {
			return nil, err
		}
	}

	return v.HolderServiceServer.Add(ctx, r)
}

// TestAnInstallOverTheWireThatMeetsASignIsAbortedAtOnceAndTheCommandStartsAgain:
// a holder of the app's name appears between an install's reading and its
// `Add`. Asked over the wire, the install is one attempt and is refused
// `Aborted` at once; asked by the command, it starts again from its reading,
// finds a holder that holds nothing, and answers.
func TestAnInstallOverTheWireThatMeetsASignIsAbortedAtOnceAndTheCommandStartsAgain(t *testing.T) {
	for _, v := range []struct {
		name string
		wire *provision.OverTheWire
	}{{"over the wire", &provision.OverTheWire{}}, {"the command", nil}} {
		t.Run(v.name, func(t *testing.T) {
			s := deployment(t)
			tenantCalled(t, s, "contoso")
			a := &appearing{Server: s.Ungated}
			_, release, err := provision.InstallAsked(t.Context(), &cmd.Server{Ungated: a}, AppInstall{Tenant: "contoso", Document: documentOf(t, boardDocument)}, v.wire)
			require.Equal(t, 1, a.made, "the holder appeared")
			if v.wire != nil {
				require.Equal(t, codes.Aborted, status.Code(err), "%v", err)
				require.Contains(t, status.Convert(err).Message(), "send it again")
				return
			}
			require.NoError(t, err)
			require.Equal(t, 1, release)
		})
	}
}

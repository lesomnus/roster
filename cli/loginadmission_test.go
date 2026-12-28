package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/login"
	"github.com/lesomnus/roster/login/admission"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

// Manual installs use the very list provision writes. An admission policy
// makes it depend on the tenant's stable identifier, including for a door
// serving only the tenants named in login.tenants.
func TestLoginAdmissionMethods(t *testing.T) {
	x := require.New(t)
	tenant := pdid.New(pd.TenantDomain).String()
	other := pdid.New(pd.TenantDomain).String()
	holder := pdid.New(pd.HolderDomain).String()
	path := filepath.Join(t.TempDir(), "roster.yaml")
	file := fmt.Sprintf(`login:
  enrol: invited
  admission:
    - tenant: %s
      holders: [%s]
      clients:
        - id: reports
          permission: /reports.Service/SignIn
    - tenant: %s
      clients: []
`, tenant, holder, other)
	x.NoError(os.WriteFile(path, []byte(file), 0o600))

	run := func(args ...string) (*cmd.Config, []string, error) {
		c := &cmd.Config{}
		k := Cmd(c)
		out := &bytes.Buffer{}
		k.Writer = out
		err := k.Run(t.Context(), append([]string{"--config", path, "login", "methods"}, args...))
		return c, strings.Fields(out.String()), err
	}

	const reaches = rstr.HolderService_Reaches_FullMethodName
	c, methods, err := run("--tenant-id", tenant)
	x.NoError(err)
	x.NoError(c.Login.Meant())
	x.Len(c.Login.Admission, 2)
	x.Equal([]string{holder}, c.Login.Admission[0].Holders)
	x.Equal([]admission.Client{{ID: "reports", Permission: "/reports.Service/SignIn"}}, c.Login.Admission[0].Clients)
	x.Equal(append(slices.Clone(LoginMethods), reaches), methods)
	_, methods, err = run("--tenants", "--tenant-id", tenant)
	x.NoError(err)
	x.Equal(append(LoginTenantMethods(""), reaches), methods)
	for _, id := range []string{other, pdid.New(pd.TenantDomain).String()} {
		_, methods, err = run("--tenant-id", id)
		x.NoError(err)
		x.Equal(LoginMethods, methods)
	}
	for _, args := range [][]string{nil, {"--tenants"}, {"--tenant-id", holder}, {"--tenant-id", "alias"}} {
		_, _, err := run(args...)
		x.ErrorContains(err, "--tenant-id")
	}

	// A split deployment can put the same block in the environment.
	x.NoError(os.WriteFile(path, []byte("{}\n"), 0o600))
	t.Setenv("ROSTER_LOGIN_ADMISSION", fmt.Sprintf(`[{"tenant":%q,"holders":[%q],"clients":[{"id":"reports","permission":"/reports.Service/SignIn"}]}]`, tenant, holder))
	env, methods, err := run("--tenant-id", tenant)
	x.NoError(err)
	x.Equal(c.Login.Admission[:1], env.Login.Admission)
	x.Contains(methods, reaches)
}

func TestLoginAdmissionIsCheckedBeforeUse(t *testing.T) {
	x := require.New(t)
	path := filepath.Join(t.TempDir(), "roster.yaml")
	dir := filepath.Join(t.TempDir(), "keys")
	file := fmt.Sprintf("login:\n  admission:\n    - tenant: %s\n      holders: []\n", pdid.New(pd.TenantDomain))
	x.NoError(os.WriteFile(path, []byte(file), 0o600))

	const field = "login.admission[0].holders"
	for _, args := range [][]string{
		{"methods"}, {"provision", "--out", dir}, {"doctor"},
		{"serve", "--deployment-key", "rk_test", "--hydra", "http://hydra.example", "--roster", "roster.example:443"},
	} {
		c := &cmd.Config{}
		err := Cmd(c).Run(t.Context(), append([]string{"--config", path, "login"}, args...))
		x.ErrorContains(err, field, "%v", args)
		x.ErrorContains(c.Login.Meant(), field)
	}
	x.NoDirExists(dir, "a rejected policy should not touch the key directory")

	// A split data plane may complete a tenant's first Host, even when
	// login.addr is absent and the Login App runs in another process.
	c, _ := initialised(t)
	c.Login.Admission = []admission.Policy{}
	_, err := unnamed(t.Context(), c)
	x.ErrorContains(err, "login.admission")
}

func TestLoginAdmissionIsGrantedOnlyWhereTheLoginAppChecksAClient(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	c, _ := initialised(t)
	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	tenant := tenantCalled(t, s, "acme")
	other := tenantCalled(t, s, "contoso")
	late := tenantCalled(t, s, "later")
	answersAt(t, s, tenant, "acme.example")
	answersAt(t, s, other, "contoso.example")

	policy := func(id []byte) admission.Policy {
		at, err := pdid.From(id)
		x.NoError(err)
		return admission.Policy{Tenant: at.String(), Clients: []admission.Client{{ID: "reports", Permission: "/reports.Service/SignIn"}}}
	}
	c.Login.Admission = []admission.Policy{policy(tenant), policy(late)}
	x.NoError(Cmd(&c).Run(ctx, []string{"login", "provision", "--out", t.TempDir()}))

	const reaches = rstr.HolderService_Reaches_FullMethodName
	check := func(name string, allowed bool) {
		t.Helper()
		role := roleIn(t, s, name, provisioned)
		x.NotNil(role)
		want := slices.Clone(LoginMethods)
		if allowed {
			want = append(want, reaches)
		}
		x.ElementsMatch(want, role.GetMethods(), name)
	}
	check("acme", true)
	check("contoso", false)
	keys, err := s.Control.Ungated.ApiKey().List(ctx, rstr.ApiKeyListRequest_builder{}.Build())
	x.NoError(err)
	x.Len(keys.GetItems(), 1)
	x.ElementsMatch(LoginResolving, keys.GetItems()[0].GetMethods())
	x.NotContains(login.Methods, reaches)

	// First Host after provision. The account app has its own nomination.
	_, _, err = provisionAccount(ctx, s, "", "")
	x.NoError(err)
	x.NoError(completes(s, c))
	answersAt(t, s, late, "later.example")
	check("later", true)
	otherRole := roleIn(t, s, "later", accountProvisioned)
	x.NotNil(otherRole)
	x.NotContains(otherRole.GetMethods(), reaches)

	// A restart with a changed policy takes the grant back too.
	c.Login.Admission = []admission.Policy{policy(other)}
	c.Login.Roster = "roster.example:443"
	lc, _, err := loginApp(ctx, &c, nil, s)
	x.NoError(err)
	x.Equal(c.Login.Admission, lc.Admission)
	check("acme", false)
	check("later", false)
	check("contoso", true)
}

func TestLoginAdmissionWarnsOfStaleIdentifiersWhenProvisioning(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := deployment(t)
	tenant, err := pdid.From(tenantCalled(t, s, "acme"))
	x.NoError(err)
	holder := func(id []byte) string {
		h, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Id: id}.Build(), Alias: "someone",
		}.Build())
		x.NoError(err)
		who, err := pdid.From(h.GetId())
		x.NoError(err)
		return who.String()
	}
	policies := []admission.Policy{
		{Tenant: pdid.New(pd.TenantDomain).String(), Holders: []string{pdid.New(pd.HolderDomain).String()}},
		{Tenant: tenant.String(), Holders: []string{
			holder(tenant.Bytes()), pdid.New(pd.HolderDomain).String(),
		}},
	}
	var warnings []string
	x.NoError(checkAdmissionRows(ctx, s, policies, func(_ context.Context, skipped bool, msg string) {
		x.True(skipped)
		warnings = append(warnings, msg)
	}))
	x.Len(warnings, 3)
	x.Contains(warnings[0], "login.admission[0].tenant")
	x.Contains(warnings[1], "login.admission[0].holders[0]")
	x.Contains(warnings[2], "login.admission[1].holders[1]")
}

// A holder in another tenant cannot match this policy, even if the intended
// tenant has yet to be created. Reject it before replacing a working key.
func TestLoginAdmissionRejectsAnotherTenantsHolderBeforeRotation(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	c, _ := initialised(t)
	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	tenant, err := pdid.From(tenantCalled(t, s, "acme"))
	x.NoError(err)
	other := tenantCalled(t, s, "contoso")
	holder, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: other}.Build(), Alias: "someone",
	}.Build())
	x.NoError(err)
	who, err := pdid.From(holder.GetId())
	x.NoError(err)

	dir := t.TempDir()
	provision := func() error {
		return Cmd(&c).Run(ctx, []string{"login", "provision", "--out", dir})
	}
	x.NoError(provision())
	key := func() ([]byte, []byte) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, provisioned+".key"))
		x.NoError(err)
		keys, err := s.Control.Ungated.ApiKey().List(ctx, rstr.ApiKeyListRequest_builder{}.Build())
		x.NoError(err)
		x.Len(keys.GetItems(), 1)

		return data, keys.GetItems()[0].GetId()
	}
	before, id := key()
	c.Login.Roster = "roster.example:443"
	c.Login.Hydra.Admin = "http://127.0.0.1:0"
	const problem = "login.admission[0].holders[0]: this holder belongs to another tenant"
	for _, target := range []pdid.Id{tenant, pdid.New(pd.TenantDomain)} {
		c.Login.Admission = []admission.Policy{{Tenant: target.String(), Holders: []string{who.String()}}}
		x.ErrorContains(provision(), problem)
		_, _, err := loginApp(ctx, &c, nil, s)
		x.ErrorContains(err, problem)
		x.ErrorContains(Cmd(&c).Run(ctx, []string{"login", "doctor"}), problem)
		after, current := key()
		x.True(bytes.Equal(before, after), "the deployment key file changed")
		x.Equal(id, current, "the key was replaced on the control plane")
	}
}

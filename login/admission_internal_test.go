package login

import (
	"bytes"
	"errors"
	"log"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/rstr"
)

func TestAdmissionRejectsAMismatchedSubjectEvenAtAnUnrestrictedHost(t *testing.T) {
	a, at, grants, _ := admissionWatcher(t)
	other := pdid.New(1)
	for _, tc := range []struct {
		host, home, who pdid.Id
	}{
		{other, at.tenant, at.holder},
		{at.tenant, other, at.holder},
		{at.tenant, pdid.Nil, at.holder},
		{at.tenant, at.tenant, pdid.None(2)},
		{at.tenant, at.tenant, other},
	} {
		me := rstr.MeGetResponse_builder{Id: tc.who.Bytes(), Tenant: tc.home.Bytes()}.Build()
		ok, err := a.admits(t.Context(), tc.host, me, "wiki", "login")
		require.Error(t, err)
		require.False(t, ok)
	}
	require.Zero(t, grants.asked)
}

func TestAdmissionLogsTheDecisionWithoutGrantsOrClaims(t *testing.T) {
	x := require.New(t)
	a, at, grants, _ := admissionWatcher(t)
	var lines bytes.Buffer
	was, out, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(was)
		log.SetOutput(out)
		log.SetFlags(flags)
	})
	slog.SetDefault(slog.New(slog.NewTextHandler(&lines, nil)))
	me := rstr.MeGetResponse_builder{
		Id: at.holder.Bytes(), Tenant: at.tenant.Bytes(), Alias: "private-alias",
	}.Build()
	grants.methods = [][]string{{"/login.Wiki/*", "/private.Group/Member"}, nil}
	ok, err := a.admits(t.Context(), at.tenant, me, "wiki", "login")
	x.NoError(err)
	x.True(ok)
	x.Contains(lines.String(), "tenant="+at.tenant.String())
	x.Contains(lines.String(), "holder="+at.holder.String())
	x.Contains(lines.String(), "client=wiki stage=login decision=allowed")

	ok, err = a.admits(t.Context(), at.tenant, me, "wiki", "consent")
	x.NoError(err)
	x.False(ok)
	x.Contains(lines.String(), "stage=consent decision=denied")

	grants.err = errors.New("private lookup details")
	ok, err = a.admits(t.Context(), at.tenant, me, "wiki", "login")
	x.Error(err)
	x.NotContains(err.Error(), "private")
	x.False(ok)
	x.Contains(lines.String(), "stage=login decision=unavailable")
	x.NotContains(lines.String(), "private")
	x.NotContains(lines.String(), "/login.Wiki")
}

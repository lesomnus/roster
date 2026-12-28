package ldap_test

import (
	"sync/atomic"
	"testing"
	"time"

	goldap "github.com/go-ldap/ldap/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/ldap"
	"github.com/lesomnus/roster/rstr"
)

// Both deadlines fall inside the same ordinary recheck interval. The
// directory clock alone reaches them, so only reading the stored expiry
// on a bind and again on extension can produce these results.
func TestAnLDAPBindRechecksAtTheHoldersExpiry(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	v := d.binder(t, "shortvisit")
	expire := func(end time.Time) {
		t.Helper()
		ref := rstr.HolderRef_builder{Id: v.id}.Build()
		current, err := d.s.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		_, err = d.s.Ungated.Holder().Schedule(t.Context(), rstr.HolderScheduleRequest_builder{
			Ref: ref, DateUpdated: current.GetDateUpdated(), DateExpired: timestamppb.New(end),
		}.Build())
		x.NoError(err)
	}
	first := time.Now().UTC().Truncate(time.Microsecond).Add(time.Minute)
	last := first.Add(time.Minute)
	expire(first)
	var now atomic.Int64
	now.Store(first.UnixMicro() - 1)
	addr := d.directoryOn(t, ldap.BindEither, func(c *ldap.Config) {
		c.Now = func() time.Time { return time.UnixMicro(now.Load()) }
	}, nil)
	a, b := clientOf(t, addr), clientOf(t, addr)
	x.NoError(a.Bind(v.dn, password))
	x.NoError(b.Bind(v.dn, v.key))
	expire(last)
	now.Store(first.UnixMicro())
	x.NoError(unit(a))
	x.NoError(unit(b))
	now.Store(last.UnixMicro())
	for _, c := range []*goldap.Conn{a, b} {
		x.Equal(uint16(goldap.LDAPResultInsufficientAccessRights), codeOf(t, unit(c)))
	}
	x.Equal(uint16(goldap.LDAPResultInvalidCredentials), codeOf(t, a.Bind(v.dn, password)))
	x.Equal(uint16(goldap.LDAPResultInvalidCredentials), codeOf(t, b.Bind(v.dn, v.key)))
}

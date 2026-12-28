package cli

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

// TestSyncWatchSaysATenantsNamesChangedAsAboutNobody: an event about nobody
// -- a tenant whose names changed -- is printed with `-` where who would be,
// the tenant and the word, and nothing after; one about somebody is as it was,
// with only the stamps that are set.
func TestSyncWatchSaysATenantsNamesChangedAsAboutNobody(t *testing.T) {
	x := require.New(t)
	tn, who := pdid.New(pd.TenantDomain), pdid.New(pd.HolderDomain)
	at := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

	x.Equal("-\t"+tn.String()+"\tnames", syncLine(app.SyncEvent_builder{
		Tenant: tn.Bytes(), Reason: app.SyncReason_SYNC_REASON_NAMES, DateSent: timestamppb.New(at),
	}.Build()))
	x.Equal(who.String()+"\t"+tn.String()+"\tsuspended\tdisabled=2026-12-15T09:00:00Z", syncLine(app.SyncEvent_builder{
		Holder: who.Bytes(), Tenant: tn.Bytes(), Reason: app.SyncReason_SYNC_REASON_SUSPENDED, DateDisabled: timestamppb.New(at),
	}.Build()))
}

func TestSyncWatchShowsBothBoundsOfAnAccountWindow(t *testing.T) {
	tn, who := pdid.New(pd.TenantDomain), pdid.New(pd.HolderDomain)
	at := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	v := app.SyncEvent_builder{
		Holder: who.Bytes(), Tenant: tn.Bytes(), Reason: app.SyncReason_SYNC_REASON_WINDOW,
		DateStarted: timestamppb.New(at), DateExpired: timestamppb.New(at.Add(time.Microsecond)),
	}.Build()
	require.Equal(t, who.String()+"\t"+tn.String()+"\twindow\tstarted=2027-01-01T00:00:00Z\texpired=2027-01-01T00:00:00.000001Z", syncLine(v))
}

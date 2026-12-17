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

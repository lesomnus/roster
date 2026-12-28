package account_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/rstr"
)

// The same provider can vouch for somebody after roster stops serving
// them. Neither their subject nor a verified address may enrol a new holder.
func TestAnArrivalOutsideItsWindowNeverEnrolsAgain(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Enrolling())
	ctx := t.Context()
	proved(t, d, d.erin, "erin@contoso.com")
	ref := rstr.HolderRef_builder{Id: d.erin}.Build()
	put := func(start, end *timestamppb.Timestamp) {
		t.Helper()
		current, err := d.ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		_, err = d.ungated.Holder().Schedule(ctx, rstr.HolderScheduleRequest_builder{
			Ref: ref, DateUpdated: current.GetDateUpdated(),
			DateStarted: start, DateExpired: end, Clear: start == nil && end == nil,
		}.Build())
		x.NoError(err)
	}
	conn, err := grpc.NewClient(d.grpc, grpc.WithTransportCredentials(insecure.NewCredentials()))
	x.NoError(err)
	t.Cleanup(func() { conn.Close() })
	as := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+d.tokens["contoso"])
	accept := func() error {
		_, err := rstr.NewVouchServiceClient(conn).Accept(as, rstr.VouchAcceptRequest_builder{
			Claim:   rstr.VouchClaim_builder{Tenant: d.contoso.Bytes(), Provider: "example", Subject: "3001"}.Build(),
			Methods: []string{rstr.MeService_Get_FullMethodName},
		}.Build())
		return err
	}
	x.NoError(accept())
	before := d.people(t)
	d.idp.Claims = map[string]any{"email": "erin@contoso.com", "email_verified": true}
	check := func() {
		t.Helper()
		x.Equal(codes.PermissionDenied, status.Code(accept()))
		for _, connection := range []string{"example", "other"} {
			d.idp.Subject = "3001"
			code, body := d.browser(t, "contoso.test").do(t, http.MethodGet, "/login?connection="+connection, "", nil)
			x.Equal(http.StatusForbidden, code, body)
			x.Contains(body, "not available for sign-in")
		}
		x.Equal(before, d.people(t))
		ids, err := d.ungated.Identity().List(ctx, rstr.IdentityListRequest_builder{
			Filters: []*rstr.IdentityFilter{rstr.IdentityFilter_builder{Holder: ref}.Build()},
		}.Build())
		x.NoError(err)
		x.Len(ids.GetItems(), 1)
		x.Equal("example", ids.GetItems()[0].GetProvider())
	}
	put(timestamppb.New(time.Now().Add(time.Hour)), nil)
	check()
	put(nil, timestamppb.New(time.Now().Add(-time.Hour)))
	check()
	put(nil, nil)
	x.NoError(accept())
}

// Move only the expiry, just as the clock passing a scheduled cutoff
// invalidates an attempt without changing the holder's sign-out stamp.
func TestAnExpiredWindowStopsASecondFactorSetupAlreadyUnderway(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	ctx := t.Context()
	password(t, d)
	_, err := d.ungated.Tenant().Patch(ctx, rstr.TenantPatchRequest_builder{
		Ref:    rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(),
		Config: rstr.TenantConfig_builder{SecondFactor: true}.Build(), DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	b := d.browser(t, "contoso.test")
	json := func(r *http.Request) { r.Header.Set("Content-Type", "application/json") }
	code, body := b.do(t, http.MethodPost, "/session", `{"alias":"erin","password":"correct horse battery staple"}`, json)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"enrol":["totp"]`)
	_, err = d.ungated.Holder().Patch(ctx, rstr.HolderPatchRequest_builder{
		Ref: rstr.HolderRef_builder{Id: d.erin}.Build(), DateUpdatedForce: proto.Bool(true),
		DateExpired: timestamppb.New(time.Now().Add(-time.Second)),
	}.Build())
	x.NoError(err)
	code, body = b.do(t, http.MethodPost, "/session/enrol", `{"kind":"totp"}`, json)
	x.Equal(http.StatusUnauthorized, code, body)
	x.NotContains(body, "otpauth://")
}

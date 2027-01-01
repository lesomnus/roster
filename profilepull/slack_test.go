package profilepull

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/rstr"
)

func TestSlackSyncResolvesTheChosenWorkspaceOncePerHolder(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	tenant := rstr.Tenant_builder{Id: []byte("tenant"), Config: rstr.TenantConfig_builder{
		Profile: rstr.TenantProfile_builder{PersonalTypes: []string{"slack"}}.Build(),
	}.Build()}.Build()
	holder := rstr.Holder_builder{Tenant: tenant, Id: []byte("holder")}.Build()
	mail := rstr.Email_builder{Holder: holder, TenantId: tenant.GetId(), Id: []byte("verified"), Address: "user@example.org", DateVerified: timestamppb.Now()}.Build()
	newProvider := func(secret string) *rstr.ProfileProvider {
		id := uuid.New()
		return rstr.ProfileProvider_builder{Id: id[:], Tenant: tenant, Spec: rstr.ProfileProviderSpec_builder{Kind: "slack", SlackSecretRef: secret}.Build()}.Build()
	}
	first, second, personal := newProvider("env:FIRST"), newProvider("env:SECOND"), newProvider("")
	personal.SetOwner(holder)
	personal.GetSpec().SetSlackProvider(uuid.UUID(second.GetId()).String())
	providers := []*rstr.ProfileProvider{personal, first, second}
	rows := map[string]*rstr.ProfileSource{}
	event := false
	conn := directory{read: func(method string, in any) proto.Message {
		switch method {
		case rstr.TenantService_Get_FullMethodName:
			return tenant
		case rstr.HolderService_List_FullMethodName:
			return rstr.HolderListResponse_builder{Items: []*rstr.Holder{holder}}.Build()
		case rstr.ProfileProviderService_List_FullMethodName:
			x.False(event)
			return rstr.ProfileProviderListResponse_builder{Items: providers}.Build()
		case rstr.ProfileProviderService_Get_FullMethodName:
			x.True(event)
			x.Equal(second.GetId(), in.(*rstr.ProfileProviderGetRequest).GetRef().GetId())
			return second
		case rstr.EmailService_List_FullMethodName:
			return rstr.EmailListResponse_builder{Items: []*rstr.Email{mail}}.Build()
		case rstr.ProfileSourceService_List_FullMethodName:
			if !event {
				return new(rstr.ProfileSourceListResponse)
			}
			filter := in.(*rstr.ProfileSourceListRequest).GetFilters()[0]
			x.Equal(tenant.GetId(), filter.GetTenantId())
			x.Equal("T2", filter.GetWorkspace())
			x.Equal("U1", filter.GetSubject())
			return rstr.ProfileSourceListResponse_builder{Items: []*rstr.ProfileSource{
				rows[string(personal.GetId())], rows[string(second.GetId())],
			}}.Build()
		case rstr.ProfileSourceService_Add_FullMethodName:
			q := in.(*rstr.ProfileSourceAddRequest)
			for _, p := range providers {
				if q.GetProvider().Picks(p) {
					row := rstr.ProfileSource_builder{Id: p.GetId(), TenantId: tenant.GetId(), Holder: holder, Provider: p, Workspace: q.GetWorkspace(), Subject: q.GetSubject(), AnchorId: q.GetAnchorId(), Values: q.GetValues(), DateUpdated: timestamppb.Now()}.Build()
					rows[string(p.GetId())] = row
					return row
				}
			}
		case rstr.ProfileSourceService_Patch_FullMethodName:
			q := in.(*rstr.ProfileSourcePatchRequest)
			old := rows[string(q.GetRef().GetId())]
			x.Equal(old.GetDateUpdated().AsTime(), q.GetDateUpdated().AsTime())
			old.SetValues(q.GetValues())
			return old
		}
		t.Fatalf("unexpected call %s", method)
		return nil
	}}
	calls := map[string]int{}
	makeWorker := func() *worker {
		w := (&Job{Secret: func(ref string) (string, error) {
			switch ref {
			case "env:FIRST":
				return "T1", nil
			case "env:SECOND":
				return "T2", nil
			}
			t.Fatalf("unexpected credential reference")
			return "", nil
		}}).worker(conn)
		w.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			team := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			calls[team]++
			name := team
			if event {
				x.Equal("T2", team)
				x.Equal("/api/users.info", r.URL.Path)
				name = "Changed"
			} else {
				x.Equal("/api/users.lookupByEmail", r.URL.Path)
			}
			return answer(200, fmt.Sprintf(`{"ok":true,"user":{"id":"U1","team_id":%q,"profile":{"email":"user@example.org","display_name":%q,"title":"Manager"}}}`, team, name)), nil
		})
		return w
	}
	result, err := makeWorker().run(ctx, "acme")
	x.NoError(err)
	x.Equal(3, result.Updated)
	x.Equal(map[string]int{"T1": 1, "T2": 1}, calls)
	mine := rows[string(personal.GetId())]
	x.Equal("T2", mine.GetWorkspace())
	x.Equal("T2", mine.GetValues().GetDisplayName())
	x.Empty(mine.GetValues().GetTitle())
	event = true
	result, err = makeWorker().member(ctx, "acme", "T2", "U1")
	x.NoError(err)
	x.Equal(2, result.Updated)
	x.Equal(map[string]int{"T1": 1, "T2": 2}, calls)
	x.Equal("Changed", mine.GetValues().GetDisplayName())
	x.Empty(mine.GetValues().GetTitle())
	x.Equal("Manager", rows[string(second.GetId())].GetValues().GetTitle())
	x.Equal("T1", rows[string(first.GetId())].GetValues().GetDisplayName())
}

func TestSlackProviderRequiresAnAvailableSharedSourceInTheSameTenant(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	tenant := rstr.Tenant_builder{Id: []byte("tenant")}.Build()
	holder := rstr.Holder_builder{Tenant: tenant, Id: []byte("holder")}.Build()
	id := uuid.MustParse("1a000000-0000-4000-8000-000000000001")
	shared := rstr.ProfileProvider_builder{Id: id[:], Tenant: tenant, Spec: rstr.ProfileProviderSpec_builder{Kind: "slack", SlackSecretRef: "env:WORK"}.Build()}.Build()
	mine := rstr.ProfileProvider_builder{Tenant: tenant, Owner: holder, Spec: rstr.ProfileProviderSpec_builder{Kind: "slack", SlackProvider: id.String()}.Build()}.Build()
	w := worker{tenant: tenant, shared: map[string]*rstr.ProfileProvider{string(id[:]): shared}}
	resolve := func() *rstr.ProfileProvider {
		p, err := w.slackProvider(ctx, holder, mine)
		x.NoError(err)
		return p
	}
	x.Same(shared, resolve())
	for _, target := range []string{"", "other", uuid.Nil().String(), strings.ToUpper(id.String()), uuid.New().String()} {
		mine.GetSpec().SetSlackProvider(target)
		x.Nil(resolve())
	}
	mine.GetSpec().SetSlackProvider(id.String())
	for _, change := range []func(*rstr.ProfileProvider){
		func(p *rstr.ProfileProvider) { p.SetTenant(rstr.Tenant_builder{Id: []byte("other")}.Build()) },
		func(p *rstr.ProfileProvider) { p.SetOwner(holder) },
		func(p *rstr.ProfileProvider) { p.SetDateErased(timestamppb.Now()) },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetKind("github") },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetSlackSecretRef("") },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetSlackSecretRef("unsafe") },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetSlackProvider(id.String()) },
	} {
		p := proto.CloneOf(shared)
		change(p)
		w.shared[string(id[:])] = p
		x.Nil(resolve())
	}
	mine.SetOwner(rstr.Holder_builder{Id: []byte("other")}.Build())
	_, err := w.slackProvider(ctx, holder, mine)
	x.ErrorIs(err, errProvider)
}

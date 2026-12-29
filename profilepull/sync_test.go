package profilepull

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/rstr"
)

// Use the generated clients, answering only the reads a source needs.
type directory struct {
	grpc.ClientConnInterface
	read func(string, any) proto.Message
}

func (d directory) Invoke(ctx context.Context, method string, in, out any, opts ...grpc.CallOption) error {
	proto.Merge(out.(proto.Message), d.read(method, in))
	return nil
}

func TestSlackUsesOnlyThePinnedVerifiedRowAcrossPages(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	tenant := rstr.Tenant_builder{Id: []byte("tenant")}.Build()
	h := rstr.Holder_builder{Tenant: tenant, Id: []byte("person")}.Build()
	mail := func(id, address string, day int64) *rstr.Email {
		v := rstr.Email_builder{Holder: h, TenantId: tenant.GetId(), Id: []byte(id), Address: address}.Build()
		if day != 0 {
			v.SetDateVerified(timestamppb.New(time.Unix(day, 0)))
		}
		return v
	}
	personal := mail("first", "user@personal.example", 1)
	work := mail("work", "user@work.example", 2)
	later := mail("later", "user2@work.example", 3)
	pending := mail("pending", "user3@work.example", 0)
	w := worker{tenant: tenant, domain: "work.example"}
	w.conn = directory{read: func(method string, in any) proto.Message {
		x.Equal(rstr.EmailService_List_FullMethodName, method)
		req := in.(*rstr.EmailListRequest)
		x.Equal(h.GetId(), req.GetFilters()[0].GetHolder().GetId())
		if req.GetAfter() == "" {
			return rstr.EmailListResponse_builder{Items: []*rstr.Email{later, pending, personal}, Next: "last"}.Build()
		}
		x.Equal("last", req.GetAfter())
		return rstr.EmailListResponse_builder{Items: []*rstr.Email{work}}.Build()
	}}
	got, err := w.email(ctx, h, nil)
	x.NoError(err)
	x.Equal(work.GetId(), got.GetId())
	got, err = w.email(ctx, h, later.GetId())
	x.NoError(err)
	x.Equal(later.GetId(), got.GetId())
	w.domain = ""
	got, err = w.email(ctx, h, nil)
	x.NoError(err)
	x.Equal(personal.GetId(), got.GetId())
	work.ClearDateVerified()
	got, err = w.email(ctx, h, work.GetId())
	x.NoError(err)
	x.Nil(got)
	later.SetTenantId([]byte("unrelated"))
	_, err = w.email(ctx, h, nil)
	x.ErrorIs(err, errRead)
}

func TestPersonalSourcesCannotSelectOtherCredentialsOrOtherAccounts(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	tenant := rstr.Tenant_builder{Id: []byte("tenant"), Config: rstr.TenantConfig_builder{
		Profile: rstr.TenantProfile_builder{PersonalTypes: []string{"github", "slack"}, SlackSecretRef: "env:WORK"}.Build(),
	}.Build()}.Build()
	h := rstr.Holder_builder{Tenant: tenant, Id: []byte("person")}.Build()
	p := rstr.ProfileProvider_builder{Tenant: tenant, Id: []byte("provider"), Owner: h, Spec: rstr.ProfileProviderSpec_builder{
		Kind: "slack", SlackSecretRef: "env:OTHER",
	}.Build()}.Build()
	w := worker{tenant: tenant, limited: map[string]bool{}}
	_, err := w.fetch(ctx, h, p, nil)
	x.ErrorIs(err, errProvider)
	p.SetSpec(rstr.ProfileProviderSpec_builder{Kind: "github", Connection: "alternate"}.Build())
	_, err = w.fetch(ctx, h, p, nil)
	x.ErrorIs(err, errProvider)
	p.GetSpec().SetConnection("")
	issuer := "https://github.com"
	identity := rstr.Identity_builder{Holder: h, TenantId: tenant.GetId(), Id: []byte("row"), Provider: "github", Subject: "42"}.Build()
	linked := []*rstr.Identity{identity}
	w.conn = directory{read: func(method string, in any) proto.Message {
		switch method {
		case rstr.ConnectionService_Get_FullMethodName:
			c := rstr.Connection_builder{Tenant: tenant, Name: "github", Issuer: issuer}.Build()
			x.True(in.(*rstr.ConnectionGetRequest).GetRef().Picks(c))
			return c
		case rstr.IdentityService_List_FullMethodName:
			x.Equal(h.GetId(), in.(*rstr.IdentityListRequest).GetFilters()[0].GetHolder().GetId())
			return rstr.IdentityListResponse_builder{Items: linked}.Build()
		}
		t.Fatalf("unexpected call %q", method)
		return nil
	}}
	calls := 0
	w.client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		x.Equal("https://api.github.com/user/42", r.URL.String())
		calls++
		return answer(200, `{"id":42,"type":"User","name":"Kim"}`), nil
	})}
	ob, err := w.fetch(ctx, h, p, nil)
	x.NoError(err)
	x.Equal(identity.GetId(), ob.anchor)
	old := rstr.ProfileSource_builder{Subject: ob.subject, Workspace: ob.workspace, AnchorId: ob.anchor}.Build()
	missing := func() {
		ob, err := w.fetch(ctx, h, p, old)
		x.NoError(err)
		x.Nil(ob)
	}
	issuer = "https://another.example"
	missing()
	issuer = "https://github.com"
	identity.SetSubject("84")
	missing()
	identity.SetSubject("42")
	identity.SetId([]byte("new-link"))
	missing()
	linked = nil
	missing()
	x.Equal(1, calls)
}

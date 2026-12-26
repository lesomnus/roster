package relay

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/person"
	rstr "github.com/lesomnus/roster/rstr"
)

// ApiKeys is `roster.ApiKeyService` for the person signed in: the keys they
// have for this app, listed (`List`), read (`Get`) and ended (`Revoke`). Every
// other method is `Unimplemented`. Whatever was selected, no answer holds a
// key's `secret`, nor anything of its holder but their identifier, or of its app
// but its identifier and alias.
func (r *Relay) ApiKeys() rstr.ApiKeyServiceServer {
	return &apiKeys{r: r, keys: rstr.NewApiKeyServiceClient(r.conn)}
}

type apiKeys struct {
	rstr.UnimplementedApiKeyServiceServer

	r    *Relay
	keys rstr.ApiKeyServiceClient
}

// List is the person's keys for this app. Each filter is given both, and a
// request with none is given one.
//
// A filter naming anybody but the person by their identifier is refused rather
// than answered with the person's own, which is roster's rule for somebody who
// lists keys: an answer about someone who was not asked about reads as theirs.
// A filter's `app` is set whatever it named, since this answers for one app and
// nothing else could be meant.
//
// The app is named by its alias in the person's tenant, which is what
// [Config.Who] answered, and where it answered none what the person's own row
// says ([apiKeys.tenantOf]).
//
// Each key roster answers is then compared with the person and the app, as
// `Get` compares one, since a filter holds only where roster read it. One that
// is not theirs, or not for this app, and nothing is answered, neither a key nor
// a cursor: it is [ErrUnreachable], and the app's log says why.
func (s *apiKeys) List(ctx context.Context, req *rstr.ApiKeyListRequest) (*rstr.ApiKeyListResponse, error) {
	holder, tenant, err := s.r.person(ctx)
	if err != nil {
		return nil, err
	}

	req = proto.CloneOf(req)
	fs := req.GetFilters()
	if len(fs) == 0 {
		fs = []*rstr.ApiKeyFilter{{}}
	}
	for _, f := range fs {
		if err := themselves(holder, f.GetHolder(), "holder: these are the keys of whoever is signed in"); err != nil {
			return nil, err
		}
	}
	if tenant.IsZero() {
		if tenant, err = s.tenantOf(ctx, holder); err != nil {
			return nil, err
		}
	}
	for _, f := range fs {
		f.SetHolder(rstr.HolderRef_builder{Id: holder.Bytes()}.Build())
		f.SetApp(rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Alias:  proto.String(s.r.app),
			Tenant: rstr.TenantRef_builder{Id: tenant.Bytes()}.Build(),
		}.Build()}.Build())
	}
	req.SetFilters(fs)
	req.SetSelect(narrowed(req.GetSelect()))

	res, err := ask(ctx, s.r, s.keys.List, req)
	if err != nil {
		return nil, err
	}
	for _, v := range res.GetItems() {
		if !s.theirs(v, holder) {
			return nil, failed(ctx, "roster answered a list of one person's keys for this app with a key that is not theirs, or not this app's", fmt.Errorf(
				"app %q: roster did not read the filter this build sent, so this app and the roster it calls are not of one wire (an app moves its pin with the roster it calls); nothing was answered", s.r.app))
		}
		v.SetSecret(nil)
	}

	return res, nil
}

// tenantOf is the person's own tenant as roster's row says it, for an app whose
// [Config.Who] does not: the read [Relay.Holders] makes, kept for `person.Kept`.
// `person`'s errors are the answer as they are, but for nobody: a list asked of
// no tenant would be one of nothing, which reads as somebody with no keys, so
// it is [ErrUnreachable], and the app's log says what the app is to do.
func (s *apiKeys) tenantOf(ctx context.Context, holder pdid.Id) (pdid.Id, error) {
	p, err := s.r.people.Of(ctx, holder)
	if err != nil && !errors.Is(err, person.ErrNoPerson) {
		return pdid.Nil, err
	}
	if err == nil && p.Tenant.IsZero() {
		err = errors.New("their row says no tenant")
	}
	if err != nil {
		return pdid.Nil, failed(ctx, "Config.Who answered no tenant, and roster answers nothing about the person signed in, so either the app says the tenant or it holds HolderService/Get across the tenant", err)
	}

	return p.Tenant, nil
}

// Get is one of the person's keys for this app, by its identifier.
func (s *apiKeys) Get(ctx context.Context, req *rstr.ApiKeyGetRequest) (*rstr.ApiKey, error) {
	holder, _, err := s.r.person(ctx)
	if err != nil {
		return nil, err
	}

	return s.read(ctx, holder, req.GetRef(), req.GetSelect())
}

// Revoke ends one of the person's keys for this app, by its identifier. It is
// read first, since roster ends any key for this app at the app's word.
func (s *apiKeys) Revoke(ctx context.Context, req *rstr.ApiKeyRevokeRequest) (*rstr.ApiKeyRevokeResponse, error) {
	holder, _, err := s.r.person(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.read(ctx, holder, req.GetRef(), rstr.ApiKeySelect_builder{}.Build()); err != nil {
		return nil, err
	}

	return ask(ctx, s.r, s.keys.Revoke, rstr.ApiKeyRevokeRequest_builder{
		Ref: rstr.ApiKeyRef_builder{Id: req.GetRef().GetId()}.Build(),
	}.Build())
}

// noKey is a key that is not the person's, not for this app, or not there, and
// says no which. In roster's own words for the last.
func noKey() error { return status.Error(codes.NotFound, "ApiKey not found") }

// read is the key `ref` names where it is `holder`'s and for this app, with
// what `sel` asks for of the key and the two things that say so.
func (s *apiKeys) read(ctx context.Context, holder pdid.Id, ref *rstr.ApiKeyRef, sel *rstr.ApiKeySelect) (*rstr.ApiKey, error) {
	if !ref.HasId() {
		return nil, status.Error(codes.InvalidArgument, "ref: a key is named here by its identifier")
	}

	v, err := ask(ctx, s.r, s.keys.Get, rstr.ApiKeyGetRequest_builder{Ref: ref, Select: narrowed(sel)}.Build())
	if status.Code(err) == codes.NotFound {
		return nil, noKey()
	}
	if err != nil {
		return nil, err
	}
	if !s.theirs(v, holder) {
		return nil, noKey()
	}
	v.SetSecret(nil)

	return v, nil
}

// theirs is whether a key read with [narrowed] is `holder`'s and for this app,
// by what its own row says.
func (s *apiKeys) theirs(v *rstr.ApiKey, holder pdid.Id) bool {
	return bytes.Equal(v.GetHolder().GetId(), holder.Bytes()) && v.GetApp().GetAlias() == s.r.app
}

// narrowed is `sel` with the key's holder and its app read as what an answer
// here says of them and no more, whatever was selected of either: the holder's
// identifier, which comes with any select of a holder, and the app's identifier
// and alias. roster answers as the app, which may see more of both rows than is
// this page's to read. No select is every field of the key's own.
func narrowed(sel *rstr.ApiKeySelect) *rstr.ApiKeySelect {
	if sel == nil {
		sel = rstr.ApiKeySelect_builder{All: proto.Bool(true)}.Build()
	} else {
		sel = proto.CloneOf(sel)
	}
	sel.SetHolder(rstr.HolderSelect_builder{}.Build())
	sel.SetApp(rstr.HolderSelect_builder{Alias: proto.Bool(true)}.Build())

	return sel
}

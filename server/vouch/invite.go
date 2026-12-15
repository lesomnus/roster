package vouch

import (
	"context"
	"time"

	app "github.com/lesomnus/roster/rstr"
)

// An invitation: a link roster mints for somebody with no way in yet, which
// whoever asked delivers (`HolderService.Invite`, `Link.invite`). Minted in
// `server/core`, where the rules about who may write a way into an account
// are; spent here, by [Server.Redeem].

// InviteFor is how long an invitation lasts when nothing says otherwise.
//
// Days and not minutes, unlike a recovery: it is delivered by a product, in a
// message somebody may open after a weekend, and it does not end at its first
// use. It ends when they have a way in.
const InviteFor = 7 * 24 * time.Hour

// InviteWithin is the most an invitation may be asked to last: past it the
// request is refused, and not cut, since a caller asking for longer has a
// delivery in mind that this would not keep.
const InviteWithin = 30 * 24 * time.Hour

// NoWayIn is whether `holder` has no way in yet, read through `s`: no account
// at a provider, no credential, no key -- [app.HolderSignsInResponse.NoWayIn],
// which `arrives` asks of the answer `SignsIn` gives, asked of the first row of
// each list here. One test, so that who has arrived has one answer.
//
// `s` is the store the rules of whoever asks read through, as for [Routed]:
// `Next()` in `server/core`, below the layer that narrows a list of keys to
// the caller's own; and the unwalled one here, asked with no frame
// ([Server.Redeem]), since on it that layer is above the read.
func NoWayIn(ctx context.Context, s app.Server, holder []byte) (bool, error) {
	who := app.HolderRef_builder{Id: holder}.Build()
	ways := app.HolderSignsInResponse_builder{}

	ids, err := s.Identity().List(ctx, app.IdentityListRequest_builder{
		Filters: []*app.IdentityFilter{app.IdentityFilter_builder{Holder: who}.Build()},
		Size:    1,
	}.Build())
	if err != nil {
		return false, err
	}
	for range ids.GetItems() {
		ways.Identities = append(ways.Identities, app.SignInIdentity_builder{}.Build())
	}

	creds, err := s.Credential().List(ctx, app.CredentialListRequest_builder{
		Filters: []*app.CredentialFilter{app.CredentialFilter_builder{Holder: who}.Build()},
		Size:    1,
	}.Build())
	if err != nil {
		return false, err
	}
	for range creds.GetItems() {
		ways.Credentials = append(ways.Credentials, app.SignInCredential_builder{}.Build())
	}

	keys, err := s.ApiKey().List(ctx, app.ApiKeyListRequest_builder{
		Filters: []*app.ApiKeyFilter{app.ApiKeyFilter_builder{Holder: who}.Build()},
		Size:    1,
	}.Build())
	if err != nil {
		return false, err
	}
	for range keys.GetItems() {
		ways.Keys = append(ways.Keys, app.SignInKey_builder{}.Build())
	}

	return ways.Build().NoWayIn(), nil
}

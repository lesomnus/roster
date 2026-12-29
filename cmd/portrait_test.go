package cmd_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/webp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

// face is an image somebody might hand over: a square PNG of one colour.
func face(t *testing.T, side int, c color.Color) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			m.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, m))

	return b.Bytes()
}

// pictured is somebody's picture as it is kept, read past every layer that
// would cut it down: their profile, and the sides of the files `Portrait`
// answers at each size -- the first variant and the last -- read out of the
// plane's store, small first, or none.
func (b *built) pictured(t *testing.T, ctx context.Context, who pdid.Id) (*app.Profile, []int) {
	t.Helper()
	x := require.New(t)
	v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Id: who.Bytes()}.Build(),
	}.Build())
	x.NoError(err)

	sizes := []int{}
	for _, a := range []*pdpb.Asset{smallFile(v), largeFile(v)} {
		if !a.HasRef() {
			continue
		}
		tenant, err := pdid.From(v.GetTenant().GetId())
		x.NoError(err)
		f, _, _, err := b.Assets.Open(ctx, tenant, a.GetRef().GetDigest())
		x.NoError(err, "the row refers to a file the store does not have")
		c, err := webp.DecodeConfig(f)
		f.Close()
		x.NoError(err)
		x.Equal(c.Width, c.Height, "a picture is square")
		sizes = append(sizes, c.Width)
	}

	return v.GetProfile(), sizes
}

// smallFile is the file of the first of `v`'s portrait's variants -- what
// `Portrait` answers at the small size -- and largeFile the last's: nil where
// there is none.
func smallFile(v *app.Holder) *pdpb.Asset {
	if vs := v.GetPortrait().GetVariants(); len(vs) > 0 {
		return vs[0].GetFile()
	}
	return nil
}

func largeFile(v *app.Holder) *pdpb.Asset {
	if vs := v.GetPortrait().GetVariants(); len(vs) > 0 {
		return vs[len(vs)-1].GetFile()
	}
	return nil
}

// bannerFile is the file of `v`'s banner's variant, which `Banner` answers:
// nil where there is none.
func bannerFile(v *app.Holder) *pdpb.Asset {
	if vs := v.GetBanner().GetVariants(); len(vs) > 0 {
		return vs[0].GetFile()
	}
	return nil
}

// filesOfPicture is every file an edit refers to: its original, then its
// variants.
func filesOfPicture(e *pdpb.EditableImage) []*pdpb.Asset {
	out := []*pdpb.Asset{}
	if e.GetOriginal().GetFile().HasRef() {
		out = append(out, e.GetOriginal().GetFile())
	}
	for _, v := range e.GetVariants() {
		out = append(out, v.GetFile())
	}
	return out
}

// grantee is somebody in contoso holding exactly these methods.
func (b *built) grantee(t *testing.T, ctx context.Context, alias string, methods ...string) pdid.Id {
	t.Helper()
	who := b.holder(t, ctx, b.Contoso, alias)
	r, err := b.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{
		Tenant:  app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		Alias:   alias,
		Methods: methods,
	}.Build())
	require.NoError(t, err)
	b.binds(t, who, mustId(t, r.GetId()), nil)

	return who
}

const fill = "/roster.HolderService/Fill"

// TestFillWritesOnlyTheBlanks is the grant a front door is given: what a
// directory says about somebody goes where their profile has nothing, and
// nowhere else. The caller never learns the contents of the fields.
func TestFillWritesOnlyTheBlanks(t *testing.T) {
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	door := asOverTheWire(ctx, b.grantee(t, ctx, "login-app", fill))
	ref := func(who pdid.Id) *app.HolderRef { return app.HolderRef_builder{Id: who.Bytes()}.Build() }

	t.Run("a blank profile is filled, the picture both ways", func(t *testing.T) {
		x := require.New(t)
		dana := b.holder(t, ctx, b.Contoso, "dana")

		// A preflight never consumes the first sign-in, even with input.
		res, err := c.Fill(door, app.HolderFillRequest_builder{Ref: ref(dana), CheckOnly: true, DisplayName: "Unused"}.Build())
		x.NoError(err)
		x.False(res.GetInitialized())
		x.True(res.GetNameless())
		x.True(res.GetPictureless())

		res, err = c.Fill(door, app.HolderFillRequest_builder{
			DisplayName: "Dana Scully",
			Ref:         ref(dana),
			Picture:     "https://lh3.example/dana=s96-c",
			Image:       face(t, 200, color.NRGBA{200, 80, 80, 255}),
		}.Build())
		x.NoError(err)
		x.False(res.GetPictureless())
		x.True(res.GetInitialized())

		p, sizes := b.pictured(t, ctx, dana)
		x.Equal("Dana Scully", p.GetDisplayName())
		x.Equal("https://lh3.example/dana=s96-c", p.GetPicture())
		x.Equal([]int{portrait.Small, 200}, sizes)
	})

	t.Run("and what is there stays", func(t *testing.T) {
		x := require.New(t)
		erin := b.holder(t, ctx, b.Contoso, "erin")
		_, err := b.Ungated.Holder().Patch(ctx, app.HolderPatchRequest_builder{
			Ref:              ref(erin),
			Profile:          app.Profile_builder{DisplayName: "Erin H.", Department: "robots"}.Build(),
			DateUpdatedForce: z.Ptr(true),
		}.Build())
		x.NoError(err)

		_, err = c.Fill(door, app.HolderFillRequest_builder{Ref: ref(erin), DisplayName: "Erin Hart", Image: face(t, 64, color.Black)}.Build())
		x.NoError(err)

		p, sizes := b.pictured(t, ctx, erin)
		x.Equal("Erin H.", p.GetDisplayName(), "a name somebody chose was replaced")
		x.Equal("robots", p.GetDepartment(), "the rest of the profile was lost")
		x.Equal([]int{64, 64}, sizes)

		// A second picture for somebody who has one is not kept.
		res, err := c.Fill(door, app.HolderFillRequest_builder{Ref: ref(erin), Image: face(t, 200, color.White)}.Build())
		x.NoError(err)
		x.False(res.GetPictureless())
		_, sizes = b.pictured(t, ctx, erin)
		x.Equal([]int{64, 64}, sizes, "a picture was replaced by a sign-in")
	})

	// A URL somebody typed is their picture, though roster has no copy of it.
	// A portrait from their directory would be a second one.
	t.Run("a picture somebody chose counts", func(t *testing.T) {
		x := require.New(t)
		finn := b.holder(t, ctx, b.Contoso, "finn")
		_, err := b.Ungated.Holder().Patch(ctx, app.HolderPatchRequest_builder{
			Ref:              ref(finn),
			Profile:          app.Profile_builder{Picture: "https://example.com/finn.jpg"}.Build(),
			DateUpdatedForce: z.Ptr(true),
		}.Build())
		x.NoError(err)

		res, err := c.Fill(door, app.HolderFillRequest_builder{Ref: ref(finn), CheckOnly: true}.Build())
		x.NoError(err)
		x.False(res.GetPictureless())

		_, err = c.Fill(door, app.HolderFillRequest_builder{Ref: ref(finn), Image: face(t, 200, color.White)}.Build())
		x.NoError(err)
		p, sizes := b.pictured(t, ctx, finn)
		x.Equal("https://example.com/finn.jpg", p.GetPicture())
		x.Empty(sizes)
	})

	t.Run("empty claims complete the first attempt for all connections", func(t *testing.T) {
		x := require.New(t)
		who := b.holder(t, ctx, b.Contoso, "first-empty")
		got, err := c.Fill(door, app.HolderFillRequest_builder{Ref: ref(who)}.Build())
		x.NoError(err)
		x.True(got.GetInitialized())
		newDoor := asOverTheWire(ctx, b.grantee(t, ctx, "another-front-door", fill))
		for _, check := range []bool{true, false} {
			got, err = c.Fill(newDoor, app.HolderFillRequest_builder{
				Ref: ref(who), CheckOnly: check, DisplayName: "Another name", Picture: "https://example.com/photo",
			}.Build())
			x.NoError(err)
			x.True(got.GetInitialized())
			x.False(got.GetNameless())
			x.False(got.GetPictureless())
		}
		p, sizes := b.pictured(t, ctx, who)
		x.Empty(p.GetDisplayName())
		x.Empty(p.GetPicture())
		x.Empty(sizes)
	})

	t.Run("clearing the profile does not reopen initialization", func(t *testing.T) {
		x := require.New(t)
		who := b.holder(t, ctx, b.Contoso, "edited-after-login")
		in := app.HolderFillRequest_builder{
			Ref: ref(who), DisplayName: "Directory name", Picture: "https://example.com/avatar",
		}.Build()
		_, err := c.Fill(door, in)
		x.NoError(err)
		row, err := b.Ungated.Holder().Patch(ctx, app.HolderPatchRequest_builder{
			Ref: ref(who), Profile: &app.Profile{}, DateUpdatedForce: z.Ptr(true),
		}.Build())
		x.NoError(err)
		_, err = b.Ungated.Holder().Patch(ctx, app.HolderPatchRequest_builder{
			Ref: ref(who), ProfilePending: z.Ptr(true), DateUpdated: row.GetDateUpdated(),
		}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err))
		_, err = c.Fill(door, in)
		x.NoError(err)
		got, err := b.Ungated.Holder().Get(ctx, app.HolderGetById(who.Bytes()))
		x.NoError(err)
		x.False(got.GetProfilePending())
		x.Equal(row.GetDateUpdated().AsTime(), got.GetDateUpdated().AsTime())
		x.Empty(got.GetProfile().GetDisplayName())
		x.Empty(got.GetProfile().GetPicture())
	})

	t.Run("disabled holders and application rows are left alone", func(t *testing.T) {
		x := require.New(t)
		for _, req := range []app.HolderAddRequest_builder{
			{Alias: "disabled-fill", DateDisabled: timestamppb.Now()},
			{Alias: "service-fill", Labels: map[string]string{app.LabelApp: "service"}},
		} {
			req.Tenant = app.TenantById(b.Contoso.Bytes())
			row, err := b.Ungated.Holder().Add(ctx, req.Build())
			x.NoError(err)
			res, err := c.Fill(door, app.HolderFillRequest_builder{Ref: row.Ref(), DisplayName: "Ignore"}.Build())
			x.NoError(err)
			x.True(res.GetInitialized())
			got, err := b.Ungated.Holder().Get(ctx, row.Pick())
			x.NoError(err)
			x.Empty(got.GetProfile().GetDisplayName())
		}
	})

	// Refused whole: a name filled and a picture refused would be a call that
	// did something and answered that it had not.
	t.Run("what is not a picture is refused, and nothing is written", func(t *testing.T) {
		x := require.New(t)
		gus := b.holder(t, ctx, b.Contoso, "gus")

		for _, req := range []*app.HolderFillRequest{
			app.HolderFillRequest_builder{Ref: ref(gus), DisplayName: "Gus", Image: []byte("<svg/>")}.Build(),
			app.HolderFillRequest_builder{Ref: ref(gus), DisplayName: "Gus", Picture: "javascript:alert(1)"}.Build(),
			app.HolderFillRequest_builder{Ref: ref(gus), DisplayName: "Gus", Picture: "http://example.com/gus.jpg"}.Build(),
		} {
			_, err := c.Fill(door, req)
			x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
		}

		p, sizes := b.pictured(t, ctx, gus)
		x.Empty(p.GetDisplayName())
		x.Empty(sizes)
	})

	// And what makes it the narrow grant: holding it is not holding `Update`
	// or `Get`.
	t.Run("it reads and writes nothing else", func(t *testing.T) {
		x := require.New(t)

		// Of anybody else, that is: `Update` and `Get` of its own row are what
		// everybody may call (`core.Owns`), and somebody else's row is not
		// one it sees.
		_, err := c.Update(door, app.HolderUpdateRequest_builder{
			Ref: ref(b.ContosoUser), Profile: app.Profile_builder{DisplayName: "Mallory"}.Build(),
		}.Build())
		x.Equal(codes.NotFound, status.Code(err))
		_, err = c.Get(door, app.HolderGetRequest_builder{Ref: ref(b.ContosoUser)}.Build())
		x.Equal(codes.NotFound, status.Code(err))
	})

	t.Run("a declared row is the file's", func(t *testing.T) {
		x := require.New(t)
		v, err := b.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
			Alias:  "app",
			Labels: map[string]string{cmd.Declared: "config: login"},
		}.Build())
		x.NoError(err)

		_, err = c.Fill(door, app.HolderFillRequest_builder{Ref: ref(mustId(t, v.GetId())), DisplayName: "App"}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err))
	})
}

// TestPortrayKeepsAnImageOrTakesItAway, and the profile's URL goes either way:
// the picture is one thing, and once it is this image a URL saying where some
// other picture is describes somebody else's.
func TestPortrayKeepsAnImageOrTakesItAway(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	as := asOverTheWire(ctx, b.grantee(t, ctx, "editor", "/roster.HolderService/Portray", getHolder))
	who := b.holder(t, ctx, b.Contoso, "hana")
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()

	_, err := b.Ungated.Holder().Patch(ctx, app.HolderPatchRequest_builder{
		Ref:              ref,
		Profile:          app.Profile_builder{DisplayName: "Hana", Picture: "https://example.com/hana.jpg"}.Build(),
		DateUpdatedForce: z.Ptr(true),
	}.Build())
	x.NoError(err)
	read := func() *app.Holder {
		v, err := c.Get(as, app.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)

		return v
	}

	v := read()
	v, err = c.Portray(as, app.HolderPortrayRequest_builder{
		Ref: ref, DateUpdated: v.GetDateUpdated(), Image: face(t, 300, color.NRGBA{20, 120, 60, 255}),
	}.Build())
	x.NoError(err)
	p, sizes := b.pictured(t, ctx, who)
	x.Equal([]int{portrait.Small, 300}, sizes)
	x.Empty(p.GetPicture(), "the URL of another picture was left beside this one")
	x.Equal("Hana", p.GetDisplayName(), "the rest of the profile was lost")

	t.Run("under the version it read", func(t *testing.T) {
		x := require.New(t)
		_, err := c.Portray(as, app.HolderPortrayRequest_builder{Ref: ref, Image: face(t, 64, color.White)}.Build())
		x.Error(err, "written with no version")

		stale := v.GetDateUpdated()
		_, err = c.Portray(as, app.HolderPortrayRequest_builder{Ref: ref, DateUpdated: read().GetDateUpdated()}.Build())
		x.NoError(err)
		_, err = c.Portray(as, app.HolderPortrayRequest_builder{
			Ref: ref, DateUpdated: stale, Image: face(t, 64, color.White),
		}.Build())
		x.Error(err, "written against a row that had moved")
	})

	t.Run("and nothing is taken away", func(t *testing.T) {
		x := require.New(t)
		_, sizes := b.pictured(t, ctx, who)
		x.Empty(sizes)

		_, err := c.Portray(as, app.HolderPortrayRequest_builder{
			Ref: ref, DateUpdated: read().GetDateUpdated(), Image: []byte("GIF89a, or so it says"),
		}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err))
	})
}

// TestAProfileNamingAnotherPictureTakesThePortraitAway: a screen that prefers
// roster's copy would otherwise go on drawing the picture somebody had just
// replaced.
func TestAProfileNamingAnotherPictureTakesThePortraitAway(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	as := asOverTheWire(ctx, b.grantee(t, ctx, "editor",
		"/roster.HolderService/Portray", "/roster.HolderService/Update", getHolder))
	who := b.holder(t, ctx, b.Contoso, "ines")
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()
	read := func() *app.Holder {
		v, err := c.Get(as, app.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)

		return v
	}
	update := func(p *app.Profile) error {
		_, err := c.Update(as, app.HolderUpdateRequest_builder{Ref: ref, Profile: p, DateUpdated: read().GetDateUpdated()}.Build())

		return err
	}

	_, err := c.Portray(as, app.HolderPortrayRequest_builder{
		Ref: ref, DateUpdated: read().GetDateUpdated(), Image: face(t, 200, color.White),
	}.Build())
	x.NoError(err)

	x.NoError(update(app.Profile_builder{DisplayName: "Ines"}.Build()))
	_, sizes := b.pictured(t, ctx, who)
	x.Len(sizes, 2, "a profile write that named no other picture took the portrait")

	x.Equal(codes.InvalidArgument, status.Code(update(app.Profile_builder{Picture: "javascript:alert(1)"}.Build())))
	_, sizes = b.pictured(t, ctx, who)
	x.Len(sizes, 2)

	x.NoError(update(app.Profile_builder{Picture: "https://example.com/ines.jpg"}.Build()))
	p, sizes := b.pictured(t, ctx, who)
	x.Equal("https://example.com/ines.jpg", p.GetPicture())
	x.Empty(sizes)

	// A save that does not touch the picture is not refused for it, so a form
	// that sends back the one there, whatever wrote it, still saves.
	_, err = b.Ungated.Holder().Patch(ctx, app.HolderPatchRequest_builder{
		Ref:              ref,
		Profile:          app.Profile_builder{Picture: "a picture"}.Build(),
		DateUpdatedForce: z.Ptr(true),
	}.Build())
	x.NoError(err)
	x.NoError(update(app.Profile_builder{DisplayName: "Ines", Picture: "a picture"}.Build()))
}

// TestAPortraitIsNotHandedOver: what a row refers to is what roster rendered
// and kept, and a caller names no file of its own there (the fields are
// stamped).
func TestAPortraitIsNotHandedOver(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	b.mayAnything(b.ContosoUser, b.Contoso)
	as := asOverTheWire(ctx, b.ContosoUser)
	at := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()

	_, err := c.Add(as, app.HolderAddRequest_builder{
		Tenant: at, Alias: "jo",
		Portrait: pdpb.EditableImage_builder{Variants: []*pdpb.Image{pdpb.Image_builder{
			File: pdpb.Asset_builder{Ref: pdpb.Asset_Ref_builder{Digest: "sha256:" + strings.Repeat("0", 64)}.Build()}.Build(),
		}.Build()}}.Build(),
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err))

	_, err = c.Add(as, app.HolderAddRequest_builder{
		Tenant: at, Alias: "jo", Profile: app.Profile_builder{Picture: "javascript:alert(1)"}.Build(),
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err))
}

// TestACallerHasNoWayToNameAPortrait: what `TestAPortraitIsNotHandedOver`
// holds `Add` to, held for the other two writes of a row, over the wire, by a
// caller who may do anything in the tenant, naming a file that is there in the
// tenant -- somebody else's picture -- so that nothing but the way in stands
// between the caller and the row. `HolderService` serves no `AddMany`.
//
//   - `Patch` naming either picture is `Unimplemented`: it is not served to a
//     caller at all (it is how the servers write). The day it is served, this
//     fails here, and the stamp on the two fields is what must refuse it.
//   - `Update` has no field for either: its message is `ref`, `date_updated`,
//     `profile` and `data`. The two sent anyway, by the row's field numbers
//     (24, 25) as fields it does not know, are dropped, the call is answered,
//     and the row still refers to its own files. The day `Update` grows a
//     field at either number, this is where it is noticed.
//
// The stamp itself, asked in process, is payday's, and tested there.
func TestACallerHasNoWayToNameAPortrait(t *testing.T) {
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	b.mayAnything(b.ContosoUser, b.Contoso)
	as := asOverTheWire(ctx, b.ContosoUser)

	jo, err := b.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), Alias: "jo",
	}.Build())
	require.NoError(t, err)
	theirs := b.portrayed(t, ctx, pdid.Id(jo.GetId()), 200)
	mine := b.portrayed(t, ctx, b.ContosoUser, 300)
	ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()

	// The files named are there, in this tenant.
	for _, a := range filesOfPicture(theirs.GetPortrait()) {
		f, _, _, err := b.Assets.Open(ctx, b.Contoso, a.GetRef().GetDigest())
		require.NoError(t, err)
		f.Close()
	}
	// Their portrait, every file named by its digest alone.
	named := func(e *pdpb.EditableImage) *pdpb.EditableImage {
		vs := []*pdpb.Image{}
		for _, a := range filesOfPicture(e) {
			vs = append(vs, pdpb.Image_builder{File: pdpb.Asset_builder{Ref: pdpb.Asset_Ref_builder{Digest: a.GetRef().GetDigest()}.Build()}.Build()}.Build())
		}
		return pdpb.EditableImage_builder{Variants: vs}.Build()
	}
	unknown := func(n protowire.Number, e *pdpb.EditableImage) []byte {
		m, err := proto.Marshal(named(e))
		require.NoError(t, err)
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), m)
	}
	update := func(n protowire.Number) func() error {
		return func() error {
			v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			if err != nil {
				return err
			}
			req := app.HolderUpdateRequest_builder{Ref: ref, DateUpdated: v.GetDateUpdated()}.Build()
			req.ProtoReflect().SetUnknown(unknown(n, theirs.GetPortrait()))
			_, err = c.Update(as, req)
			return err
		}
	}

	for _, w := range []struct {
		name string
		want codes.Code
		do   func() error
	}{
		{"Patch portrait is not served", codes.Unimplemented, func() error {
			_, err := c.Patch(as, app.HolderPatchRequest_builder{Ref: ref, Portrait: named(theirs.GetPortrait())}.Build())
			return err
		}},
		{"Patch banner is not served", codes.Unimplemented, func() error {
			_, err := c.Patch(as, app.HolderPatchRequest_builder{Ref: ref, Banner: named(theirs.GetPortrait())}.Build())
			return err
		}},
		{"Update carries portrait as a field it does not know", codes.OK, update(24)},
		{"Update carries banner as a field it does not know", codes.OK, update(25)},
	} {
		t.Run(w.name, func(t *testing.T) {
			x := require.New(t)
			x.Equal(w.want, status.Code(w.do()))

			v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)
			x.True(proto.Equal(mine.GetPortrait(), v.GetPortrait()), "the row refers to another file")
			x.False(v.HasBanner(), "the row refers to a file as its banner")
		})
	}
}

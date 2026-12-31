package cmd_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	entapikey "github.com/lesomnus/roster/internal/ent/apikey"
	entaudit "github.com/lesomnus/roster/internal/ent/audit"
	entholder "github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/moment"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/forget"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/pd"
)

// keyReads is each read that lists somebody's keys, answering when each ended
// by what it is called, nil for one that has not.
func (w signInWorld) keyReads() map[string]func(t *testing.T) map[string]*time.Time {
	at := func(v *timestamppb.Timestamp) *time.Time { return keys.Moment(v) }
	whose := app.HolderRef_builder{Id: w.Who.Bytes()}.Build()
	sel := app.ApiKeySelect_builder{Alias: z.Ptr(true), DateRevoked: z.Ptr(true)}.Build()
	list := func(t *testing.T) []*app.ApiKey {
		res, err := w.Ungated.ApiKey().List(t.Context(), app.ApiKeyListRequest_builder{
			Filters: []*app.ApiKeyFilter{app.ApiKeyFilter_builder{Holder: whose}.Build()}, Select: sel,
		}.Build())
		require.NoError(t, err)

		return res.GetItems()
	}

	return map[string]func(t *testing.T) map[string]*time.Time{
		"MeService/Get": func(t *testing.T) map[string]*time.Time {
			as := acting(t.Context(), w.Token, signedInAt(t, t.Context(), w.keyedBuilt, w.Who, []string{getMe}, time.Now()))
			me, err := app.NewMeServiceClient(w.Conn).Get(as, app.MeGetRequest_builder{}.Build())
			require.NoError(t, err)
			out := map[string]*time.Time{}
			for _, k := range me.GetKeys() {
				out[k.GetAlias()] = at(k.GetDateRevoked())
			}

			return out
		},
		"HolderService/SignsIn": func(t *testing.T) map[string]*time.Time {
			res, err := w.Ungated.Holder().SignsIn(t.Context(), app.HolderSignsInRequest_builder{Ref: whose}.Build())
			require.NoError(t, err)
			out := map[string]*time.Time{}
			for _, k := range res.GetKeys() {
				out[k.GetAlias()] = at(k.GetDateRevoked())
			}

			return out
		},
		"ApiKeyService/List": func(t *testing.T) map[string]*time.Time {
			out := map[string]*time.Time{}
			for _, k := range list(t) {
				out[k.GetAlias()] = at(k.GetDateRevoked())
			}

			return out
		},
		"ApiKeyService/Get": func(t *testing.T) map[string]*time.Time {
			out := map[string]*time.Time{}
			for _, k := range list(t) {
				one, err := w.Ungated.ApiKey().Get(t.Context(), app.ApiKeyGetRequest_builder{
					Ref: app.ApiKeyRef_builder{Id: k.GetId()}.Build(), Select: sel,
				}.Build())
				require.NoError(t, err)
				out[one.GetAlias()] = at(one.GetDateRevoked())
			}

			return out
		},
		// To the second, which is what it prints.
		"roster key list": func(t *testing.T) map[string]*time.Time {
			x := require.New(t)
			var b bytes.Buffer
			x.NoError(cmd.ListKeys(t.Context(), &b, w.Server, cmd.Operator{}))
			out := map[string]*time.Time{}
			for _, m := range regexp.MustCompile(`(?m)^\S+\t@contoso/someone/(\S+)\t([^\n]*)$`).FindAllStringSubmatch(b.String(), -1) {
				out[m[1]] = nil
				if _, v, ok := strings.Cut(m[2], "\tended="); ok {
					v, _, _ = strings.Cut(v, "\t")
					ended, err := time.Parse(time.RFC3339, v)
					x.NoError(err)
					out[m[1]] = &ended
				}
			}

			return out
		},
	}
}

// TestAnEndedSignInKeepsTheMomentItEnded: a terminal signed out everywhere, and
// then its person signs out everywhere again. The key ended at the first, and
// every read of it said the second, since each answered the holder's epoch,
// which is the latest (#910).
func TestAnEndedSignInKeepsTheMomentItEnded(t *testing.T) {
	x := require.New(t)
	w := signInWorldOf(t)
	ctx := t.Context()
	signsIn := func(alias string) string {
		t.Helper()
		browser := acting(ctx, w.Token, signedInAt(t, ctx, w.keyedBuilt, w.Who, []string{issueKey}, time.Now()))
		v, err := w.issue(browser, w.Who, alias, true)
		x.NoError(err)

		return v.GetToken()
	}
	said := func(t *testing.T, name string, got *time.Time, want time.Time) {
		t.Helper()
		x := require.New(t)
		x.NotNil(got, "a sign-in that has ended is listed as one that has not")
		if name == "roster key list" {
			want = want.Truncate(time.Second)
		}
		x.True(want.Equal(*got), "it ended at %v, and is said to have ended at %v", want, *got)
	}

	signsIn("laptop")
	_, err := w.issue(w.browser, w.Who, "script", false)
	x.NoError(err)

	first := w.signOutEverywhere(t)
	for name, read := range w.keyReads() {
		t.Run("the first time, "+name, func(t *testing.T) {
			vs := read(t)
			said(t, name, vs["laptop"], first)
			require.Contains(t, vs, "script")
			require.Nil(t, vs["script"], "signing out everywhere ended a key that is no sign-in")
		})
	}

	// More than what the coarsest of the reads prints apart.
	time.Sleep(1100 * time.Millisecond)
	desk := signsIn("desk")
	second := w.signOutEverywhere(t)
	for name, read := range w.keyReads() {
		t.Run("the second, "+name, func(t *testing.T) {
			vs := read(t)
			said(t, name, vs["laptop"], first)
			said(t, name, vs["desk"], second)
			require.Contains(t, vs, "script")
			require.Nil(t, vs["script"], "signing out everywhere ended a key that is no sign-in")
		})
	}

	// The comparison is what decides: with no stamp on its row a key is
	// refused all the same, and each read answers the epoch.
	x.NoError(w.Ent.ApiKey.Update().Where(entapikey.AliasEQ("desk")).ClearDateRevoked().Exec(bare.TrustAdmission(ctx)))
	_, err = w.introspect(desk)
	x.Equal(codes.NotFound, status.Code(err), "a key was honoured for want of a stamp: %v", err)
	for name, read := range w.keyReads() {
		t.Run("with no stamp, "+name, func(t *testing.T) { said(t, name, read(t)["desk"], second) })
	}
}

// TestWhoeverMaySignSomebodyOutStampsTheirKeysThoughTheyReadNone: the stamp is
// no write of the caller's, who may hold `Invalidate` and no read of a key.
func TestWhoeverMaySignSomebodyOutStampsTheirKeysThoughTheyReadNone(t *testing.T) {
	x := require.New(t)
	w := signInWorldOf(t)
	ctx := t.Context()
	_, err := w.issue(w.browser, w.Who, "laptop", true)
	x.NoError(err)

	desk := addHolder(t, ctx, w.Server, w.Contoso, "desk")
	permits(t, ctx, w.keyedBuilt, w.Contoso, desk, "signs-out", invalidate)
	as := bearing(ctx, addedKey(t, ctx, w.keyedBuilt, desk, []string{invalidate, "/roster.ApiKeyService/List"}))
	whose := app.HolderRef_builder{Id: w.Who.Bytes()}.Build()
	_, err = app.NewApiKeyServiceClient(w.Conn).List(as, app.ApiKeyListRequest_builder{
		Filters: []*app.ApiKeyFilter{app.ApiKeyFilter_builder{Holder: whose}.Build()},
	}.Build())
	x.Error(err, "they read the keys, so this proves nothing")

	v, err := app.NewHolderServiceClient(w.Conn).Invalidate(as, app.HolderInvalidateRequest_builder{Ref: whose}.Build())
	x.NoError(err)
	k, err := w.Ent.ApiKey.Query().Where(entapikey.AliasEQ("laptop")).Only(ctx)
	x.NoError(err)
	x.NotNil(k.DateRevoked)
	x.True(v.GetDateInvalidated().AsTime().Equal(*k.DateRevoked))
}

// TestAStampedSignInIsOnTheTrail as the act it is, by whoever signed them out,
// so a check of the rows finds each as it was left -- at a sign-out, through
// the servers, and at a restore, beneath them.
func TestAStampedSignInIsOnTheTrail(t *testing.T) {
	x := require.New(t)
	var c cmd.Config
	b := keyedFor(t, func(cc *cmd.Config) {
		cc.Audit.Digest.Key = "base64:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
		c = *cc
	}, introspect)
	ctx := t.Context()
	cs, err := c.Audit.Contents()
	x.NoError(err)
	permits(t, ctx, b, b.Contoso, b.Who, "mints", issueKey)
	signsIn := func(alias string) pdid.Id {
		as := acting(ctx, b.Token, signedInAt(t, ctx, b, b.Who, []string{issueKey}, time.Now()))
		v, err := app.NewApiKeyServiceClient(b.Conn).Issue(as, app.ApiKeyIssueRequest_builder{
			Holder: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(), Alias: alias, Methods: []string{issueKey}, SignIn: true,
		}.Build())
		x.NoError(err)

		return mustId(t, v.GetKey().GetId())
	}
	stamped := func(k pdid.Id) {
		t.Helper()
		row, err := b.Ent.ApiKey.Get(ctx, k.Uuid())
		x.NoError(err)
		x.NotNil(row.DateRevoked)
		n, err := b.Ent.Audit.Query().Where(entaudit.ObjectId(k.Uuid()), entaudit.ActionEQ(keys.SignedOut), entaudit.TenantIdEQ(b.Contoso.Uuid())).Count(ctx)
		x.NoError(err)
		x.Equal(1, n)
		x.NoError(cli.Cmd(&c).Run(ctx, []string{"trail", "rows"}))
	}

	laptop := signsIn("laptop")
	ref := app.HolderRef_builder{Id: b.Who.Bytes()}.Build()
	_, err = b.Ungated.Holder().Invalidate(ctx, app.HolderInvalidateRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	stamped(laptop)

	desk := signsIn("desk")
	_, err = b.Ungated.Holder().Erase(ctx, ref)
	x.NoError(err)
	x.NoError(forget.Restore(ctx, b.Ent, b.Who, cs, nil))
	stamped(desk)
	stamped(laptop)
}

// TestEveryWriteOfAnEpochStampsTheSignInsItEnds: each function that writes
// `Holder.date_invalidated`, found in the source, is one this drives, and
// leaves on a sign-in's row the moment it wrote. One added without a case here
// fails, whichever way it writes it. A verb that reaches the epoch by calling
// one of them -- a password issued or changed, `MeService/SignOutEverywhere`
// and `/Leave` call `Invalidate` -- is that one.
func TestEveryWriteOfAnEpochStampsTheSignInsItEnds(t *testing.T) {
	type at struct {
		*keyedBuilt
		ref *app.HolderRef
	}
	writes := map[string]func(x *require.Assertions, ctx context.Context, b at){
		"server/core/holder.go Invalidate": func(x *require.Assertions, ctx context.Context, b at) {
			_, err := b.Ungated.Holder().Invalidate(ctx, app.HolderInvalidateRequest_builder{Ref: b.ref}.Build())
			x.NoError(err)
		},
		"server/core/schedule.go Schedule": func(x *require.Assertions, ctx context.Context, b at) {
			v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: b.ref}.Build())
			x.NoError(err)
			_, err = b.Ungated.Holder().Schedule(ctx, app.HolderScheduleRequest_builder{
				Ref: b.ref, DateUpdated: v.GetDateUpdated(), DateExpired: timestamppb.New(time.Now().Add(-time.Second)),
			}.Build())
			x.NoError(err)
		},
		"server/core/nomination.go voidIfNobodySignsIn": func(x *require.Assertions, ctx context.Context, b at) {
			n, err := b.Ungated.Nomination().Add(ctx, app.NominationAddRequest_builder{
				Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), BorrowerId: b.Service.Bytes(), ActsAs: b.ref, Name: "ends",
			}.Build())
			x.NoError(err)
			_, err = b.Ungated.Nomination().Erase(ctx, app.NominationRef_builder{Id: n.GetId()}.Build())
			x.NoError(err)
		},
		"server/forget/forget.go Restore": func(x *require.Assertions, ctx context.Context, b at) {
			_, err := b.Ungated.Holder().Erase(ctx, b.ref)
			x.NoError(err)
			x.NoError(forget.Restore(ctx, b.Ent, b.Who, audit.Contents{}, nil))
		},
	}
	found := epochWriters(t)
	require.ElementsMatch(t, slices.Collect(maps.Keys(writes)), slices.Collect(maps.Keys(found)),
		"what writes a holder's epoch and what this holds to stamping the sign-ins it ends are not the same")
	for name, stamps := range found {
		require.True(t, stamps, "%s writes a holder's epoch, and calls neither core's signsOut nor keys.SignOut", name)
	}

	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			ctx := t.Context()
			b := keyFor(t)

			// A key each way, on the row itself: a sign-in the write ends, and
			// one revoked already, which keeps its moment.
			made, was := moment.Now().Add(-time.Hour), moment.Now().Add(-time.Minute)
			put := func(alias string, revoked *time.Time) {
				_, sum, err := keys.Mint(keys.PrefixTenant)
				x.NoError(err)
				x.NoError(b.Ent.ApiKey.Create().SetId(pdid.New(pd.ApiKeyDomain).Uuid()).
					SetHolderId(b.Who.Uuid()).SetAlias(alias).SetName(alias).SetDesc("").SetMethods([]string{}).SetSecret(sum).
					SetSignIn(true).SetNillableDateRevoked(revoked).
					SetDateUpdated(made).SetDateCreated(made).Exec(bare.TrustAdmission(ctx)))
			}
			put("laptop", nil)
			put("old", &was)

			write(x, ctx, at{b, app.HolderRef_builder{Id: b.Who.Bytes()}.Build()})

			h, err := b.Ent.Holder.Query().Where(entholder.IdEQ(b.Who.Uuid())).Only(ctx)
			x.NoError(err)
			x.NotNil(h.DateInvalidated, "nothing was signed out, so this proves nothing")
			laptop, err := b.Ent.ApiKey.Query().Where(entapikey.AliasEQ("laptop")).Only(ctx)
			x.NoError(err)
			x.NotNil(laptop.DateRevoked, "it wrote the epoch, and not on the key it ended")
			x.True(h.DateInvalidated.Equal(*laptop.DateRevoked), "%v and not %v", laptop.DateRevoked, h.DateInvalidated)
			old, err := b.Ent.ApiKey.Query().Where(entapikey.AliasEQ("old")).Only(ctx)
			x.NoError(err)
			x.True(was.Equal(*old.DateRevoked), "a key ended before was moved to %v", old.DateRevoked)
		})
	}
}

// epochWriters is each function that writes `Holder.date_invalidated`, as the
// file it is in and its name, and whether it calls what stamps the keys the write
// ends -- which `Schedule` would pass without, since it revokes every key at
// the same moment. A write is through ent, or in a patch of a holder, said as
// it is made or set on it after. What a generator wrote is not read, being what
// these write with; and a holder's `Add` is refused it (`undated_test.go`).
func epochWriters(t *testing.T) map[string]bool {
	t.Helper()
	x := require.New(t)
	named := func(e ast.Expr) string {
		if v, ok := e.(*ast.SelectorExpr); ok {
			return v.Sel.Name
		}

		return ""
	}

	out := map[string]bool{}
	x.NoError(filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(filepath.ToSlash(path), "../")
		if d.IsDir() {
			switch rel {
			case "ts", ".git", "rstr", "internal/ent", "server/bare", "server/pd":
				return filepath.SkipDir
			}

			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			writes, stamps := false, false
			ast.Inspect(fn, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					switch named(n.Fun) {
					case "SetDateInvalidated", "SetNillableDateInvalidated":
						writes = true
					case "signsOut", "SignOut":
						stamps = true
					}
				case *ast.AssignStmt:
					for _, l := range n.Lhs {
						writes = writes || named(l) == "DateInvalidated"
					}
				case *ast.CompositeLit:
					if named(n.Type) != "HolderPatchRequest_builder" {
						return true
					}
					for _, e := range n.Elts {
						if kv, ok := e.(*ast.KeyValueExpr); ok {
							k, ok := kv.Key.(*ast.Ident)
							writes = writes || ok && k.Name == "DateInvalidated"
						}
					}
				}

				return true
			})
			if writes {
				out[rel+" "+fn.Name.Name] = stamps
			}
		}

		return nil
	}))

	return out
}

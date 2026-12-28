package cmd

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/protobuf-orm/ent/dialect"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"
	"github.com/lesomnus/payday/rbac"

	"github.com/lesomnus/roster/internal/ent"
	entmigrate "github.com/lesomnus/roster/internal/ent/migrate"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/session"
)

// TestTheGateReadsOfSomebodyOnlyWhatItUses: the reads of a holder's row made
// on every call -- whose tenant somebody is, what a policy file grants them,
// whose a console's cookie is -- name the columns they use and no other.
//
// A holder's row carries JSON: the profile, the app's `data`, and the
// portrait, kilobytes of images a person. A read of the whole row fetched and
// parsed all of it for a caller who asked to list their sites. Written against
// the statements, through a client that keeps them, since what each answers
// is the same either way and only what it asked for differs.
func TestTheGateReadsOfSomebodyOnlyWhatItUses(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()

	drv, dsn := pdtest.DB(t)
	s, err := Build(ctx, Config{
		Db:    config.DbConfig{Driver: drv, Dsn: dsn},
		Watch: config.WatchConfig{Broker: config.BrokerMemory},
	})
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	x.NoError(entmigrate.NewSchema(s.Drv).Create(ctx))

	tenant, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: tenant.GetId()}.Build(),
		Alias:  "erin",
	}.Build())
	x.NoError(err)
	who := pdid.Id(v.GetId())
	of := pdid.Id(tenant.GetId())

	var (
		mu    sync.Mutex
		asked []string
	)
	db := ent.NewClient(ent.Driver(dialect.Debug(s.Drv, func(vs ...any) {
		mu.Lock()
		defer mu.Unlock()
		for _, v := range vs {
			if q, ok := v.(string); ok {
				asked = append(asked, q)
			}
		}
	})))
	reset := func() {
		mu.Lock()
		defer mu.Unlock()
		asked = nil
	}

	// What the statements that read `table` named of it.
	read := func(t *testing.T, table string) []string {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()

		column := regexp.MustCompile(`["` + "`" + `]` + table + `["` + "`" + `]\.["` + "`" + `](\w+)["` + "`" + `]`)
		from := regexp.MustCompile(`(?i)\bFROM\s+["` + "`" + `]` + table + `["` + "`" + `]`)

		var out []string
		seen := false
		for _, q := range asked {
			q, _, _ = strings.Cut(strings.TrimPrefix(q, "driver.Query: query="), " args=")
			if !from.MatchString(q) {
				continue
			}
			seen = true
			// The select list, which is what the statement fetches: the
			// columns its condition names are not.
			list, _, _ := strings.Cut(q, " FROM ")
			require.NotContains(t, list, "*", "a statement that names no column fetches every one")
			for _, m := range column.FindAllStringSubmatch(list, -1) {
				out = append(out, m[1])
			}
		}
		require.True(t, seen, "no statement read %s: %q", table, asked)

		slices.Sort(out)
		return slices.Compact(out)
	}

	t.Run("whose tenant somebody is", func(t *testing.T) {
		x := require.New(t)
		reset()

		got, err := TenantOf(db)(ctx, who)
		x.NoError(err)
		x.Equal(of, got)
		x.Equal([]string{"id", "tenant_id"}, read(t, "holder"))
	})

	t.Run("what a policy file grants them", func(t *testing.T) {
		x := require.New(t)
		reset()

		named := ""
		gs, err := configuredGrants(ctx, db, who.Uuid(), []rbac.Source{
			rbac.SourceFunc(func(_ context.Context, name string) ([]rbac.Grant, error) {
				named = name
				return []rbac.Grant{{Methods: []string{"roster.HolderService/Get"}}}, nil
			}),
		})
		x.NoError(err)
		x.Len(gs, 1)
		x.Equal("@"+of.Uuid().String()+"/"+who.Uuid().String(), named)
		x.Equal([]string{"id", "tenant_id"}, read(t, "holder"))
		x.Equal([]string{"id"}, read(t, "tenant"))
	})

	t.Run("whose a console's cookie is", func(t *testing.T) {
		x := require.New(t)

		store := session.New(db, audit.Contents{})
		x.NoError(store.Put(ctx, authsession.Session{
			Key:     "a-cookie",
			Id:      who.String(),
			Grant:   frame.Whole(),
			Expires: time.Now().Add(time.Hour),
		}))
		reset()

		got, err := store.Get(ctx, "a-cookie")
		x.NoError(err)
		x.Equal(who.String(), got.Id)
		x.Equal(of.String(), got.TenantId)
		x.Equal([]string{"date_expired", "date_invalidated", "date_started", "id", "tenant_id"}, read(t, "holder"))
	})
}

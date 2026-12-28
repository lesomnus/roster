package doorpg

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/auth/authsession/storetest"
	"github.com/lesomnus/payday/pdtest"
)

func TestABadSessionDSNKeepsItsSecret(t *testing.T) {
	for _, dsn := range []string{"", " ", "password='no-closing-quote"} {
		_, err := Open(t.Context(), dsn)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "no-closing-quote")
	}
}

func database(t *testing.T) string {
	t.Helper()
	if os.Getenv(pdtest.Postgres) == "" {
		t.Skip("set PDTEST_POSTGRES to test Door's session store")
	}
	_, dsn := pdtest.DB(t)
	return dsn
}

func replica(t *testing.T, dsn string) *DB {
	t.Helper()
	db, err := Open(t.Context(), dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

func TestDoorSessions(t *testing.T) {
	dsn := database(t)
	db := replica(t, dsn)
	storetest.Run(t, func(t *testing.T) (authsession.Store, authsession.Session) {
		return db.Site(t.Name()), authsession.Session{Id: "erin", TenantId: "acme"}
	})
}

func TestARevocationIsSeenAtTheNextRequestOnEitherReplica(t *testing.T) {
	x, ctx := require.New(t), t.Context()
	dsn := database(t)
	a, b := replica(t, dsn), replica(t, dsn)
	writer, reader := a.Site("reports"), b.Site("reports")
	sibling := b.Site("files")
	browser := authsession.New(writer)
	other := authsession.New(reader)
	mint := func(subject string) authsession.Session {
		v, cookie, err := browser.Mint(ctx, authsession.Session{
			Id: subject, Held: map[string]string{"id_token": "logout-hint"},
		})
		x.NoError(err)
		x.Equal(v.Key, cookie.Value)
		return v
	}

	first := mint("erin")
	var digest []byte
	x.NoError(a.pool.QueryRow(ctx, "SELECT digest FROM roster_door_session").Scan(&digest))
	x.Equal(authsession.Digest(first.Key), digest)
	v, err := other.Read(ctx, first.Key)
	x.NoError(err)
	x.Equal(first.Held, v.Held)
	_, err = sibling.Get(ctx, first.Key)
	x.ErrorIs(err, authsession.ErrNoSession)

	// Even an identical key under a different site is a different row.
	x.NoError(sibling.Put(ctx, first))
	v, err = reader.Revoke(ctx, first.Key)
	x.NoError(err)
	x.Equal(first.Held, v.Held)
	_, err = writer.Revoke(ctx, first.Key)
	x.ErrorIs(err, authsession.ErrNoSession)
	x.ErrorIs(writer.Renew(ctx, first.Key, time.Now().Add(time.Hour)), authsession.ErrNoSession)
	_, err = browser.Read(ctx, first.Key)
	x.ErrorIs(err, authsession.ErrNoSession)
	_, err = other.Read(ctx, first.Key)
	x.ErrorIs(err, authsession.ErrNoSession)

	one, two, third := mint("erin"), mint("erin"), mint("kim")
	n, err := reader.RevokeSubject(ctx, "erin")
	x.NoError(err)
	x.EqualValues(2, n)
	for _, key := range []string{one.Key, two.Key} {
		_, err = browser.Read(ctx, key)
		x.ErrorIs(err, authsession.ErrNoSession)
	}
	_, err = browser.Read(ctx, third.Key)
	x.NoError(err)
	_, err = sibling.Get(ctx, first.Key)
	x.NoError(err)

	// A failed deletion must never look like a confirmed sign-out.
	broken, cancel := context.WithCancel(ctx)
	cancel()
	_, err = reader.Revoke(broken, third.Key)
	x.Error(err)
	x.NotErrorIs(err, authsession.ErrNoSession)
	_, err = other.Read(broken, third.Key)
	x.ErrorIs(err, auth.ErrUnavailable)
	_, err = browser.Read(ctx, third.Key)
	x.NoError(err)
}

func TestASignInSweepsABoundedBatch(t *testing.T) {
	x, ctx := require.New(t), t.Context()
	db := replica(t, database(t))
	_, err := db.pool.Exec(ctx, `
		INSERT INTO roster_door_session (site, digest, subject, tenant, grant_bits, expires_at, idle_at)
		SELECT 'reports', int4send(n), 'old', 'acme', '', now() + interval '1 hour', now() - interval '1 minute'
		FROM generate_series(1, 65) AS n`)
	x.NoError(err)

	var left int
	for _, want := range []int{1, 0} {
		_, _, err := authsession.New(db.Site("reports")).Mint(ctx, authsession.Session{Id: "new"})
		x.NoError(err)
		x.NoError(db.pool.QueryRow(ctx, "SELECT count(*) FROM roster_door_session WHERE subject = 'old'").Scan(&left))
		x.Equal(want, left)
	}
}

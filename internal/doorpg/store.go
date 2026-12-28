// Package doorpg keeps the browser sessions of sites that need immediate
// revocation across Door replicas. The site owns these sessions, independently
// of Roster's admin and user consoles and the issuer. Protect the table like
// the OIDC client itself. A session includes the ID token held by payday.
package doorpg

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lesomnus/payday/auth/authsession"
)

// DB is one pool shared by the sites of this Door.
type DB struct{ pool *pgxpool.Pool }

// Open selects writable connections even when the DSN lists several hosts.
// Each authentication reads the primary. There is no cache after a revocation.
func Open(ctx context.Context, dsn string) (*DB, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("door: a PostgreSQL session DSN is required")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("door: invalid PostgreSQL session DSN")
	}
	cfg.ConnConfig.ValidateConnect = pgconn.ValidateConnectTargetSessionAttrsReadWrite
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("door: cannot open PostgreSQL session pool")
	}
	// One transaction in one query. Even IF NOT EXISTS can race another
	// replica creating the same table at first startup.
	if _, err := pool.Exec(ctx, `
		SELECT pg_advisory_xact_lock(hashtext('roster_door_session'));
		CREATE TABLE IF NOT EXISTS roster_door_session (
			site text COLLATE "C" NOT NULL,
			digest bytea NOT NULL,
			subject text COLLATE "C" NOT NULL,
			tenant text NOT NULL,
			credential bytea,
			grant_bits bytea NOT NULL,
			authenticated_at timestamptz,
			expires_at timestamptz,
			idle_at timestamptz,
			held jsonb,
			PRIMARY KEY (site, digest)
		);
		CREATE INDEX IF NOT EXISTS roster_door_session_subject ON roster_door_session (site, subject);
		CREATE INDEX IF NOT EXISTS roster_door_session_expiry ON roster_door_session ((LEAST(expires_at, idle_at)));
	`); err != nil {
		pool.Close()
		return nil, errors.New("door: cannot initialize PostgreSQL sessions, check the primary and schema permissions")
	}
	return &DB{pool}, nil
}

func (db *DB) Close() error {
	db.pool.Close()
	return nil
}

// Site scopes every operation to the configured site, including revocation.
func (db *DB) Site(site string) *Store { return &Store{db.pool, site} }

// Store is the session table seen by one site.
type Store struct {
	pool *pgxpool.Pool
	site string
}

var _ authsession.Store = (*Store)(nil)

func stamp(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: !t.IsZero()}
}

// Put only inserts. Each sign-in also reclaims a bounded batch of expired
// rows. PostgreSQL's LEAST ignores a NULL deadline. Sessions.Read still
// checks both clocks independently of when the next sign-in occurs.
func (s *Store) Put(ctx context.Context, v authsession.Session) error {
	grant, err := authsession.MarshalGrant(v.Grant)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		WITH expired AS (
			SELECT site, digest FROM roster_door_session
			WHERE LEAST(expires_at, idle_at) <= now()
			ORDER BY LEAST(expires_at, idle_at)
			LIMIT 64 FOR UPDATE SKIP LOCKED
		), swept AS (
			DELETE FROM roster_door_session d USING expired e
			WHERE d.site = e.site AND d.digest = e.digest
		)
		INSERT INTO roster_door_session (site, digest, `+fields+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		s.site, authsession.Digest(v.Key), v.Id, v.TenantId, v.CredentialId,
		grant, stamp(v.DateAuthenticated), stamp(v.Expires), stamp(v.Idle), v.Held)
	return err
}

const fields = `subject, tenant, credential, grant_bits, authenticated_at, expires_at, idle_at, held`

func read(row pgx.Row, key string) (authsession.Session, error) {
	var v authsession.Session
	var grant []byte
	var at, expires, idle pgtype.Timestamptz
	err := row.Scan(&v.Id, &v.TenantId, &v.CredentialId, &grant, &at, &expires, &idle, &v.Held)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, authsession.ErrNoSession
	}
	if err != nil {
		return authsession.Session{}, err
	}
	v.Grant, err = authsession.UnmarshalGrant(grant)
	if err != nil {
		return authsession.Session{}, err
	}
	v.Key = key
	v.DateAuthenticated, v.Expires, v.Idle = at.Time, expires.Time, idle.Time
	return v, nil
}

func (s *Store) Get(ctx context.Context, key string) (authsession.Session, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+fields+` FROM roster_door_session WHERE site = $1 AND digest = $2`,
		s.site, authsession.Digest(key))
	return read(row, key)
}

// Renew cannot recreate a session deleted by another replica.
func (s *Store) Renew(ctx context.Context, key string, idle time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE roster_door_session SET idle_at = $3 WHERE site = $1 AND digest = $2`,
		s.site, authsession.Digest(key), stamp(idle))
	if err == nil && tag.RowsAffected() == 0 {
		return authsession.ErrNoSession
	}
	return err
}

func (s *Store) Del(ctx context.Context, key string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM roster_door_session WHERE site = $1 AND digest = $2`,
		s.site, authsession.Digest(key))
	return err
}

// Revoke ends the session and returns its logout hint in one database round
// trip. A missing session and a deletion that could not be confirmed are
// different answers.
func (s *Store) Revoke(ctx context.Context, key string) (authsession.Session, error) {
	row := s.pool.QueryRow(ctx, `
		DELETE FROM roster_door_session WHERE site = $1 AND digest = $2 RETURNING `+fields,
		s.site, authsession.Digest(key))
	return read(row, key)
}

// RevokeSubject signs this person out of this site on every replica. It
// leaves the issuer session and admission to a future sign-in alone.
func (s *Store) RevokeSubject(ctx context.Context, subject string) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM roster_door_session WHERE site = $1 AND subject = $2`,
		s.site, subject)
	return tag.RowsAffected(), err
}

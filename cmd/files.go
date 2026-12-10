package cmd

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/lesomnus/flob"

	"github.com/lesomnus/payday/asset"
	"github.com/lesomnus/payday/config"
)

// The files a plane keeps, and where.
//
// roster keeps small files of its own -- a person's picture, at two sizes --
// and keeps them through payday's file store (`asset`), one store a plane.
// One a plane and never one for two: the schema is the same in both planes,
// since an operator is a holder of the control plane, and a plane's pass
// takes away what none of **its** rows refers to, so a store two planes
// shared would be one whose every file was the other plane's to lose.
//
// # In the plane's own database, unless a directory is named
//
// The data plane keeps its files in `assets.dir` when it is written, and in
// its own database otherwise; the control plane in its own database always.
// So a deployment that writes nothing keeps every picture in the database it
// already backs up, beside the row that refers to it: one thing to back up,
// and a snapshot that holds the rows and their files from the same moment.
// What that costs is the database's -- the bytes are in its backups and its
// replication -- and what roster keeps is a picture of each person, tens of
// kilobytes.
//
// [Config.AssetStores], handed in by code, stands in for either: memory, for a
// test that wants it. It is the data plane's alone; the control plane is
// built from a config without it, so the two never share one.

// assetsOf is the one place a plane's store is opened: the stores handed in by
// code, `dir`, or the plane's own database. Its second answer makes the
// tables the store needs where they are in the database, and is nil where
// they are not ([Server.MakeFileTables]).
func assetsOf(c config.AssetsConfig, handed flob.Stores, db *sql.DB, dialect string) (*asset.Store, func(context.Context) error, error) {
	switch {
	case handed != nil:
		s, err := c.On(handed)
		return s, nil, err
	case c.Dir != "":
		s, err := c.Store()
		return s, nil, err
	}

	var d flob.SqlDialect
	switch dialect {
	case config.DialectPostgres:
		d = flob.SqlPostgres
	case config.DialectSQLite:
		d = flob.SqlSqlite
	default:
		return nil, nil, fmt.Errorf("assets: with no assets.dir the files are kept in the plane's database, which is PostgreSQL or SQLite, and this one speaks %q", dialect)
	}

	// The upload's limit is the table's, so that the two cannot disagree: a
	// file the store took that the tables would not, or the other way.
	most := c.MaxUploadSize
	if most == 0 {
		most = asset.DefaultUploadLimit
	}

	stores, err := flob.NewSqlStores(flob.SqlConfig{DB: db, Dialect: d, MaxBlobSize: most})
	if err != nil {
		return nil, nil, fmt.Errorf("assets: %w", err)
	}
	s, err := c.On(stores)
	if err != nil {
		return nil, nil, err
	}

	return s, stores.Init, nil
}

// MakeFileTables makes the tables this plane's files are kept in, where they
// are kept in its database, and does nothing where they are not.
//
// Where the plane's own tables are made and nowhere else: `cli.Migrate`, which
// `roster init` runs and a start with `db.migrate: true`. A process that serves
// without either makes no table, as it makes none of its own.
func (s *Server) MakeFileTables(ctx context.Context) error {
	if s.fileTables == nil {
		return nil
	}
	if err := s.fileTables(ctx); err != nil {
		return fmt.Errorf("assets: %w", err)
	}

	return nil
}

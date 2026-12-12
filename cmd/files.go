package cmd

import (
	"context"
	"database/sql"

	"github.com/lesomnus/flob"

	"github.com/lesomnus/payday/asset"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/pd"
)

// The files a plane keeps, and where.
//
// roster keeps small files of its own -- a person's picture, at two sizes --
// and keeps them through payday's file store (`asset`), one store a plane.
// One a plane and never one for two: the schema is the same in both planes,
// since an operator is a holder of the control plane, and a plane erases a
// picture's files once none of **its** rows refers to them (`pd.AssetErase`
// asks that plane's rows alone), so a store two planes shared would be one
// whose every file was the other plane's to lose.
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
// In payday's terms that is `assets.database: true` where the block names no
// `dir`: payday's default is no files at all, and roster's is the database,
// since a person's picture is one of roster's own fields and a deployment
// with nowhere to keep it would refuse every picture. An operator who writes
// `database: true` says what is already so; one who writes it with `dir` is
// refused as payday refuses it.
//
// [Config.AssetStores], handed in by code, stands in for either: memory, for a
// test that wants it. It is the data plane's alone; the control plane is
// built from a config without it, so the two never share one.

// assetsOf is the one place a plane's store is opened: the stores handed in by
// code, or what the block says on the plane's database, the database where
// it names no directory (`config.AssetsConfig.In`).
func assetsOf(c config.AssetsConfig, handed flob.Stores, db *sql.DB, dialect string) (*asset.Store, error) {
	if handed != nil {
		return c.On(handed)
	}
	if c.Dir == "" {
		c.Database = true
	}

	return c.In(db, dialect)
}

// MakeFileTables makes the tables this plane's files are kept in, where they
// are kept in its database, and does nothing where they are not
// (`asset.Store.Init`).
//
// Where the plane's own tables are made and nowhere else: `cli.Migrate`, which
// `roster init` runs and a start with `db.migrate: true`. A process that serves
// without either makes no table, as it makes none of its own.
func (s *Server) MakeFileTables(ctx context.Context) error {
	return s.Assets.Init(ctx)
}

// erasing is how a plane's stack lets the files of a picture replaced or taken
// away go (`server/core/portrait.go`): `pd.AssetErase` on that plane's rows and
// store, as forgetting somebody erases theirs. Nil with no store.
func erasing(db *ent.Client, files *asset.Store) core.Erase {
	if files == nil {
		return nil
	}

	return func(ctx context.Context, tenant pdid.Id, digests []string) ([]string, error) {
		erased, _, err := pd.AssetErase(ctx, db, files, tenant, digests)

		return erased, err
	}
}

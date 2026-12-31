//go:build js && wasm

package embedded

import (
	"context"
	"crypto/rand"
	"errors"

	"github.com/lesomnus/payday/config"
	_ "github.com/lesomnus/payday/config/dbsqlite3wasm"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/wasm/schema"
)

func (c Config) database() (config.DbConfig, error) {
	if c.Db != (config.DbConfig{}) {
		return config.DbConfig{}, errors.New("embedded: leave Db empty in a browser worker, each Open creates its own in-memory database")
	}
	if c.Watch.Broker != "" && c.Watch.Broker != config.BrokerMemory && c.Watch.Broker != config.BrokerNone {
		return config.DbConfig{}, errors.New("embedded: choose the memory or none broker in a browser worker")
	}

	// A name per Open keeps this database apart from the app's and from any
	// other roster in the worker. SQLite's memdb shares names with a leading
	// slash. A single connection serializes writes on the worker's one thread.
	return config.DbConfig{
		Driver:       "sqlite3-wasm",
		Dsn:          "file:/roster-" + rand.Text() + "?vfs=memdb",
		MaxOpenConns: 1,
	}, nil
}

func ready(ctx context.Context, s *cmd.Server, _ cmd.Config) error {
	if err := schema.Load(ctx, s.Db); err != nil {
		return err
	}

	// The script creates the file tables. Just as in wasm/main.go the store
	// must also write the row identifying their layout.
	return s.MakeFileTables(ctx)
}

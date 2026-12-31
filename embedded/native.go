//go:build !js || !wasm

package embedded

import (
	"context"

	"github.com/lesomnus/payday/config"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/native"
)

func (c Config) database() (config.DbConfig, error) {
	return c.Db, nil
}

func ready(ctx context.Context, s *cmd.Server, c cmd.Config) error {
	return native.Ready(ctx, s, c)
}

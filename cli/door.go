package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/cfg"
	"github.com/lesomnus/xli/flg"
	"golang.org/x/sync/errgroup"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/door"
	"github.com/lesomnus/roster/internal/doorbrowser"
)

// NewCmdDoor is `roster door`: what a reverse proxy's forward-auth asks for an
// app with no sign-in of its own (`package door`).
//
// `serve` is the door as a process of its own, for `roster account`'s reason;
// `roster serve` opens the same thing when `door:` names an address. Either
// way a deployment runs roster's image and writes no code.
func NewCmdDoor(l *cfg.Loader[cmd.Config], c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:     "door",
		Brief:    "what a reverse proxy asks for an app with no sign-in of its own, which takes a person's key",
		Commands: xli.Commands{newCmdDoorServe(l, c), newCmdDoorRevoke(c)},
		Handler:  xli.RequireSubcommand(),
	}
}

func newCmdDoorServe(l *cfg.Loader[cmd.Config], c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "serve",
		Brief: "answer the proxy's forward-auth and serve any configured browser sites on their own listener",
		// Bound to `door:`; see `cli/account.go`.
		Flags: flg.Flags{
			cfg.Bind(l, &c.Door.Addr, &flg.String{Name: "listen", Brief: "where to speak HTTP; :4181 if empty"}),
			cfg.Bind(l, &c.Door.Connect, &flg.String{Name: "connect", Brief: "roster's data plane over HTTP (server.http, with allow_web): http(s)://host:port"}),
			cfg.BindText(l, &c.Door.Key, &flg.String{Name: "key", Brief: "the door's own key at roster: rk_… with --tenant, or a tenant's rt_…, or one reference as the whole value, '${file:/run/key}' or '${env:NAME}' in single quotes"}),
			cfg.Bind(l, &c.Door.Tenant, &flg.String{Name: "tenant", Brief: "whose people the door knows, by alias; with a deployment key, and refused beside a tenant's own"}),
			cfg.Bind(l, &c.Door.App, &flg.String{Name: "app", Brief: "the door's alias at roster, which a person's key is for"}),
			cfg.Bind(l, &c.Door.Account, &flg.String{Name: "account", Brief: "the account front door as a caller reaches it, where a refusal says a key is asked for"}),
		},
		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			ctx, stop, err := telemetry(ctx, c, "roster-door")
			if err != nil {
				return err
			}
			defer stop()

			// The block, with the flags bound above already in it.
			dc := c.Door
			if dc.Connect == "" {
				return errors.New("--connect (or door.connect): where roster speaks HTTP, server.http with allow_web")
			}
			if dc.Addr == "" {
				dc.Addr = ":4181"
			}

			return serveDoor(ctx, dc)
		}),
	}
}

// serveDoor answers a forward-auth until ctx is done. Told a [cmd.DoorConfig]
// and nothing else, for the reason `serveAccount` is: two callers build it the
// same way.
func serveDoor(ctx context.Context, dc cmd.DoorConfig) error {
	var browser *doorbrowser.Service
	d, err := dc.Handlers(log.From(ctx), func(keys *bearer.Callers) (map[string]door.Site, error) {
		b := dc.Browser
		s, err := doorbrowser.Open(ctx, b.Sites, b.Postgres, keys)
		if err != nil {
			return nil, err
		}
		browser = s
		return s.Sites, nil
	})
	if browser != nil {
		defer browser.Close()
	}
	if err != nil {
		return err
	}

	// Bind every socket before serving any. A browser must never reach
	// the private endpoint that trusts the reverse proxy's headers.
	private, err := cmd.Listen(ctx, dc.Addr)
	if err != nil {
		return err
	}
	var public net.Listener
	if browser != nil {
		public, err = cmd.Listen(ctx, dc.Browser.Addr)
		if err != nil {
			private.Close()
			return fmt.Errorf("door.browser.addr: %w", err)
		}
	}

	var keys net.Listener
	if d.JWKS != nil {
		keys, err = cmd.Listen(ctx, dc.Assertion.KeyAddr())
		if err != nil {
			private.Close()
			if public != nil {
				public.Close()
			}
			return fmt.Errorf("door.assertion.jwks_addr: %w", err)
		}
	}

	// All listeners take the same grace on shutdown. A listener failure
	// stops the others before the shared session store is closed.
	g, ctx := errgroup.WithContext(ctx)
	start := func(name string, l net.Listener, handler http.Handler) {
		log.From(ctx).InfoContext(ctx, name, slog.String("addr", l.Addr().String()))
		srv := &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       2 * time.Minute,
			MaxHeaderBytes:    64 << 10,
		}
		g.Go(func() error { return cmd.ServeUntil(ctx, srv, l) })
	}
	start("door", private, d.ForwardAuth)
	if keys != nil {
		start("door.assertion.jwks", keys, d.JWKS)
	}
	if browser != nil {
		start("door.browser", public, browser)
	}
	return g.Wait()
}

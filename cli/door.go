package cli

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/cfg"
	"github.com/lesomnus/xli/flg"

	"github.com/lesomnus/roster/cmd"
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
		Commands: xli.Commands{newCmdDoorServe(l, c)},
		Handler:  xli.RequireSubcommand(),
	}
}

func newCmdDoorServe(l *cfg.Loader[cmd.Config], c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "serve",
		Brief: "answer a reverse proxy's forward-auth, at every path; for the proxy alone, and not the internet",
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
	d, err := dc.Build(log.From(ctx))
	if err != nil {
		return err
	}

	l, err := cmd.Listen(ctx, dc.Addr)
	if err != nil {
		return err
	}
	log.From(ctx).InfoContext(ctx, "door", slog.String("addr", l.Addr().String()))

	// The door at every path, and no path beside it that says the process is
	// up: a deployment asks the socket. With the clocks the SCIM endpoint's
	// listener has, since the headers a proxy asks with are a stranger's.
	srv := &http.Server{
		Handler:           d,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	// Stopped as roster's own listeners stop: a request in flight is answered,
	// under the one grace from the signal.
	return cmd.ServeUntil(ctx, srv, l)
}

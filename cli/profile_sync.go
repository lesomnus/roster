package cli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
	"golang.org/x/sync/errgroup"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/profilepull"
)

// NewCmdProfile provides the operator's side of display profiles. The same
// local connection as the entity commands records each read and write.
func NewCmdProfile(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:     "profile",
		Brief:    "refresh display profiles on the box",
		Commands: xli.Commands{NewCmdProfileSync(c)},
		Handler:  xli.RequireSubcommand(),
	}
}

func NewCmdProfileSync(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "sync",
		Brief: "refresh a tenant's Slack and GitHub snapshots as the named operator",
		Flags: flg.Flags{
			&flg.String{Name: "tenant", Brief: "the tenant alias (required)"},
			&flg.String{Name: "email-domain", Brief: "limit Slack to verified addresses at this exact lowercase domain"},
			&flg.String{Name: "interval", Brief: "wait this long between completed passes, e.g. 6h (default once)"},
			&flg.String{Name: "slack-listen", Brief: "listen for POST /slack/events at this address alongside --interval"},
			&flg.String{Name: "slack-team", Brief: "the one Slack workspace ID allowed to notify this tenant"},
			&flg.String{Name: "slack-signing-secret-file", Brief: "file containing the Slack app's signing secret"},
		},
		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			tenant, _ := flg.Find[string](cl, "tenant")
			if tenant == "" {
				return invocation(errors.New("--tenant: name the tenant by alias"))
			}
			domain, _ := flg.Find[string](cl, "email-domain")
			if domain != "" && !bearer.ValidEmailDomain(domain) {
				return invocation(errors.New("--email-domain: expected an exact lowercase domain"))
			}
			var interval time.Duration
			if raw, _ := flg.Find[string](cl, "interval"); raw != "" {
				v, err := time.ParseDuration(raw)
				if err != nil || v <= 0 {
					return invocation(errors.New("--interval: expected a positive duration"))
				}
				interval = v
			}
			if c.Client.Addr != "" && !c.Client.Local {
				return invocation(errors.New("profile sync runs on the box only. Use --HAL with the local database configuration"))
			}
			listen, _ := flg.Find[string](cl, "slack-listen")
			team, _ := flg.Find[string](cl, "slack-team")
			path, _ := flg.Find[string](cl, "slack-signing-secret-file")
			if listen == "" && team == "" && path == "" {
				return runProfileSync(ctx, cl, c, tenant, domain, interval, "", nil)
			}
			if listen == "" || team == "" || path == "" || interval == 0 {
				return invocation(errors.New("Slack events require --interval, --slack-listen, --slack-team and --slack-signing-secret-file together"))
			}
			events, err := slackListener(team, path)
			if err != nil {
				return invocation(err)
			}
			l, err := cmd.Listen(ctx, listen)
			if err != nil {
				return err
			}
			srv := &http.Server{
				Handler: events, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second,
				WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
			}
			group, ctx := errgroup.WithContext(ctx)
			group.Go(func() error { return cmd.ServeUntil(ctx, srv, l) })
			group.Go(func() error { return runProfileSync(ctx, cl, c, tenant, domain, interval, team, events.Members()) })
			return group.Wait()
		}),
	}
}

func slackListener(team, path string) (*profilepull.SlackEvents, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("--slack-signing-secret-file: cannot open file")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4096+3)) // allow CRLF and detect overflow
	if err != nil {
		return nil, errors.New("--slack-signing-secret-file: cannot read file")
	}
	return profilepull.NewSlackEvents(team, b)
}

// One worker serializes events and full passes. An event never moves the
// next scheduled pass, even if updates arrive faster than they can be read.
func runProfileSync(ctx context.Context, cl *xli.Command, c *cmd.Config, tenant, domain string, interval time.Duration, team string, members <-chan string) error {
	var member string
	var next time.Time
	for ctx.Err() == nil {
		// Recheck the operator and release the connection before waiting.
		conn, close, err := local{c}.Connect(ctx)
		if err != nil {
			if next.IsZero() {
				return err
			}
			cl.Printf("profile sync: local connection unavailable\n")
		} else {
			var result profilepull.Report
			if member == "" {
				result, err = profilepull.Sync(ctx, conn, tenant, domain, account.EnvSecret)
			} else {
				result, err = profilepull.SyncSlackMember(ctx, conn, tenant, domain, team, member, account.EnvSecret)
			}
			close()
			if ctx.Err() != nil {
				return nil
			}
			cl.Printf("updated %d  cleared %d  unchanged %d  failed %d\n", result.Updated, result.Cleared, result.Unchanged, result.Failed)
			if interval == 0 {
				return err
			}
			if err != nil {
				cl.Printf("profile sync: refresh incomplete. The next scheduled pass will retry.\n")
			}
		}
		if member == "" {
			next = time.Now().Add(interval)
		}
		member = ""
		if delay := time.Until(next); delay > 0 {
			select {
			case <-ctx.Done():
				return nil
			case member = <-members:
			case <-time.After(delay):
			}
		}
	}
	return nil
}

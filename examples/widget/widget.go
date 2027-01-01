// Package main is an app that people call from a terminal: a server with a
// little API, and the command line of it, in one binary.
//
// It is here for what it does not have. Nothing below takes a password, waits
// for a browser, keeps a token, renews one, reads one or ends one:
//
//   - the server mounts two handlers of roster's. `terminal.Way` says where
//     its people sign in, and `relying.Api` says who somebody is that calls it.
//     What they may call is `reach`'s, asked in payday's gate;
//   - the command line mounts `authcmd`, which is `widget auth login`, `logout`
//     and `status`, and sends its own calls with what that kept.
//
// So the two addresses a deployment decides, its issuer's and its account
// app's, are flags of the server and nothing the command line knows
// (`docs/usage/command-line.md`).
//
//	widget serve --roster roster:50051 --key-file key --tenant acme \
//		--account https://account.acme.example --tls-cert cert.pem --tls-key key.pem
//
//	export WIDGET_SERVER=https://widget.acme.example
//	widget auth login
//	widget list
//
// At roster it is installed as any app is (`docs/apps.md`), with [calls] for
// what it asks there and `/widget.*/*` for what it serves.
//
// # What it is not
//
// It is no payday app: those have a schema, and what is written by hand below,
// the service and its client, is generated for them. And it is neither of the
// other two apps here: `examples/product` signs a browser in at the issuer, and
// `examples/sso` puts a provider in front of roster.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/gate"
	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/spin"

	"github.com/lesomnus/roster/authcmd"
	"github.com/lesomnus/roster/person"
	"github.com/lesomnus/roster/reach"
	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/standing"
	"github.com/lesomnus/roster/tenancy"
	"github.com/lesomnus/roster/terminal"
)

// app is this app's proto package, and what it is called in the tenants it is
// installed in.
const app = "widget"

const (
	service = "widget.WidgetService"
	me      = "/" + service + "/Me"
	list    = "/" + service + "/List"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := newCmd().Run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "widget:", err)
		os.Exit(pdcmd.ExitCode(err))
	}
}

func newCmd() *xli.Command {
	return &xli.Command{Name: app, Commands: xli.Commands{newCmdServe(), authcmd.NewCmdAuth(signIn), newCmdList()}}
}

// The command line.

// signIn is the whole of what this app says of signing in.
//
// Its server is whichever the person says, so where they sign in is that
// server's word. An app with one deployment knows both, and pins the second, so
// that a server which is not the one it is taken for cannot have a password
// typed somewhere of its own (`signin.Config.Pinned`):
//
//	authcmd.New(app, "https://widget.acme.example", authcmd.Pinned(terminal.Way{
//		Account: "https://account.acme.example", App: app,
//	}))
func signIn(context.Context) (*authcmd.Auth, error) {
	a, err := authcmd.New(app, server())
	if err != nil {
		return nil, err
	}
	a.MethodSets = map[string][]string{"read": {me, list}}
	a.Who = func(ctx context.Context, cred credentials.PerRPCCredentials) (string, error) {
		return call(ctx, cred, me)
	}

	return a, nil
}

func newCmdList() *xli.Command {
	return &xli.Command{
		Name:  "list",
		Brief: "the widgets there are",
		Handler: xli.OnRun(func(ctx context.Context, cmd *xli.Command, next xli.Next) error {
			a, err := signIn(ctx)
			if err != nil {
				return err
			}
			v, err := call(ctx, a.Credentials(), list)
			if err != nil {
				return err
			}
			cmd.Println(v)

			return next(ctx)
		}),
	}
}

// server is where this app's server is: a deployment's own address, and the one
// thing its command line is told.
func server() string { return os.Getenv("WIDGET_SERVER") }

// call is one call of the API, as whoever cred is.
func call(ctx context.Context, cred credentials.PerRPCCredentials, method string) (string, error) {
	u, err := url.Parse(server())
	if err != nil || u.Scheme != "https" {
		return "", errors.New("WIDGET_SERVER: the server's address, https://…")
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "443")
	}
	conn, err := grpc.NewClient(host, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})), grpc.WithPerRPCCredentials(cred))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	var out wrapperspb.StringValue
	err = conn.Invoke(ctx, method, &emptypb.Empty{}, &out)

	return out.GetValue(), err
}

// The server.

// config is what a deployment says.
type config struct {
	Roster         string // roster's data plane, and
	RosterInsecure bool   // whether it is dialed in plaintext
	Key            string // the app's key at roster
	Tenant         string // whose people this serves, beside a deployment key

	Way terminal.Way // where they sign in from a terminal
}

// calls is what the app calls at roster: the `--allow` it is installed with.
func calls(c config) []string {
	v := slices.Concat(tenancy.MethodsOf(tenancy.Config{Key: c.Key, Tenant: c.Tenant}), relying.ApiMethods, standing.Methods, reach.Methods, person.Methods)
	slices.Sort(v)

	return slices.Compact(v)
}

// serving is the server as one handler, and what runs beside it: the API and,
// at the same address, where a terminal signs in to it.
func serving(ctx context.Context, c config) (http.Handler, []spin.Spinner, error) {
	if err := c.Way.Check(); err != nil {
		return nil, nil, err
	}
	conn, err := tenancy.Dial(c.Roster, tenancy.Dialing{Insecure: c.RosterInsecure})
	if err != nil {
		return nil, nil, err
	}
	context.AfterFunc(ctx, func() { conn.Close() })
	t, err := tenancy.New(tenancy.Config{Conn: conn, Key: c.Key, Tenant: c.Tenant})
	if err != nil {
		return nil, nil, err
	}
	as := t.AsOne()
	accounts, err := standing.New(standing.Config{Conn: conn, As: as})
	if err != nil {
		return nil, nil, err
	}
	reaches, err := reach.New(reach.Config{Conn: conn, As: as})
	if err != nil {
		return nil, nil, err
	}
	people, err := person.New(person.Config{Conn: conn, As: as})
	if err != nil {
		return nil, nil, err
	}

	// Who is calling, whichever way they signed in.
	api := relying.ApiConfig{Conn: conn, As: as, Accounts: accounts, Issuer: c.Way.Issuer, Audience: c.Way.Audience}
	if c.Way.Issuer != "" {
		api.ClientIDs = []string{c.Way.ClientId}
	}
	who, err := relying.Api(ctx, api)
	if err != nil {
		return nil, nil, err
	}
	g := grpc.NewServer(grpc.ChainUnaryInterceptor(
		auth.InterceptorUnary(app, who, auth.ResolverFunc(framed), auth.PublicDefault),
		gate.Unary(policy{reaches}),
	))
	g.RegisterService(&grpc.ServiceDesc{
		ServiceName: service,
		HandlerType: (*any)(nil),
		Methods: []grpc.MethodDesc{
			method(me, func(ctx context.Context) (string, error) {
				v, err := people.Of(ctx, frame.Must(ctx).Actor)

				return v.Alias, err
			}),
			method(list, func(context.Context) (string, error) { return "a left-handed one\na round one", nil }),
		},
	}, nil)

	m := http.NewServeMux()
	m.Handle(terminal.WayPath, c.Way.Handler())
	m.Handle("/"+service+"/", g)

	return m, []spin.Spinner{
		accounts.Follower("widget.roster-standing", func(context.Context, standing.Standing) error { return nil }),
		reaches.Follower("widget.roster-reach"),
	}, nil
}

// framed is the caller as payday's gate reads one. This app keeps no rows of its
// people, so who roster said they are is all there is.
func framed(_ context.Context, id auth.Identity) (*frame.Frame, error) {
	actor, err := pdid.Parse(id.Id)
	if err != nil {
		return nil, err
	}
	tenant, err := pdid.Parse(id.TenantId)
	if err != nil {
		return nil, err
	}

	return frame.New(actor, tenant, id.Grant), nil
}

// policy is what somebody may call here: what their roles at this app name, as
// roster answers it.
type policy struct{ reaches *reach.Holders }

func (p policy) May(ctx context.Context, c gate.Call) error {
	return p.reaches.May(ctx, c.Actor, c.Action)
}

func (p policy) Where(_ context.Context, c gate.Call) (frame.Tenants, error) {
	return frame.Only(c.Tenant), nil
}

// method is one that takes nothing and answers a string, which `protoc` writes
// for an app with a schema.
func method(full string, f func(context.Context) (string, error)) grpc.MethodDesc {
	return grpc.MethodDesc{
		MethodName: full[strings.LastIndex(full, "/")+1:],
		Handler: func(srv any, ctx context.Context, dec func(any) error, icp grpc.UnaryServerInterceptor) (any, error) {
			in := &emptypb.Empty{}
			if err := dec(in); err != nil {
				return nil, err
			}

			return icp(ctx, in, &grpc.UnaryServerInfo{Server: srv, FullMethod: full}, func(ctx context.Context, _ any) (any, error) {
				v, err := f(ctx)

				return wrapperspb.String(v), err
			})
		},
	}
}

func newCmdServe() *xli.Command {
	var c config
	var listen, keyFile, cert, certKey string
	return &xli.Command{
		Name:  "serve",
		Brief: "the server",
		Flags: flg.Flags{
			&flg.String{Name: "listen", Brief: "where to serve; :8443 when not said"},
			&flg.String{Name: "tls-cert", Brief: "serve TLS with this certificate", Required: true},
			&flg.String{Name: "tls-key", Brief: "and its key", Required: true},
			&flg.String{Name: "roster", Brief: "roster's data plane, host:port", Required: true},
			&flg.Switch{Name: "roster-insecure", Brief: "dial roster in plaintext"},
			&flg.String{Name: "key-file", Brief: "where this app's key at roster is", Required: true},
			&flg.String{Name: "tenant", Brief: "whose people this serves, where the key is a deployment's"},
			&flg.String{Name: "account", Brief: "the tenant's account app, https://…"},
			&flg.String{Name: "issuer", Brief: "the issuer, https://…, where there is one"},
			&flg.String{Name: "client-id", Brief: "the public client a terminal is there"},
			&flg.String{Name: "audience", Brief: "what this API is called there"},
		},
		Handler: xli.OnRun(func(ctx context.Context, cmd *xli.Command, next xli.Next) error {
			listen = ":8443"
			for name, to := range map[string]*string{
				"listen": &listen, "tls-cert": &cert, "tls-key": &certKey, "roster": &c.Roster, "key-file": &keyFile, "tenant": &c.Tenant,
				"account": &c.Way.Account, "issuer": &c.Way.Issuer, "client-id": &c.Way.ClientId, "audience": &c.Way.Audience,
			} {
				flg.VisitP(cmd, name, to)
			}
			c.RosterInsecure, _ = flg.Find[bool](cmd, "roster-insecure")
			if c.Way.Account != "" {
				c.Way.App = app
			}
			key, err := os.ReadFile(keyFile)
			if err != nil {
				return err
			}
			c.Key = strings.TrimSpace(string(key))

			g, ctx := errgroup.WithContext(ctx)
			h, loops, err := serving(ctx, c)
			if err != nil {
				return err
			}
			s := &http.Server{Addr: listen, Handler: h, ReadHeaderTimeout: 10 * time.Second}
			g.Go(func() error { return spin.Run(ctx, slices.Values(loops)) })
			g.Go(func() error {
				<-ctx.Done()
				ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				defer cancel()

				return s.Shutdown(ctx)
			})
			g.Go(func() error {
				if err := s.ListenAndServeTLS(cert, certKey); !errors.Is(err, http.ErrServerClosed) {
					return err
				}

				return nil
			})
			if err := g.Wait(); err != nil {
				return err
			}

			return next(ctx)
		}),
	}
}

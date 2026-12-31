package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

// scimIntent joins a shell decision to the operator's control-plane audit
// entry, including a refused attempt. Give only Intent the operator's frame.
// The ordinary shell interceptor then records the unframed call, with the
// same trace and the operator named by --as, as on every other local RPC.
func scimIntent(at *cmd.Server, by cmd.Operator) grpc.UnaryServerInterceptor {
	record := cmd.Intent(at.Control.Ent)
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		switch info.FullMethod {
		case app.TenantService_ReviewScim_FullMethodName, app.TenantService_ConfigureScim_FullMethodName, app.TenantService_RecoverScim_FullMethodName:
			ctx = frame.Into(ctx, frame.New(by.Id, by.Tenant, frame.Grant{}))
			return record(ctx, req, info, func(ctx context.Context, req any) (any, error) {
				return next(frame.Without(ctx), req)
			})
		default:
			return next(ctx, req)
		}
	}
}

// A decision carries the versions the operator saw. Never fetch a fresher
// version here, even when a request has to be repeated after a timeout.
func newCmdScimProtection(to pdcmd.Connector) *xli.Command {
	group := &xli.Command{
		Name:  "protection",
		Brief: "inspect and review directory suspensions, set limits and protect recovery administrators",
		Synop: "Use inspect first. A held departure can leave access in place. For an urgent departure, suspend one holder by UUID. " +
			"At the box, roster --HAL --as admin scim protection inspect @acme works independently of tenant sign-in.",
		Handler: xli.RequireSubcommand(),
	}
	for _, op := range []struct{ name, brief string }{
		{"inspect", "show the hold, limits, recovery administrators and a page of reviews as JSON"},
		{"history", "show a page of decisions and their reasons as JSON"},
		{"configure", "replace all three limits and leave any current hold in place"},
		{"approve", "allow one fresh matching request per review until the approval expires"},
		{"discard", "resolve selected requests without applying them"},
		{"resume", "lift the tenant hold after resolving all pending reviews and correcting the source"},
		{"designate", "protect a recovery administrator without granting any roles"},
		{"remove", "withdraw a recovery designation and leave the account in place"},
		{"drill", "record a successful independent recovery drill"},
		{"suspend", "immediately suspend one holder, even a protected administrator"},
	} {
		c := &xli.Command{
			Name: op.name, Brief: op.brief,
			Args: arg.Args{&pdcmd.ArgRef{Name: "TENANT", Brief: "the tenant by @alias or UUID"}},
			Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, _ xli.Next) error {
				call, err := scimDecision(cl)
				if err != nil {
					return invocation(err)
				}
				conn, close, err := to.Connect(ctx)
				if err != nil {
					return err
				}
				defer close()
				reply, err := call(ctx, app.NewTenantServiceClient(conn))
				if err != nil {
					return err
				}
				if cl.Name == "inspect" || cl.Name == "history" {
					return pdcmd.Json.Print(cl, reply)
				}
				return nil
			}),
		}
		if op.name == "inspect" || op.name == "history" {
			c.Flags = flg.Flags{&flg.Uint32{Name: "page", Brief: "page number starting at zero"}}
		} else {
			c.Flags = flg.Flags{
				&flg.Uint32{Name: "revision", Required: true, Brief: "the tenant protection revision from inspect"},
				&flg.String{Name: "reason", Required: true, Brief: "why you are taking this action, 1 to 500 characters, or - to read from stdin"},
			}
		}
		switch op.name {
		case "inspect":
			c.Flags = append(c.Flags, &flg.String{Name: "state", Brief: "held (including approved), applied or resolved. Omit for all"})
		case "history":
			c.Flags = append(c.Flags, &flg.String{Name: "review", Brief: "show the history of this review UUID only"})
		case "configure":
			c.Flags = append(c.Flags,
				&flg.Duration{Name: "window", Required: true, Brief: "rolling window, 1m to 24h in whole seconds"},
				&flg.Uint32{Name: "maximum", Required: true, Brief: "maximum distinct people in the window, 1 to 1000000"},
				&flg.Uint32{Name: "percent", Required: true, Brief: "percent of managed people, 1 to 100"})
		case "approve", "discard":
			c.Args = append(c.Args, &arg.RestStrings{Name: "REVIEW", Brief: "one UUID:REVISION from inspect per selected review, up to 100"})
			c.Flags = append(c.Flags, &flg.Uint32{Name: "count", Brief: "confirm the exact number selected, required for more than one"})
			if op.name == "approve" {
				c.Flags = append(c.Flags, &flg.Duration{Name: "ttl", Required: true, Brief: "approval lifetime, 1m to 1h in whole seconds"})
			}
		case "designate", "remove", "drill", "suspend":
			c.Args = append(c.Args, &arg.String{Name: "HOLDER", Brief: "the holder's UUID"})
			c.Synop = "Deployment operator only. At the box use --HAL --as NAME on the root command."
		}
		group.Commands = append(group.Commands, c)
	}
	return group
}

type scimCall func(context.Context, app.TenantServiceClient) (proto.Message, error)

// Prepare the request before opening either database or dialing the server.
func scimDecision(cl *xli.Command) (scimCall, error) {
	tenant, _ := arg.Get[pdcmd.Ref](cl, "TENANT")
	if err := tenant.Expect(pd.TenantDomain); err != nil {
		return nil, err
	}
	ref := &app.TenantRef{}
	if err := tenant.Fill(ref.ProtoReflect()); err != nil {
		return nil, err
	}
	page, _ := flg.Get[uint32](cl, "page")
	switch cl.Name {
	case "inspect":
		state, _ := flg.Get[string](cl, "state")
		switch state {
		case "", "held", "applied", "resolved":
		default:
			return nil, errors.New("--state must be held, applied or resolved")
		}
		req := app.TenantScimProtectionRequest_builder{Ref: ref, State: state, Page: page}.Build()
		return func(ctx context.Context, t app.TenantServiceClient) (proto.Message, error) {
			return t.ScimProtection(ctx, req)
		}, nil
	case "history":
		req := app.TenantScimHistoryRequest_builder{Ref: ref, Page: page}.Build()
		if raw, ok := flg.Get[string](cl, "review"); ok {
			id, err := scimID(raw, pd.ScimDeactivationDomain)
			if err != nil {
				return nil, fmt.Errorf("--review: %w", err)
			}
			req.SetReview(id.Bytes())
		}
		return func(ctx context.Context, t app.TenantServiceClient) (proto.Message, error) {
			return t.ScimHistory(ctx, req)
		}, nil
	}

	revision, _ := flg.Get[uint32](cl, "revision")
	if revision == 0 {
		return nil, errors.New("--revision must be the positive revision from inspect")
	}
	reason, _ := flg.Get[string](cl, "reason")
	if reason == "-" {
		const limit = 500*utf8.UTFMax + 2 // include a possible trailing CRLF
		b, err := io.ReadAll(io.LimitReader(cl, limit+1))
		if err != nil {
			return nil, err
		}
		if len(b) > limit {
			return nil, errors.New("--reason exceeds 500 characters")
		}
		reason = string(b)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > 500 {
		return nil, errors.New("--reason must be 1 to 500 characters")
	}

	switch cl.Name {
	case "configure":
		w, _ := flg.Get[time.Duration](cl, "window")
		n, _ := flg.Get[uint32](cl, "maximum")
		percent, _ := flg.Get[uint32](cl, "percent")
		if w < time.Minute || w > 24*time.Hour || w%time.Second != 0 {
			return nil, errors.New("--window must be 1m to 24h in whole seconds")
		}
		if n == 0 || n > 1_000_000 || percent == 0 || percent > 100 {
			return nil, errors.New("--maximum must be 1 to 1000000 and --percent must be 1 to 100")
		}
		req := app.TenantConfigureScimRequest_builder{
			Ref: ref, Revision: revision, Reason: reason,
			Policy: app.ScimPolicy_builder{WindowSeconds: uint32(w / time.Second), Maximum: n, Percent: percent}.Build(),
		}.Build()
		return func(ctx context.Context, t app.TenantServiceClient) (proto.Message, error) {
			return t.ConfigureScim(ctx, req)
		}, nil
	case "approve", "discard", "resume":
		req := app.TenantReviewScimRequest_builder{Ref: ref, Revision: revision, Reason: reason, Decision: cl.Name}.Build()
		if cl.Name != "resume" {
			items, err := scimSelection(cl)
			if err != nil {
				return nil, err
			}
			req.SetItems(items)
		}
		if cl.Name == "approve" {
			ttl, _ := flg.Get[time.Duration](cl, "ttl")
			if ttl < time.Minute || ttl > time.Hour || ttl%time.Second != 0 {
				return nil, errors.New("--ttl must be 1m to 1h in whole seconds")
			}
			req.SetTtlSeconds(uint32(ttl / time.Second))
		}
		return func(ctx context.Context, t app.TenantServiceClient) (proto.Message, error) {
			return t.ReviewScim(ctx, req)
		}, nil
	case "designate", "remove", "drill", "suspend":
		raw, _ := arg.Get[string](cl, "HOLDER")
		holder, err := scimID(raw, pd.HolderDomain)
		if err != nil {
			return nil, fmt.Errorf("HOLDER: %w", err)
		}
		req := app.TenantRecoverScimRequest_builder{
			Ref: ref, Revision: revision, Reason: reason, Action: cl.Name, Holder: holder.Bytes(),
		}.Build()
		return func(ctx context.Context, t app.TenantServiceClient) (proto.Message, error) {
			return t.RecoverScim(ctx, req)
		}, nil
	}
	return nil, errors.New("unknown SCIM operation")
}

func scimID(raw string, kind pdid.Domain) (pdid.Id, error) {
	id, err := pdid.Parse(raw)
	if err != nil || id.Domain() != kind || id == pdid.None(kind) {
		return pdid.Nil, fmt.Errorf("expected a %s UUID", kind)
	}
	return id, nil
}

func scimSelection(cl *xli.Command) ([]*app.ScimSelection, error) {
	selected, _ := arg.Get[[]string](cl, "REVIEW")
	if len(selected) == 0 || len(selected) > 100 {
		return nil, errors.New("select 1 to 100 reviews as UUID:REVISION")
	}
	count, ok := flg.Get[uint32](cl, "count")
	if (!ok && len(selected) > 1) || (ok && int(count) != len(selected)) {
		return nil, fmt.Errorf("--count must confirm the %d selected reviews", len(selected))
	}
	seen := make(map[pdid.Id]bool)
	items := make([]*app.ScimSelection, 0, len(selected))
	for _, entry := range selected {
		raw, version, _ := strings.Cut(entry, ":")
		id, err := scimID(raw, pd.ScimDeactivationDomain)
		if err != nil {
			return nil, fmt.Errorf("REVIEW: %w", err)
		}
		rev, err := strconv.ParseUint(version, 10, 32)
		if err != nil || rev == 0 {
			return nil, errors.New("each review needs its own positive revision as UUID:REVISION")
		}
		if seen[id] {
			return nil, errors.New("a review may be selected only once")
		}
		seen[id] = true
		items = append(items, app.ScimSelection_builder{Id: id.Bytes(), Revision: uint32(rev)}.Build())
	}
	return items, nil
}

//go:build js && wasm

// Album asks the roster it runs in a worker for a member's name. No listener
// outside that worker, no application backend and no persistent state.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"syscall/js"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/embedded"
	"github.com/lesomnus/roster/rstr"
)

//go:embed album.yaml
var document []byte

const tenant = "studio"

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	err := run(ctx)
	cancel()
	if err != nil {
		js.Global().Call("postMessage", err.Error())
		os.Exit(1)
	}
	js.Global().Call("postMessage", "Closed and reopened empty")
}

func run(ctx context.Context) error {
	doc, err := embedded.ParseDocument("album.yaml", document)
	if err != nil {
		return err
	}
	app := embedded.App{Tenant: tenant, Document: doc}
	cfg := embedded.Config{Watch: config.WatchConfig{Broker: config.BrokerNone}}

	// A database setting intended for the native app must be refused.
	persistent := cfg
	persistent.Db = config.DbConfig{Driver: "sqlite3", Dsn: "file:album.db"}
	if r, err := embedded.Open(ctx, persistent); err == nil {
		return errors.Join(errors.New("accepted a persistent database"), r.Close())
	}

	if err := visit(ctx, cfg, app); err != nil {
		return err
	}
	return empty(ctx, cfg, app)
}

// Installing before seeding must fail. Close even this short-lived roster.
// Do it both while another roster has the tenant and again after it closes.
func empty(ctx context.Context, cfg embedded.Config, app embedded.App) (err error) {
	r, err := embedded.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, r.Close()) }()

	if _, err := r.Install(ctx, app); status.Code(err) != codes.NotFound {
		return fmt.Errorf("expected an unknown tenant in a fresh roster, got %v", err)
	}
	return nil
}

func visit(ctx context.Context, cfg embedded.Config, app embedded.App) (err error) {
	r, err := embedded.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, r.Close()) }()

	seed, err := r.Seed(ctx, embedded.Seeding{Tenant: tenant, Holder: rstr.HolderAdministers})
	if err != nil {
		return err
	}
	if _, err := r.Install(ctx, app); err != nil {
		return err
	}
	if err := empty(ctx, cfg, app); err != nil {
		return fmt.Errorf("second roster: %w", err)
	}

	// Only these fixed demo names go through Own and As.
	kim, err := r.Own().Holder().Add(ctx, rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: seed.Tenant.Bytes()}.Build(), Alias: "kim", Name: "Kim",
	}.Build())
	if err != nil {
		return err
	}
	conn, err := r.Dial()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()

	person, err := r.As(tenant, "kim")(ctx)
	if err != nil {
		return err
	}
	me, err := rstr.NewMeServiceClient(conn).Get(person, rstr.MeGetRequest_builder{}.Build())
	if err != nil {
		return err
	}
	if !bytes.Equal(me.GetTenant(), seed.Tenant.Bytes()) || !bytes.Equal(me.GetId(), kim.GetId()) {
		return errors.New("Me.Get answered for a different person")
	}

	album, err := r.As(tenant, app.Document.Name)(ctx)
	if err != nil {
		return err
	}
	holders := rstr.NewHolderServiceClient(conn)
	ref := rstr.HolderRef_builder{Id: me.GetId()}.Build()
	get := rstr.HolderGetRequest_builder{
		Ref: ref, Select: rstr.HolderSelect_builder{Name: proto.Bool(true)}.Build(),
	}.Build()
	h, err := holders.Get(album, get)
	if err != nil {
		return err
	}
	_, denied := holders.Disable(album, rstr.HolderDisableRequest_builder{Ref: ref}.Build())
	if status.Code(denied) != codes.PermissionDenied {
		return fmt.Errorf("expected Disable to be refused, got %v", denied)
	}
	js.Global().Call("postMessage", fmt.Sprintf("Album can read %s's name. Disable returned %s.", h.GetName(), status.Code(denied)))

	id, err := pdid.From(kim.GetId())
	if err != nil {
		return err
	}
	if err := r.Forget(ctx, id); err != nil {
		return err
	}
	if _, err := holders.Get(album, get); status.Code(err) != codes.NotFound {
		return fmt.Errorf("expected a forgotten holder, got %v", err)
	}
	return nil
}

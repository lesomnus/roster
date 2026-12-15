package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/lesomnus/xli"

	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
)

// newCmdSignOut is `roster sign-out`, the sibling of `roster sign-in`: it
// ends the key this terminal calls with, and then removes it from where
// `sign-in --out` wrote it.
//
// # The key first, and the file second
//
// The key is ended by presenting it (`ApiKeyService/Renounce`), which a key
// may call whatever its list names: a terminal handed a key that names a read
// and nothing else signs out all the same. Ended, it is no token at the next
// asking and its name is free for the next `sign-in` to take.
//
// The file is removed after, and only where the configuration reads the key
// from one (`client.auth.credential: ${file:…}`, which is what `sign-in`
// says to write). A file left behind holds a key that opens nothing; a key
// left alive behind a removed file is a credential somebody may still hold.
// So the order is that one, and where the second fails it says the first
// happened.
//
// # A tenant's key and nothing else
//
// Refused in words, before anything is called, where the configured credential
// is not a tenant's key (`rt_`): a deployment's key is the deployment's, and
// a slug under `plain` is no key at all. The server refuses the rest on its
// own (`keys.Renounced`).
func newCmdSignOut(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "sign-out",
		Brief: "end the key this terminal calls with, then remove it from the file sign-in wrote",

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			if c.Client.Local || c.Client.Addr == "" {
				return errors.New("sign-out ends the key this terminal calls a running roster with, and a local run has none: " +
					"name client.addr, and the key in client.auth.credential")
			}

			key, err := c.Client.Auth.Credential.Value()
			if err != nil {
				return fmt.Errorf("client.auth.credential: %w", err)
			}
			if s := strings.ToLower(c.Client.Auth.Scheme); (s != "" && s != "bearer") || !strings.HasPrefix(key, app.PrefixTenant) {
				return fmt.Errorf("client.auth.credential is not a tenant's key (%s…): sign-out ends a key `sign-in` handed this terminal, and nothing else", app.PrefixTenant)
			}

			v, err := app.NewApiKeyServiceClient(pdcmd.MustConn(ctx)).Renounce(ctx, app.ApiKeyRenounceRequest_builder{}.Build())
			if err != nil {
				return err
			}
			cl.Printf("the key is ended (%s): it opens nothing from now.\n", v.GetDateErased().AsTime().Format(time.RFC3339))

			path, ok := keptIn(c.Client.Auth.Credential.Ref())
			if !ok {
				cl.Printf("client.auth.credential names no file, so nothing was removed: take the key out of where it is configured.\n")

				return nil
			}
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("the key is ended, and %s, which holds it, was not removed: %w", path, err)
			}
			cl.Printf("%s is removed.\n", path)

			return nil
		}),
	}
}

// keptIn is the file a credential is read from, where it is given as
// `${file:…}`, the way `sign-in` says to configure the key it wrote.
func keptIn(ref string) (string, bool) {
	path, ok := strings.CutPrefix(ref, "${file:")
	if !ok {
		return "", false
	}
	path, ok = strings.CutSuffix(path, "}")

	return path, ok && path != ""
}

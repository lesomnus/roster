package cmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/door"
	app "github.com/lesomnus/roster/rstr"
)

// The door as a deployment runs it (#819): `door:` in the file, opened by
// `roster serve`, and `roster door serve`. What it answers about a request is
// `door`'s own tests' and `rostertest/door_test.go`'s.

// doorBlock is a `door:` whole, as a file writes it, with its key at `key`.
func doorBlock(key string) string {
	return `door:
  addr: 127.0.0.1:4181
  connect: http://roster:8080
  key: ${file:` + key + `}
  tenant: acme
  app: door
  account: https://account.example.com
  life: 720h
  headers:
    X-Who: id
  browser:
    auth: http://oauth2-proxy:4180/oauth2/auth
    sign_in: https://auth.example.com/oauth2/start?rd={url}
`
}

// rosterSays runs the command line as a shell does, over a file saying `yaml`, and
// answers with what it printed.
func rosterSays(t *testing.T, yaml string, args ...string) (cmd.Config, string, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "roster.yaml")
	require.NoError(t, os.WriteFile(file, []byte(yaml), 0o600))

	c, out := cmd.Config{}, &bytes.Buffer{}
	k := cli.Cmd(&c)
	k.Writer, k.ErrWriter = out, io.Discard
	err := k.Run(t.Context(), append([]string{"--config", file}, args...))

	return c, out.String(), err
}

// TestTheDoorsBlockIsReadFromTheFileAndFromVariables: and printed with its key
// left out, whether or not the key's file is there, since a command at the box
// reads the block before the key is made.
func TestTheDoorsBlockIsReadFromTheFileAndFromVariables(t *testing.T) {
	want := cmd.DoorConfig{
		Addr: "127.0.0.1:4181", Connect: "http://roster:8080", Tenant: "acme", App: "door",
		Account: "https://account.example.com", Life: 720 * time.Hour,
		Headers: map[string]string{"X-Who": "id"},
		Browser: cmd.DoorBrowser{Auth: "http://oauth2-proxy:4180/oauth2/auth", SignIn: "https://auth.example.com/oauth2/start?rd={url}"},
	}

	t.Run("the file", func(t *testing.T) {
		x := require.New(t)
		c, out, err := rosterSays(t, doorBlock("/nowhere/door.key"), "config")
		x.NoError(err, "stopped by a key that is not made yet")
		x.Contains(out, "${file:/nowhere/door.key}")
		got := c.Door
		got.Key = cmd.Token{}
		x.Equal(want, got)
	})

	t.Run("variables", func(t *testing.T) {
		x := require.New(t)
		for name, v := range map[string]string{
			"ADDR": want.Addr, "CONNECT": want.Connect, "KEY": "rk_secret", "TENANT": want.Tenant, "APP": want.App,
			"ACCOUNT": want.Account, "LIFE": "720h", "HEADERS": "X-Who=id",
			"BROWSER_AUTH": want.Browser.Auth, "BROWSER_SIGN_IN": want.Browser.SignIn,
		} {
			t.Setenv("ROSTER_DOOR_"+name, v)
		}
		c, out, err := rosterSays(t, "", "config")
		x.NoError(err)
		x.NotContains(out, "rk_secret")
		x.Contains(out, "<redacted>")
		key, err := c.Door.Key.Value()
		x.NoError(err)
		x.Equal("rk_secret", key)
		got := c.Door
		got.Key = cmd.Token{}
		x.Equal(want, got)
	})

	t.Run("config env", func(t *testing.T) {
		x := require.New(t)
		_, out, err := rosterSays(t, doorBlock("/nowhere/door.key"), "config", "env")
		x.NoError(err)
		for _, name := range []string{"ADDR", "CONNECT", "KEY", "TENANT", "APP", "ACCOUNT", "LIFE", "HEADERS", "EMAIL_DOMAIN", "SERVICES", "BROWSER_AUTH", "BROWSER_SIGN_IN"} {
			x.Contains(strings.Fields(out), "ROSTER_DOOR_"+name)
		}
	})
}

// Omission inherits both fields. An override replaces both, so the public
// page can ask for an identifier alone without receiving an address.
func TestDoorHeaderPoliciesFromTheFileAndEnvironment(t *testing.T) {
	const base = `door:
  addr: :4181
  connect: http://roster:8080
  key: rk_example
  tenant: acme
  app: door
  account: https://account.example.com
`
	const policy = `  headers: {X-User: id, X-Email: verified_email, X-Name: alias}
  email: {domain: example.com}
  services:
    - id: wiki
      hosts: [wiki.example.com]
      permission: /door.Wiki/Enter
    - id: page
      hosts: [page.example.com]
      permission: /door.Page/Enter
      headers: {X-User: id}
    - id: lab
      hosts: [lab.example.com]
      permission: /door.Lab/Enter
      headers: {X-User: id, X-Work: verified_email}
      email: {domain: lab.example.com}
    - id: status
      hosts: [status.example.com]
      permission: /door.Status/Enter
      headers: {}
`
	check := func(t *testing.T, file string) {
		t.Helper()
		x := require.New(t)
		c, out, err := rosterSays(t, file, "config")
		x.NoError(err)
		x.NotContains(out, "rk_example")
		x.Contains(out, "verified_email")
		x.NoError(c.Meant())
		_, err = c.Door.Build(nil)
		x.NoError(err)
		x.Equal(map[string]string{"X-User": "id", "X-Email": "verified_email", "X-Name": "alias"}, c.Door.Headers)
		x.Equal(&door.EmailPolicy{Domain: "example.com"}, c.Door.Email)
		x.Len(c.Door.Services, 4)
		wiki, page, lab := c.Door.Services[0], c.Door.Services[1], c.Door.Services[2]
		x.Nil(wiki.Headers)
		x.Nil(wiki.Email)
		x.Equal(map[string]string{"X-User": "id"}, page.Headers)
		x.Nil(page.Email)
		x.Equal(map[string]string{"X-User": "id", "X-Work": "verified_email"}, lab.Headers)
		x.Equal(&door.EmailPolicy{Domain: "lab.example.com"}, lab.Email)
		x.Equal(map[string]string{}, c.Door.Services[3].Headers, "an explicit empty mapping must not inherit")
		x.Nil(c.Door.Services[3].Email)
	}
	t.Run("file", func(t *testing.T) { check(t, base+policy) })
	t.Run("variables", func(t *testing.T) {
		t.Setenv("ROSTER_DOOR_HEADERS", "X-User=id,X-Email=verified_email,X-Name=alias")
		t.Setenv("ROSTER_DOOR_EMAIL_DOMAIN", "example.com")
		t.Setenv("ROSTER_DOOR_SERVICES", `[
			{"id":"wiki","hosts":["wiki.example.com"],"permission":"/door.Wiki/Enter"},
			{"id":"page","hosts":["page.example.com"],"permission":"/door.Page/Enter","headers":{"X-User":"id"}},
			{"id":"lab","hosts":["lab.example.com"],"permission":"/door.Lab/Enter","headers":{"X-User":"id","X-Work":"verified_email"},"email":{"domain":"lab.example.com"}},
			{"id":"status","hosts":["status.example.com"],"permission":"/door.Status/Enter","headers":{}}
		]`)
		check(t, base)
	})
}

// tokenOf is a [cmd.Token] that is `v` itself, or the reference it writes.
func tokenOf(t *testing.T, v string) cmd.Token {
	t.Helper()
	var k cmd.Token
	require.NoError(t, k.UnmarshalText([]byte(v)))

	return k
}

// aDoorBlock is a block that is meant.
func aDoorBlock(t *testing.T) cmd.DoorConfig {
	t.Helper()

	return cmd.DoorConfig{
		Addr: "127.0.0.1:0", Connect: "http://roster:8080", Key: tokenOf(t, "rk_x"), Tenant: "acme",
		App: "door", Account: "https://account.example.com",
	}
}

// TestADoorsBlockThatMakesNoDoorIsRefusedInItsOwnWords: each thing the door
// and its reading of a key refuse, by the key of the file that says it.
func TestADoorsBlockThatMakesNoDoorIsRefusedInItsOwnWords(t *testing.T) {
	require.NoError(t, aDoorBlock(t).Meant())
	tenants := aDoorBlock(t)
	tenants.Key, tenants.Tenant = tokenOf(t, "rt_x"), ""
	require.NoError(t, tenants.Meant(), "a tenant's own key says its tenant")
	mailed := aDoorBlock(t)
	mailed.Browser = cmd.DoorBrowser{Auth: "http://oauth2-proxy:4180", SignIn: "https://auth.example.com/start?as=kim@example.com&rd={url}"}
	require.NoError(t, mailed.Meant(), "an @ after the host is no credential")

	for _, tc := range []struct {
		name string
		with func(*cmd.DoorConfig)
		says []string
	}{
		{"no roster", func(c *cmd.DoorConfig) { c.Connect = "" }, []string{"door.connect"}},
		{"a roster that is no URL", func(c *cmd.DoorConfig) { c.Connect = "roster:8080" }, []string{"door.connect"}},
		{"no key", func(c *cmd.DoorConfig) { c.Key = cmd.Token{} }, []string{"door.key"}},
		{"a key of neither kind", func(c *cmd.DoorConfig) { c.Key = tokenOf(t, "hunter2") }, []string{"door.key"}},
		{"a key whose file is not there", func(c *cmd.DoorConfig) { c.Key = tokenOf(t, "${file:/nowhere/door.key}") }, []string{"door.key"}},
		{"a deployment's key and no tenant", func(c *cmd.DoorConfig) { c.Tenant = "" }, []string{"door.tenant"}},
		{"a tenant's key and a tenant", func(c *cmd.DoorConfig) { c.Key = tokenOf(t, "rt_x") }, []string{"door.tenant"}},
		{"no app", func(c *cmd.DoorConfig) { c.App = "" }, []string{"door.app"}},
		{"no account", func(c *cmd.DoorConfig) { c.Account = "" }, []string{"door.account"}},
		{"an account with a query", func(c *cmd.DoorConfig) { c.Account += "?a=b" }, []string{"door.account"}},
		{"a life under a minute", func(c *cmd.DoorConfig) { c.Life = time.Second }, []string{"door.life"}},
		{"a header that is none", func(c *cmd.DoorConfig) { c.Headers = map[string]string{"X Who": "id"} }, []string{"door.headers", "X Who"}},
		{"Authorization", func(c *cmd.DoorConfig) { c.Headers = map[string]string{"authorization": "id"} }, []string{"door.headers", "Authorization"}},
		{"a word there is not", func(c *cmd.DoorConfig) { c.Headers = map[string]string{"X-Who": "alais"} }, []string{"door.headers", "X-Who", `"alais"`, "alias", "verified_email"}},
		{"missing email policy", func(c *cmd.DoorConfig) {
			c.Headers = map[string]string{"X-User": "id", "X-Email": "verified_email"}
		}, []string{"door.email"}},
		{"unused email policy", func(c *cmd.DoorConfig) {
			c.Email = &door.EmailPolicy{Domain: "example.com"}
		}, []string{"door.email"}},
		{"noncanonical domain", func(c *cmd.DoorConfig) {
			c.Headers = map[string]string{"X-User": "id", "X-Email": "verified_email"}
			c.Email = &door.EmailPolicy{Domain: "Example.com"}
		}, []string{"door.email.domain"}},
		{"a sign-in proxy that is no URL", func(c *cmd.DoorConfig) { c.Browser.Auth = "oauth2-proxy" }, []string{"door.browser.auth"}},
		{"a roster with a password", func(c *cmd.DoorConfig) { c.Connect = "http://kim:hunter2@roster:8080" }, []string{"door.connect", "carries a credential"}},
		{"a roster with a user", func(c *cmd.DoorConfig) { c.Connect = "http://hunter2@roster:8080" }, []string{"door.connect", "carries a credential"}},
		{"an account with a password", func(c *cmd.DoorConfig) { c.Account = "https://kim:hunter2@account.example.com" }, []string{"door.account", "carries a credential"}},
		{"a sign-in proxy with a password", func(c *cmd.DoorConfig) { c.Browser.Auth = "http://kim:hunter2@oauth2-proxy:4180/oauth2/auth" }, []string{"door.browser.auth", "carries a credential"}},
		{"a sign-in proxy with a user", func(c *cmd.DoorConfig) { c.Browser.Auth = "http://hunter2@oauth2-proxy:4180" }, []string{"door.browser.auth", "carries a credential"}},
		{"where to sign in with a password", func(c *cmd.DoorConfig) {
			c.Browser = cmd.DoorBrowser{Auth: "http://oauth2-proxy:4180", SignIn: "https://kim:hunter2@auth.example.com/start?rd={url}"}
		}, []string{"door.browser.sign_in", "carries a credential"}},
		{"where to sign in with a user", func(c *cmd.DoorConfig) {
			c.Browser = cmd.DoorBrowser{Auth: "http://oauth2-proxy:4180", SignIn: "https://hunter2@auth.example.com"}
		}, []string{"door.browser.sign_in", "carries a credential"}},
		{"where to sign in and nobody to ask", func(c *cmd.DoorConfig) { c.Browser.SignIn = "https://auth.example.com" }, []string{"door.browser.auth", "door.browser.sign_in"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			c := aDoorBlock(t)
			tc.with(&c)
			err := c.Meant()
			x.Error(err)
			x.True(strings.HasPrefix(err.Error(), tc.says[0]), "named: %s", err)
			for _, v := range tc.says {
				x.Contains(err.Error(), v)
			}
			x.NotContains(err.Error(), "hunter2", "a credential was said back")
		})
	}

	t.Run("no addr is nowhere", func(t *testing.T) {
		require.NoError(t, cmd.Config{Door: cmd.DoorConfig{App: "door"}}.Meant())
	})
}

// TestTheDoorAsksThisDeploymentWhereItIsNotToldWhom: `connect` and `account`
// are what the file says already, and a start with nothing there to default to
// is refused, as is one where nothing there would read a key.
func TestTheDoorAsksThisDeploymentWhereItIsNotToldWhom(t *testing.T) {
	served := func(t *testing.T) cmd.Config {
		c := cmd.Config{
			Control: cmd.ControlConfig{Db: config.DbConfig{Driver: "sqlite3", Dsn: "control.db"}},
			Account: cmd.AccountConfig{Base: "https://account.example.org"},
			Door:    aDoorBlock(t),
		}
		c.Server.Http = config.HttpConfig{Addr: "127.0.0.1:8080", AllowWeb: true}
		c.Door.Connect, c.Door.Account = "", ""

		return c
	}

	t.Run("what the file says already", func(t *testing.T) {
		x := require.New(t)
		c := served(t)
		x.NoError(c.Meant())
		d, err := c.ServedDoor()
		x.NoError(err)
		x.Equal("http://127.0.0.1:8080", d.Connect)
		x.Equal("https://account.example.org", d.Account)

		c.Door.Connect, c.Door.Account = "http://roster:1", "https://account.example.com"
		d, err = c.ServedDoor()
		x.NoError(err)
		x.Equal("http://roster:1", d.Connect)
		x.Equal("https://account.example.com", d.Account)
	})

	for name, with := range map[string]func(*cmd.Config){
		"no HTTP listener":      func(c *cmd.Config) { c.Server.Http.Addr = "" },
		"one that takes no RPC": func(c *cmd.Config) { c.Server.Http.AllowWeb = false },
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			c := served(t)
			with(&c)
			err := c.Meant()
			for _, v := range []string{"door.connect", "server.http.addr", "server.http.allow_web"} {
				x.ErrorContains(err, v)
			}
			c.Door.Connect = "http://roster:8080"
			x.NoError(c.Meant(), "another listener was named")
		})
	}

	t.Run("no control plane", func(t *testing.T) {
		x := require.New(t)
		c := served(t)
		c.Control = cmd.ControlConfig{}
		err := c.Meant()
		x.ErrorContains(err, "door:")
		x.ErrorContains(err, "control.db.driver")
		c.Door.Connect = "http://roster:8080"
		x.NoError(c.Meant(), "another roster may have one")
	})
}

// TestADoorThatCannotBeOpenedStopsServeBeforeAnythingIsOpened: no database is
// made, and the data plane's address, which somebody else has here, is not
// tried. A command at the box is not stopped, since one makes the key.
func TestADoorThatCannotBeOpenedStopsServeBeforeAnythingIsOpened(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer taken.Close()

	for name, tc := range map[string]struct {
		with func(*cmd.DoorConfig)
		says string
	}{
		"a key whose file is not there":    {func(c *cmd.DoorConfig) { c.Key = tokenOf(t, "${file:/nowhere/door.key}") }, "door.key"},
		"a key of neither kind":            {func(c *cmd.DoorConfig) { c.Key = tokenOf(t, "hunter2") }, "door.key"},
		"a deployment's key and no tenant": {func(c *cmd.DoorConfig) { c.Tenant = "" }, "door.tenant"},
		"a tenant's key and a tenant":      {func(c *cmd.DoorConfig) { c.Key = tokenOf(t, "rt_x") }, "door.tenant"},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			dir := t.TempDir()
			c := cmd.Config{
				Db:      config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(dir, "roster.db"), Migrate: true},
				Watch:   config.WatchConfig{Broker: config.BrokerMemory},
				Spin:    config.SpinConfig{Lease: config.LeaseLocal},
				Control: cmd.ControlConfig{Db: config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(dir, "control.db"), Migrate: true}},
				Door:    aDoorBlock(t),
			}
			c.Server.Addr = taken.Addr().String()
			tc.with(&c.Door)

			x.ErrorContains(cli.NewCmdServe(&c).Run(t.Context(), nil), tc.says)
			made, err := os.ReadDir(dir)
			x.NoError(err)
			x.Empty(made, "a database was opened first")

			_, err = initRun(t, c)
			x.NoError(err, "a command at the box was stopped by the door")
		})
	}
}

// TestTheDoorsBlockNamesNoMethod: a file that still says `allow`, which the
// refusal wrote into what it asked for, is refused as any key nothing reads is,
// by both commands that open a door, and no database is made first.
func TestTheDoorsBlockNamesNoMethod(t *testing.T) {
	dir := t.TempDir()
	yaml := "db: { driver: sqlite3, dsn: \"file:" + filepath.Join(dir, "roster.db") + "\", migrate: true }\n" +
		"control: { db: { driver: sqlite3, dsn: \"file:" + filepath.Join(dir, "control.db") + "\", migrate: true } }\n" +
		doorBlock("/nowhere/door.key") + "  allow: [/door.Door/Pass]\n"
	for _, args := range [][]string{{"serve"}, {"door", "serve"}} {
		x := require.New(t)
		_, _, err := rosterSays(t, yaml, args...)
		x.ErrorContains(err, "door.allow: nothing reads this key", "%v", args)
		made, err := os.ReadDir(dir)
		x.NoError(err)
		x.Empty(made, "%v: a database was opened first", args)
	}
}

// TestInstallingTheDoorLeavesNothingToBind: with no `--serves`, what a tenant
// has of it is the door's holder and the role of roster's that says what its own
// key may call, bound to that holder and to nobody else. No role is the door's,
// so a person is given none to have a key.
func TestInstallingTheDoorLeavesNothingToBind(t *testing.T) {
	x := require.New(t)
	b := atTheBox(t)
	had := func() (roles, bindings map[string]bool) {
		s, err := cmd.Build(t.Context(), b.c)
		x.NoError(err)
		defer s.Close()
		roles, bindings = map[string]bool{}, map[string]bool{}
		rs, err := s.Ungated.Role().List(t.Context(), app.RoleListRequest_builder{Size: 100}.Build())
		x.NoError(err)
		for _, v := range rs.GetItems() {
			x.False(v.HasApp(), "%s is an app's", v.GetAlias())
			roles[v.GetAlias()] = true
		}
		bs, err := s.Ungated.Binding().List(t.Context(), app.BindingListRequest_builder{Size: 100}.Build())
		x.NoError(err)
		for _, v := range bs.GetItems() {
			x.False(v.HasApp(), "a binding for an app")
			bindings[string(v.GetId())] = true
		}

		return roles, bindings
	}

	roles, bindings := had()
	_, said, err := boxRun(t, at(b.c, "admin"), "", "app", "install", "--tenant", "newco", "--allow", strings.Join(bearer.Methods, ","), "door")
	x.NoError(err, said)
	x.Contains(said, "@newco/door may call 3 method(s) in newco through role door-app.")
	nowRoles, nowBindings := had()
	x.Len(nowBindings, len(bindings)+1)
	roles["door-app"] = true
	x.Equal(roles, nowRoles)
}

// TestTheDoorIsInstalledAsTheManualSays: the `--allow` of the one command
// `docs/relying-party.md` gives for it is `bearer.Methods`, which is what the
// door's own key asks of roster, and the rig's seed (`docker/customer.sh`)
// installs it with the same and nothing beside.
func TestTheDoorIsInstalledAsTheManualSays(t *testing.T) {
	for _, file := range []string{"../docs/relying-party.md", "../docker/customer.sh"} {
		t.Run(filepath.Base(file), func(t *testing.T) {
			x := require.New(t)
			b, err := os.ReadFile(file)
			x.NoError(err)

			var installs [][]string
			for line := range strings.Lines(strings.ReplaceAll(string(b), "\\\n", " ")) {
				line, _, _ = strings.Cut(line, ">")
				words := strings.Fields(line)
				if strings.HasPrefix(line, "roster ") && strings.Contains(line, " app install ") && words[len(words)-1] == "door" {
					installs = append(installs, words)
				}
			}
			x.Len(installs, 1, "the commands that install the door")
			words := installs[0]
			x.NotContains(words, "--serves", "the door declares no method")
			at := slices.Index(words, "--allow")
			x.Positive(at)
			x.ElementsMatch(bearer.Methods, strings.Split(words[at+1], ","))
		})
	}
}

// TestRosterDoorServeSaysWhatItIsMissing: which roster it asks first, since
// alone it has none of its own, and then as the block is refused.
func TestRosterDoorServeSaysWhatItIsMissing(t *testing.T) {
	x := require.New(t)
	_, _, err := rosterSays(t, "", "door", "serve")
	x.ErrorContains(err, "--connect")
	_, _, err = rosterSays(t, "account: { base: https://account.example.com }", "door", "serve",
		"--connect", "http://roster:8080", "--key", "rk_x", "--tenant", "acme", "--app", "door")
	x.ErrorContains(err, "--account", "the front door's origin is another process's here")
	_, _, err = rosterSays(t, "", "door", "serve", "--connect", "http://roster:8080", "--key", "${file:/nowhere/door.key}")
	x.ErrorContains(err, "--key")
}

// TestADeploymentOpensItsDoor is the walk of a deployment that writes no code:
// a file that names the door and a key that is not made yet, the commands at
// the box that make it, `roster serve`, and the proxy's asking answered -- and
// `roster door serve` beside it, told the same by flags, answering the same.
func TestADeploymentOpensItsDoor(t *testing.T) {
	x := require.New(t)
	ctx, stop := context.WithCancel(t.Context())
	drv, dsn := pdtest.DB(t)
	cdrv, cdsn := pdtest.DB(t)
	grpcL, grpcAddr := listening(t)
	httpL, httpAddr := listening(t)
	doorL, doorAddr := listening(t)
	apartL, apartAddr := listening(t)
	key := filepath.Join(t.TempDir(), "door.key")

	c := cmd.Config{
		Db:      config.DbConfig{Driver: drv, Dsn: dsn},
		Watch:   config.WatchConfig{Broker: config.BrokerMemory},
		Spin:    config.SpinConfig{Lease: config.LeaseLocal},
		Control: cmd.ControlConfig{Db: config.DbConfig{Driver: cdrv, Dsn: cdsn}},
	}
	c.Server.Addr = grpcAddr
	c.Server.Http = config.HttpConfig{Addr: httpAddr, AllowWeb: true}
	file := filepath.Join(t.TempDir(), "roster.yaml")
	x.NoError(os.WriteFile(file, []byte("door:\n"+
		"  addr: "+doorAddr+"\n"+
		"  key: ${file:"+key+"}\n"+
		"  tenant: acme\n"+
		"  app: door\n"+
		"  account: https://account.example.com\n"), 0o600))
	c = loadedFrom(t, c, file)

	out, err := initRun(t, c)
	x.NoError(err, "init: %s", out)
	c.Client.As = "admin"
	s, err := cmd.Build(ctx, c.AtTheBox())
	x.NoError(err)
	acme, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "acme"}.Build())
	x.NoError(err)
	at := app.TenantRef_builder{Id: acme.GetId()}.Build()
	kim, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: "kim"}.Build())
	x.NoError(err)

	x.NoError(cli.NewCmdApp(&c).Run(ctx, []string{"install", "--tenant", "acme",
		"--allow", strings.Join(bearer.Methods, ","), "door"}))
	token := stdoutOf(t, cli.NewCmdControl(&c), "key", "add", "--narrowed", "door")
	x.NoError(os.WriteFile(key, []byte(token+"\n"), 0o600))

	alias, tenant := "door", "acme"
	made, err := s.Ungated.ApiKey().Issue(ctx, app.ApiKeyIssueRequest_builder{
		Holder: app.HolderRef_builder{Id: kim.GetId()}.Build(),
		App: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{
			Alias: &alias, Tenant: app.TenantRef_builder{Alias: &tenant}.Build(),
		}.Build()}.Build(),
		Alias: "script", Scope: "wiki.example.com",
		DateExpired: timestamppb.New(time.Now().Add(time.Hour)),
	}.Build())
	x.NoError(err)
	x.NoError(s.Close())

	stopped := func(done <-chan error) {
		t.Cleanup(func() {
			stop()
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(20 * time.Second):
				t.Error("it did not stop when it was told to")
			}
		})
	}
	served := make(chan error, 1)
	go func() {
		defer close(served)
		served <- cli.NewCmdServe(&c).Run(cmd.Held(ctx, grpcL, httpL, doorL), nil)
	}()
	stopped(served)
	until(t, "http://"+doorAddr+"/", served).Body.Close()

	apart := make(chan error, 1)
	var alone cmd.Config
	k := cli.Cmd(&alone)
	k.Writer = io.Discard
	nothing := filepath.Join(t.TempDir(), "roster.yaml")
	x.NoError(os.WriteFile(nothing, nil, 0o600))
	go func() {
		defer close(apart)
		apart <- k.Run(cmd.Held(ctx, apartL), []string{"--config", nothing, "door", "serve",
			"--listen", apartAddr, "--connect", "http://" + httpAddr, "--key", "${file:" + key + "}",
			"--tenant", "acme", "--app", "door", "--account", "https://account.example.com"})
	}()
	stopped(apart)
	until(t, "http://"+apartAddr+"/", apart).Body.Close()

	for name, addr := range map[string]string{"roster serve": doorAddr, "roster door serve": apartAddr} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			ask := func(path, host, key string) (*http.Response, string) {
				r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+path, nil)
				x.NoError(err)
				r.Header.Set("X-Forwarded-Host", host)
				r.Header.Set("X-Forwarded-Method", http.MethodGet)
				if key != "" {
					r.Header.Set("Authorization", "Bearer "+key)
				}
				res, err := http.DefaultClient.Do(r)
				x.NoError(err)
				defer res.Body.Close()
				b, err := io.ReadAll(res.Body)
				x.NoError(err)

				return res, string(b)
			}

			for _, path := range []string{"/", "/any/path"} {
				res, body := ask(path, "wiki.example.com", made.GetToken())
				x.Equal(http.StatusOK, res.StatusCode, body)
				x.Equal(mustId(t, kim.GetId()).String(), res.Header.Get("X-Auth-Request-User"))
			}
			res, body := ask("/", "other.example.com", made.GetToken())
			x.Equal(http.StatusForbidden, res.StatusCode, body)

			res, body = ask("/", "wiki.example.com", "")
			x.Equal(http.StatusUnauthorized, res.StatusCode)
			var v struct {
				SignIn struct{ Begin struct{ Url string } } `json:"sign_in"`
			}
			x.NoError(json.Unmarshal([]byte(body), &v), body)
			x.Equal("https://account.example.com/device/begin", v.SignIn.Begin.Url)
		})
	}
}

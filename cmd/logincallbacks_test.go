package cmd_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/cmd"
)

// TestALoginAppsCallbacksAreHeldToTheirFormAtStart: an entry of
// `login.callbacks` names a client, a name and a redirect; a name is an exact
// name or `*.` before one, `*` being one label; a URL says `{name}` once, in
// its host, and is `https`, or `http` only where every name it covers is a
// loopback address, and has no fragment; a sign-out's URL is at the scheme,
// host and port of one of the redirects, as the issuer holds it to be; a
// client is one entry; and none is said beside `login.tenants`. Each is refused at start, naming its key.
func TestALoginAppsCallbacksAreHeldToTheirFormAtStart(t *testing.T) {
	x := require.New(t)
	loft := func() cmd.LoginCallback {
		return cmd.LoginCallback{
			Client:      "loft",
			Names:       []string{"*.loft.example", "loft.customer.example"},
			Redirects:   []string{"https://{name}/auth/callback", "https://{name}:8443/cb"},
			AfterLogout: []string{"https://{name}/"},
		}
	}

	x.NoError(cmd.LoginConfig{Callbacks: []cmd.LoginCallback{loft()}}.Meant())
	x.NoError(cmd.LoginConfig{Callbacks: []cmd.LoginCallback{{
		Client: "cli", Names: []string{"127.0.0.1"}, Redirects: []string{"http://{name}:5555/callback"},
	}}}.Meant(), "http at a loopback address")

	for what, c := range map[string]struct {
		edit func(*cmd.LoginCallback)
		key  string
	}{
		"no client":                  {func(v *cmd.LoginCallback) { v.Client = "" }, "login.callbacks[0].client"},
		"no name":                    {func(v *cmd.LoginCallback) { v.Names = nil }, "login.callbacks[0].names"},
		"no redirect":                {func(v *cmd.LoginCallback) { v.Redirects = nil }, "login.callbacks[0].redirects"},
		"a star inside":              {func(v *cmd.LoginCallback) { v.Names = []string{"a.*.example"} }, "login.callbacks[0].names[0]"},
		"two stars":                  {func(v *cmd.LoginCallback) { v.Names = []string{"*.*.example"} }, "login.callbacks[0].names[0]"},
		"a star in a label":          {func(v *cmd.LoginCallback) { v.Names = []string{"*loft.example"} }, "login.callbacks[0].names[0]"},
		"capitals":                   {func(v *cmd.LoginCallback) { v.Names = []string{"Loft.example"} }, "login.callbacks[0].names[0]"},
		"a port":                     {func(v *cmd.LoginCallback) { v.Names = []string{"loft.example:443"} }, "login.callbacks[0].names[0]"},
		"no {name}":                  {func(v *cmd.LoginCallback) { v.Redirects = []string{"https://loft.example/cb"} }, "login.callbacks[0].redirects[0]"},
		"{name} twice":               {func(v *cmd.LoginCallback) { v.Redirects = []string{"https://{name}/{name}"} }, "login.callbacks[0].redirects[0]"},
		"{name} in the path":         {func(v *cmd.LoginCallback) { v.Redirects = []string{"https://loft.example/{name}"} }, "login.callbacks[0].redirects[0]"},
		"http":                       {func(v *cmd.LoginCallback) { v.Redirects = []string{"http://{name}/cb"} }, "login.callbacks[0].redirects[0]"},
		"another scheme":             {func(v *cmd.LoginCallback) { v.AfterLogout = []string{"ftp://{name}/"} }, "login.callbacks[0].after_logout[0]"},
		"a credential":               {func(v *cmd.LoginCallback) { v.Redirects = []string{"https://u:p@{name}/cb"} }, "login.callbacks[0].redirects[0]"},
		"a fragment":                 {func(v *cmd.LoginCallback) { v.Redirects = []string{"https://{name}/cb#top"} }, "login.callbacks[0].redirects[0]"},
		"a sign-out at another host": {func(v *cmd.LoginCallback) { v.AfterLogout = []string{"https://www.{name}/"} }, "login.callbacks[0].after_logout[0]"},
		"a sign-out at another port": {func(v *cmd.LoginCallback) { v.AfterLogout = []string{"https://{name}:9443/"} }, "login.callbacks[0].after_logout[0]"},
	} {
		v := loft()
		c.edit(&v)
		err := cmd.LoginConfig{Callbacks: []cmd.LoginCallback{v}}.Meant()
		x.ErrorContains(err, c.key, what)
	}

	err := cmd.LoginConfig{Callbacks: []cmd.LoginCallback{loft(), loft()}}.Meant()
	x.ErrorContains(err, "login.callbacks[1].client", "the same client twice")

	err = cmd.LoginConfig{Callbacks: []cmd.LoginCallback{loft()}, Tenants: []string{"guests"}}.Meant()
	x.ErrorContains(err, "login.callbacks", "beside login.tenants")
	x.ErrorContains(err, "login.tenants", "beside login.tenants")
}

package cmd_test

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/cmd"
)

// TestSharedCluster reads Kustomize's output, including the names with a
// content hash. The Go suite on its own needs no Kubernetes tools.
func TestSharedCluster(t *testing.T) {
	path := os.Getenv("SHARED_CLUSTER_MANIFEST")
	if path == "" {
		t.Skip("run scripts/check-shared-cluster.sh to render the example")
	}
	x := require.New(t)
	f, err := os.Open(path)
	x.NoError(err)
	defer f.Close()

	configs := map[string]map[string]string{}
	templates := map[string]sharedTemplate{}
	policies := map[string]yaml.RawMessage{}
	d := yaml.NewDecoder(f)
	for {
		var obj struct {
			Kind     string
			Metadata struct{ Name, Namespace string }
			Data     map[string]string
			Spec     yaml.RawMessage
		}
		if err := d.Decode(&obj); err == io.EOF {
			break
		} else {
			x.NoError(err)
		}
		name := obj.Metadata.Name
		x.Equal("roster", obj.Metadata.Namespace, name)
		switch obj.Kind {
		case "ConfigMap":
			configs[name] = obj.Data
		case "Job", "Deployment":
			var spec struct{ Template sharedTemplate }
			x.NoError(yaml.Unmarshal(obj.Spec, &spec))
			templates[name] = spec.Template
		case "NetworkPolicy":
			x.NotContains(policies, name)
			policies[name] = obj.Spec
		}
	}
	t.Run("ingress", func(t *testing.T) { checkSharedIngress(t, templates, policies) })

	const base = "https://login.example.test"
	want := cmd.AddressLimit{From: "X-Real-IP", Burst: 20, Every: 3 * time.Second}
	t.Run("serve", func(t *testing.T) {
		x := require.New(t)
		pod := templates["roster"]
		var config string
		for _, v := range pod.Spec.Volumes {
			if v.Name == "config" {
				config = configs[v.ConfigMap.Name]["config.yaml"]
			}
		}
		x.NotEmpty(config)
		server := pod.container(t, "roster")
		x.Equal([]string{"--config", "/config/config.yaml", "serve"}, server.Args)
		x.Contains(server.VolumeMounts, sharedMount{"config", "/config"})
		env := server.env(t)
		for _, key := range []string{"BASE", "INSECURE_COOKIE", "LIMIT_ADDRESS_FROM", "LIMIT_ADDRESS_BURST", "LIMIT_ADDRESS_EVERY"} {
			x.Contains(env, "ROSTER_LOGIN_"+key)
		}
		x.Contains(env, "ROSTER_SERVER_LIMIT_RATE")
		x.Contains(env, "ROSTER_SERVER_LIMIT_BURST")
		for name, value := range env {
			x.True(strings.HasPrefix(name, "ROSTER_"), name)
			t.Setenv(name, value)
		}
		c, _, err := rosterSays(t, config, "config")
		x.NoError(err)
		c = startableHere(t, c)
		x.NoError(c.Meant())
		// Check what the policy routes to, including both account transports.
		x.Equal("0.0.0.0:8060", c.Control.Addr)
		x.Equal("0.0.0.0:8070", c.Admin.Addr)
		x.Equal("0.0.0.0:8071", c.Admin.Http.Addr)
		x.Equal("0.0.0.0:8080", c.Server.Addr)
		x.Equal("0.0.0.0:8081", c.Server.Http.Addr)
		x.True(c.Server.Http.AllowWeb)
		x.Equal("0.0.0.0:8091", c.Login.Addr)
		x.Equal("http://roster-hydra:4445", c.Login.Hydra.Admin)
		// Both HTTP defaults together pass startup. Check the effective
		// values independently before exercising the mixed case (#499).
		x.Equal(base, c.Login.Base)
		x.False(c.Login.InsecureCookie)
		x.Equal(want, c.Login.Limit.Address)
		x.EqualValues(100, c.Server.Limit.Rate)
		x.EqualValues(200, c.Server.Limit.Burst)
		c.Login.InsecureCookie = true
		x.ErrorContains(c.Meant(), "login.insecure_cookie")
	})
	t.Run("Hydra redirects", func(t *testing.T) {
		env := templates["roster-hydra"].container(t, "hydra").env(t)
		for key, suffix := range map[string]string{
			"LOGIN": "/login", "LOGOUT": "/logout", "CONSENT": "/consent",
			"POST_LOGOUT_REDIRECT": "/signed-out", "DEVICE_VERIFICATION": "/device",
		} {
			require.Equal(t, base+suffix, env["URLS_"+key], key)
		}
	})
	t.Run("account envFrom", func(t *testing.T) {
		x := require.New(t)
		for name, data := range configs {
			if strings.HasPrefix(name, "roster-account-limits-") {
				x.Len(data, 3)
				for key, value := range data {
					x.True(strings.HasPrefix(key, "ROSTER_ACCOUNT_LIMIT_ADDRESS_"), key)
					t.Setenv(key, value)
				}
				c, _, err := rosterSays(t, "", "config")
				x.NoError(err)
				x.NoError(c.Account.Meant())
				x.Equal(want, c.Account.Limit.Address)
				return
			}
		}
		t.Fatal("missing account limits")
	})
}

type sharedMount struct {
	Name string
	Path string `yaml:"mountPath"`
}

type sharedContainer struct {
	Name string
	Args []string
	Env  []struct {
		Name  string
		Value *string
	}
	VolumeMounts []sharedMount `yaml:"volumeMounts"`
}

func (c sharedContainer) env(t *testing.T) map[string]string {
	t.Helper()
	env := map[string]string{}
	for _, v := range c.Env {
		if v.Value != nil { // No secrets are needed to read the settings.
			require.NotContains(t, env, v.Name)
			env[v.Name] = *v.Value
		}
	}
	return env
}

type sharedTemplate struct {
	Metadata struct{ Labels map[string]string }
	Spec     struct {
		Containers []sharedContainer
		Volumes    []struct {
			Name      string
			ConfigMap struct{ Name string } `yaml:"configMap"`
		}
	}
}

func (p sharedTemplate) container(t *testing.T, name string) sharedContainer {
	t.Helper()
	for _, c := range p.Spec.Containers {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("missing container %s", name)
	return sharedContainer{}
}

// Check the complete allow-list, including peers on public ports. A second
// policy, an empty 'from', a port range or a split pair of selectors would
// widen access. Reject shapes this example does not use rather than silently
// ignoring them.
func checkSharedIngress(t *testing.T, pods map[string]sharedTemplate, policies map[string]yaml.RawMessage) {
	x := require.New(t)
	type selector struct {
		Labels map[string]string `yaml:"matchLabels"`
	}
	type peer struct {
		Namespace *selector `yaml:"namespaceSelector"`
		Pod       selector  `yaml:"podSelector"`
	}
	type grant struct {
		To   string
		Port int
		From peer
	}
	const app, component = "app.kubernetes.io/name", "app.kubernetes.io/component"
	local := func(name, role string) peer {
		labels := map[string]string{app: "roster", component: role}
		x.Subset(pods[name].Metadata.Labels, labels, name)
		return peer{Pod: selector{labels}}
	}
	external := func(ns, key, value string) peer {
		return peer{&selector{map[string]string{"kubernetes.io/metadata.name": ns}}, selector{map[string]string{key: value}}}
	}
	server := local("roster", "server")
	hydra := local("roster-hydra", "hydra")
	check := local("roster-hydra-clients-check", "hydra-clients-check")
	edge := external("roster-edge", app, "login-gateway")
	account := peer{Pod: selector{map[string]string{app: "roster-account"}}}
	data := external("roster-apps", "roster.example.test/data", "true")
	targets := map[string]selector{"roster-server": server.Pod, "roster-hydra": hydra.Pod}
	x.Len(policies, len(targets))
	var got []grant
	for name, target := range targets {
		var spec struct {
			Pod     selector `yaml:"podSelector"`
			Types   []string `yaml:"policyTypes"`
			Ingress []struct {
				Ports []struct {
					Protocol string
					Port     int
				}
				From []peer
			}
		}
		x.NoError(yaml.UnmarshalWithOptions(policies[name], &spec, yaml.Strict()), name)
		x.Equal(target, spec.Pod, name)
		x.Equal([]string{"Ingress"}, spec.Types)
		for _, rule := range spec.Ingress {
			x.NotEmpty(rule.Ports)
			x.NotEmpty(rule.From)
			for _, p := range rule.Ports {
				x.Equal("TCP", p.Protocol)
				for _, src := range rule.From {
					got = append(got, grant{name, p.Port, src})
				}
			}
		}
	}
	x.ElementsMatch([]grant{
		{"roster-server", 8071, external("roster-ops", app, "roster-admin-gateway")},
		{"roster-server", 8091, edge},
		{"roster-server", 8080, account},
		{"roster-server", 8081, account},
		{"roster-server", 8080, data},
		{"roster-server", 8081, data},
		{"roster-hydra", 4445, server},
		{"roster-hydra", 4445, local("roster-hydra-clients", "hydra-clients")},
		{"roster-hydra", 4445, check},
		{"roster-hydra", 4444, local("roster-product", "product")},
		{"roster-hydra", 4444, check},
		{"roster-hydra", 4444, edge},
	}, got)
}

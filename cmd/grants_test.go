package cmd_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/cmd"
)

func TestGrantConfigurationIsIndependentAndPrivate(t *testing.T) {
	x := require.New(t)
	const admin = "http://hydra.example.test:4445"
	const issuer = "https://sso.example.test"
	const sensitive = "example-secret-for-a-test"
	c, out, err := rosterSays(t, `
grants:
  issuer: https://sso.example.test
  hydra:
    admin: http://hydra.example.test:4445
    header:
      Authorization: "Bearer example-secret-for-a-test"
`, "config")
	x.NoError(err)
	x.NotContains(out, sensitive)
	x.Equal(issuer, c.Grants.Issuer)
	x.Equal(admin, c.Grants.Hydra.Admin)
	x.Equal("Bearer "+sensitive, c.Grants.Hydra.Header["Authorization"])
	x.Empty(c.Login.Hydra.Admin)
	x.ErrorContains(c.Meant(), "control.db.driver")

	c.Control.Db.Driver = "sqlite3"
	c.Control.Db.Dsn = "file:example.db"
	x.NoError(c.Meant())
	for _, settings := range []cmd.GrantsConfig{
		{Issuer: issuer},
		{Hydra: cmd.HydraConfig{Admin: admin}},
		{Issuer: issuer, Hydra: cmd.HydraConfig{Admin: admin + "?value=" + sensitive}},
		{Issuer: "https://" + sensitive + "@example.test", Hydra: cmd.HydraConfig{Admin: admin}},
		{Hydra: cmd.HydraConfig{Header: map[string]string{"Authorization": sensitive}}},
		{Issuer: issuer, Hydra: cmd.HydraConfig{Admin: admin, Header: map[string]string{"Authorization": sensitive + "\n"}}},
	} {
		c.Grants = settings
		err := c.Meant()
		x.ErrorContains(err, "grants")
		x.NotContains(err.Error(), sensitive)
	}
	c.Grants = cmd.GrantsConfig{}
	c.Login.Hydra.Admin = admin
	x.NoError(c.Meant())
	x.Empty(c.Grants.Hydra.Admin)

	t.Setenv("ROSTER_GRANTS_ISSUER", issuer)
	t.Setenv("ROSTER_GRANTS_HYDRA_ADMIN", admin)
	fromEnv, _, err := rosterSays(t, "{}\n", "config")
	x.NoError(err)
	x.Equal(issuer, fromEnv.Grants.Issuer)
	x.Equal(admin, fromEnv.Grants.Hydra.Admin)
}

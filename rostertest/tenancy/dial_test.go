package tenancy_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/tenancy"
)

func TestAPlaintextDialReachesRoster(t *testing.T) {
	x := require.New(t)
	e := newExternal(t, tenancy.MethodsOf(oneShape))

	conn, err := tenancy.Dial(e.Addr, tenancy.Dialing{Insecure: true})
	x.NoError(err)
	t.Cleanup(func() { conn.Close() })

	ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: e.Key, Tenant: "acme"})
	x.NoError(err)
	served, err := ten.Serves(t.Context())
	x.NoError(err)
	x.Equal([]tenancy.Tenant{{Id: e.Acme, Alias: "acme"}}, served)
}

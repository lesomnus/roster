package tenancy_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/tenancy"
)

// ca is a certificate authority's certificate, PEM.
func ca(t *testing.T) []byte {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "roster's roots"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	require.NoError(t, err)

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestDialRefusesRootsBesidePlaintextAndRootsWithNoCertificate(t *testing.T) {
	x := require.New(t)

	_, err := tenancy.Dial("roster:443", tenancy.Dialing{Insecure: true, Ca: ca(t)})
	x.ErrorContains(err, "Ca")
	_, err = tenancy.Dial("roster:443", tenancy.Dialing{Ca: []byte("no certificate here")})
	x.ErrorContains(err, "no certificate")
	_, err = tenancy.Dial("roster:443", tenancy.Dialing{Ca: []byte{}})
	x.ErrorContains(err, "no certificate")

	conn, err := tenancy.Dial("roster:443", tenancy.Dialing{Ca: ca(t)})
	x.NoError(err)
	x.NoError(conn.Close())
}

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

package tenancy

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
)

// Dialing is how an app's connection to roster is made, for [Dial].
type Dialing struct {
	// Insecure is plaintext. A development setting, or roster on an
	// in-cluster path the deployment already trusts.
	Insecure bool

	// Ca is the roots to trust, PEM. Nil is the system's.
	Ca []byte

	// Options are added after this package's own, so one of the app's
	// replaces one of them.
	Options []grpc.DialOption
}

// PingEvery is how long a connection is idle before the client asks whether
// roster is there. A stream held open hears nothing while nothing happens,
// so without a ping a path that goes dark looks like a quiet tenant;
// `docs/operating.md` § *A stream held open* tells a follower this number.
// roster hangs up on a client that asks more often than its
// `server.keepalive.min_time`, twenty seconds where the file says nothing.
const PingEvery = 30 * time.Second

// PingWait is how long the answer to a ping is waited for before the
// connection is given up: with [PingEvery], a connection that died is known
// within forty seconds, which is the other number `docs/operating.md` says.
const PingWait = 10 * time.Second

// Dial is a connection to roster's data plane at `addr`, as an app makes it:
// TLS 1.2 at least, against [Dialing.Ca] or the system's roots, or plaintext
// where [Dialing.Insecure] says so; and a keepalive of [PingEvery] and
// [PingWait].
//
// **No ping without a stream** (`PermitWithoutStream` false): roster sets no
// `permit_without_stream`, so a ping with no stream open counts against the
// client, and enough of them are hung up on as too many. A connection with a
// stream open -- the sync stream a follower holds -- pings, which is when it
// is wanted.
//
// It injects no credential: [Tenancy.Roster] writes it per call, so the same
// connection serves every tenant.
func Dial(addr string, d Dialing) (*grpc.ClientConn, error) {
	creds := insecure.NewCredentials()
	switch {
	case d.Insecure && d.Ca != nil:
		return nil, errors.New("tenancy: Ca: roots to trust, beside plaintext, which trusts nothing; one or the other")
	case d.Ca != nil:
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(d.Ca) {
			return nil, errors.New("tenancy: Ca: no certificate in it, so nothing would be trusted")
		}
		creds = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool})
	case !d.Insecure:
		creds = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	}

	opts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: PingEvery, Timeout: PingWait, PermitWithoutStream: false}),
	}, d.Options...)

	conn, err := grpc.NewClient(addr, opts...)
	if err != nil {
		return nil, fmt.Errorf("tenancy: %s: %w", addr, err)
	}

	return conn, nil
}

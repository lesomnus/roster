package cli

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/cmd"
)

// TestTheDoorsListenerHasClocks: what a proxy asks with is a stranger's
// headers, so their size and how long they take are bounded, as the SCIM
// endpoint's are.
func TestTheDoorsListenerHasClocks(t *testing.T) {
	x := require.New(t)
	ctx, stop := context.WithCancel(t.Context())
	l, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)

	var key cmd.Token
	x.NoError(key.UnmarshalText([]byte("rk_x")))
	done := make(chan error, 1)
	go func() {
		done <- serveDoor(cmd.Held(ctx, l), cmd.DoorConfig{
			Addr: l.Addr().String(), Connect: "http://127.0.0.1:1", Key: key, Tenant: "acme",
			App: "door", Account: "https://account.example.com",
		})
	}()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(10 * time.Second):
			t.Error("the door did not stop when it was told to")
		}
	})
	dial := func(says string) net.Conn {
		c, err := net.Dial("tcp", l.Addr().String())
		x.NoError(err)
		t.Cleanup(func() { c.Close() })
		_, err = io.WriteString(c, "GET / HTTP/1.1\r\nHost: door.test\r\n"+says)
		x.NoError(err)

		return c
	}

	half, began := dial("X-Slow: "), time.Now()

	big := dial("X-Much: " + strings.Repeat("a", 256<<10) + "\r\n\r\n")
	x.NoError(big.SetReadDeadline(time.Now().Add(10 * time.Second)))
	res, err := http.ReadResponse(bufio.NewReader(big), nil)
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusRequestHeaderFieldsTooLarge, res.StatusCode)

	x.NoError(half.SetReadDeadline(began.Add(25 * time.Second)))
	_, err = half.Read(make([]byte, 1))
	var timeout net.Error
	x.False(errors.As(err, &timeout) && timeout.Timeout(), "a connection half way through a header was still held")
	x.ErrorIs(err, io.EOF)
}

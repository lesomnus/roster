package cmd_test

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/payday/config"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/cmd"
)

// TestRostersOwnListenersHaveClocks: `server.http`, `control.http` and
// `admin.http` put a clock and a size on what a stranger controls, as the
// listeners of roster's consumers do.
//
// The three were served with `http.Server{Handler: …}` and nothing else, after
// the other four had been given their bounds: a connection opened and left half
// way through a header was kept for as long as its asker liked, and a header
// could be a megabyte (#931).
//
// The idle clock is the third and is not sat out here: it is two minutes.
func TestRostersOwnListenersHaveClocks(t *testing.T) {
	open := config.HttpConfig{Addr: "127.0.0.1:0", AllowWeb: true}
	d := graceDeploymentOf(t, func(c *cmd.Config) {
		c.Server.Http = open
		c.Control.Http = open
		c.Admin.Http = open
	})
	stop, served := d.serve(t)
	t.Cleanup(func() {
		stop()
		select {
		case err := <-served:
			require.NoError(t, err)
		case <-time.After(2 * cmd.ShutdownGrace):
			t.Error("roster did not stop when it was told to")
		}
	})

	type listener struct {
		name  string
		addr  string
		half  net.Conn
		began time.Time
	}
	dial := func(t *testing.T, addr, says string) net.Conn {
		t.Helper()
		c, err := net.Dial("tcp", addr)
		require.NoError(t, err)
		t.Cleanup(func() { c.Close() })
		_, err = io.WriteString(c, "GET / HTTP/1.1\r\nHost: roster.test\r\n"+says)
		require.NoError(t, err)

		return c
	}

	// Half a header at each, and then nothing: begun now, read at the end, so
	// that the wait is spent once and not three times.
	ls := []*listener{{name: "http"}, {name: "control.http"}, {name: "admin.http"}}
	for _, l := range ls {
		l.addr = graceAddrOf(t, d.said, l.name)
		l.half, l.began = dial(t, l.addr, "X-Slow: "), time.Now()
	}

	// More header than is read. Go's own bound is a megabyte, so this was
	// read whole and the request answered.
	for _, l := range ls {
		t.Run(l.name+" reads no more header than it says", func(t *testing.T) {
			x := require.New(t)
			big := dial(t, l.addr, "X-Much: "+strings.Repeat("a", 256<<10)+"\r\n\r\n")
			x.NoError(big.SetReadDeadline(time.Now().Add(10 * time.Second)))
			res, err := http.ReadResponse(bufio.NewReader(big), nil)
			x.NoError(err)
			res.Body.Close()
			x.Equal(http.StatusRequestHeaderFieldsTooLarge, res.StatusCode, "a quarter of a megabyte of header was read")
		})
	}

	// And the connection left half way is hung up on, in about the ten seconds
	// a header has. It was kept: the read below ran out its own clock instead.
	for _, l := range ls {
		t.Run(l.name+" hangs up on half a header", func(t *testing.T) {
			x := require.New(t)
			x.NoError(l.half.SetReadDeadline(l.began.Add(25 * time.Second)))
			_, err := l.half.Read(make([]byte, 1))
			var timeout net.Error
			x.False(errors.As(err, &timeout) && timeout.Timeout(),
				"a connection half way through a header was still held after %s", time.Since(l.began).Round(time.Second))
			x.ErrorIs(err, io.EOF)
			x.Less(time.Since(l.began), 20*time.Second)
		})
	}
}

// TestNoListenerIsMadeWithoutItsBounds: an `http.Server` of roster's is made by
// [cmd.Bounded] and nowhere else.
//
// The bounds were one rule written four times, at the account app's listener,
// the Login App's, the SCIM endpoint's and the door's, and missing a fifth:
// roster's own three were made bare, and nothing said so (#931). A test of each
// listener there is finds nothing about the next one, so this reads the source.
//
// Slack's events are the one exception. That listener serves no stream, and
// bounds the whole request and the answer as well, by numbers of its own.
func TestNoListenerIsMadeWithoutItsBounds(t *testing.T) {
	x := require.New(t)

	made := map[string]int{}
	for _, dir := range []string{"cmd", "cli"} {
		x.NoError(filepath.WalkDir(filepath.Join("..", dir), func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			src := string(b)
			if path == filepath.Join("..", "cmd", "serve.go") {
				bounded := funcIn(src, "func Bounded(")
				x.Contains(bounded, "http.Server{", "this test no longer finds the one place a server is made")
				src = strings.Replace(src, bounded, "", 1)
			}
			if n := strings.Count(src, "http.Server{"); n > 0 {
				made[filepath.ToSlash(strings.TrimPrefix(path, ".."+string(filepath.Separator)))] = n
			}

			return nil
		}))
	}

	x.Equal(map[string]int{"cli/profile_sync.go": 1}, made,
		"a server made by hand has the bounds somebody remembered to write: use cmd.Bounded")
}

// funcIn is the source of the function that begins with `head`, to the brace
// that closes it, or nothing.
func funcIn(src, head string) string {
	i := strings.Index(src, head)
	if i < 0 {
		return ""
	}
	n := strings.Index(src[i:], "\n}\n")
	if n < 0 {
		return ""
	}

	return src[i : i+n+len("\n}\n")]
}

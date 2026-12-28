package cli

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authoidc/oidctest"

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

// A request on the public socket cannot use ForwardAuth, even when it
// supplies all the headers that the private listener expects.
func TestTheDoorKeepsBrowserAndProxyListenersSeparate(t *testing.T) {
	x := require.New(t)
	private, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)
	defer private.Close()
	public, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)
	defer public.Close()

	const host = "wiki.example.com"
	issuer := oidctest.New(t)
	var key, secret, seal cmd.Token
	x.NoError(key.UnmarshalText([]byte("rk_x")))
	x.NoError(secret.UnmarshalText([]byte("wiki-secret")))
	x.NoError(seal.UnmarshalText([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32)))))
	dc := cmd.DoorConfig{
		Addr: private.Addr().String(), Connect: "http://127.0.0.1:1", Key: key,
		Tenant: "acme", App: "door", Account: "https://account.example.com",
		Browser: cmd.DoorBrowser{
			Addr: public.Addr().String(),
			Sites: []cmd.DoorSite{{
				ID: "wiki", Origin: "https://" + host, Issuer: issuer.URL, ClientID: "wiki", ClientSecret: secret,
				Session: cmd.DoorSession{Seal: []cmd.Token{seal}},
			}},
		},
	}
	// If the browser socket is taken, the proxy socket is released too.
	unused, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	x.NoError(err)
	defer unused.Close()
	taken := dc
	taken.Addr = unused.Addr().String()
	bounded, cancel := context.WithTimeout(cmd.Held(t.Context(), unused), 5*time.Second)
	defer cancel()
	x.ErrorContains(serveDoor(bounded, taken), "door.browser.addr")
	x.ErrorIs(unused.SetDeadline(time.Now()), net.ErrClosed)

	ctx, stop := context.WithCancel(cmd.Held(t.Context(), private, public))
	defer stop()
	done := make(chan error, 1)
	go func() { done <- serveDoor(ctx, dc) }()
	client := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	ask := func(addr, path string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+addr+path, nil)
		x.NoError(err)
		req.Host = host
		req.Header.Set("X-Forwarded-Host", host)
		req.Header.Set("X-Forwarded-Method", "GET")
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Forwarded-Uri", "/private?list=1")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Accept", "text/html")
		res, err := client.Do(req)
		x.NoError(err)
		res.Body.Close()
		return res
	}

	x.Equal(http.StatusNotFound, ask(dc.Browser.Addr, "/").StatusCode)
	res := ask(dc.Addr, "/oidc/login")
	x.Contains([]int{http.StatusFound, http.StatusSeeOther}, res.StatusCode)
	to, err := res.Location()
	x.NoError(err)
	x.Equal("https://"+host+"/oidc/login", to.Scheme+"://"+to.Host+to.Path)
	x.Equal("/private?list=1", to.Query().Get("next"))
	login := ask(dc.Browser.Addr, to.RequestURI())
	x.Equal(http.StatusFound, login.StatusCode)
	x.True(strings.HasPrefix(login.Header.Get("Location"), issuer.URL+"/"))

	stop()
	select {
	case err := <-done:
		x.NoError(err)
	case <-time.After(10 * time.Second):
		t.Fatal("the two listeners did not stop together")
	}
}

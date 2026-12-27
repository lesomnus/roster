package cmd_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
)

// pipeLines is what is written to the pipe, a line at a time, closed when the
// pipe is.
func pipeLines(r io.Reader) <-chan string {
	lines := make(chan string, 32)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()

	return lines
}

// nextLine is the next line, or a failure where none comes.
func nextLine(t *testing.T, lines <-chan string, none string) string {
	t.Helper()

	select {
	case v, ok := <-lines:
		require.True(t, ok, "the command ended: %s", none)
		return v
	case <-time.After(30 * time.Second):
		require.Fail(t, none)
		return ""
	}
}

// TestSyncWatchFromATerminal is the one stream a person can hold: the same
// subscription an app makes, printed a line at a time.
//
// There is no snapshot, so what says the server has subscribed is the line on
// standard error, and one change made after it is heard.
func TestSyncWatchFromATerminal(t *testing.T) {
	x := require.New(t)

	b := cliUp(t, "/roster.SyncService/Watch", "/roster.HolderService/Invalidate")

	wctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	or, ow := io.Pipe()
	er, ew := io.Pipe()
	k := root(t, &b.Hers)
	k.Writer, k.ErrWriter = ow, ew

	done := make(chan error, 1)
	go func() {
		done <- k.Run(wctx, []string{"sync", "watch"})
		ow.Close()
		ew.Close()
	}()

	out, said := pipeLines(or), pipeLines(er)
	x.Equal("roster: listening", nextLine(t, said, "nothing said the stream listens"))

	_, err := cliRun(t, &b.Hers, "holder", "invalidate", "@newco/bob")
	x.NoError(err)
	got := nextLine(t, out, "a change made once the stream listens was not heard")

	bob, _ := pdid.From(b.Bob.GetId())
	tn, _ := pdid.From(b.Tenant.GetId())
	x.Contains(got, bob.String(), "an event about somebody else")
	x.Contains(got, tn.String(), "the tenant is part of the line")
	x.Contains(got, "invalidated=", "the stamp is the message and it is not on the line")

	// A cancelled context is the one ending somebody asked for, so the command
	// finishes rather than reporting a gap.
	cancel()
	x.NoError(<-done)

	// One change is one line, and the note is on the other pipe alone.
	x.True(strings.HasPrefix(got, bob.String()+"\t"), "the first thing printed is the event: %q", got)
	for v := range out {
		x.Fail("standard output carries the events and nothing else", "%q", v)
	}
	for v := range said {
		x.Fail("it is said once that the stream listens", "%q", v)
	}

	t.Run("and locally it is a refusal, since events are the serving stack's", func(t *testing.T) {
		x := require.New(t)

		_, err := cliRun(t, &b.Local, "sync", "watch")
		x.Error(err)
		x.ErrorContains(err, "client.addr")
	})
}

// deafSync is a sync stream that never says it listens: it holds the call
// until the caller goes away, and tells `asked` that it has it.
type deafSync struct {
	app.UnimplementedSyncServiceServer
	asked chan struct{}
}

func (s deafSync) Watch(_ *app.SyncWatchRequest, out grpc.ServerStreamingServer[app.SyncEvent]) error {
	close(s.asked)
	<-out.Context().Done()

	return out.Context().Err()
}

// TestSyncWatchThatNeverListenedDoesNotSayItDid: the line is the server's
// header and not the call having been made, so a stream that ended before its
// header has none.
func TestSyncWatchThatNeverListenedDoesNotSayItDid(t *testing.T) {
	t.Run("refused, to a key without the method", func(t *testing.T) {
		x := require.New(t)

		b := cliUp(t, "/roster.HolderService/Invalidate")
		out, said := &bytes.Buffer{}, &bytes.Buffer{}
		k := root(t, &b.Hers)
		k.Writer, k.ErrWriter = out, said

		err := k.Run(t.Context(), []string{"sync", "watch"})
		x.ErrorContains(err, codes.PermissionDenied.String())
		x.Empty(said.String())
		x.Empty(out.String())
	})

	t.Run("interrupted while it waits", func(t *testing.T) {
		x := require.New(t)

		s := deafSync{asked: make(chan struct{})}
		g := grpc.NewServer()
		app.RegisterSyncServiceServer(g, s)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		x.NoError(err)
		t.Cleanup(g.Stop)
		go func() { _ = g.Serve(l) }()

		c := cmd.Config{Client: cmd.ClientConfig{
			Addr: l.Addr().String(), Insecure: true,
			Auth: cmd.ClientAuthConfig{Scheme: "bearer", Credential: credentialOf("rt_anything")},
		}}
		out, said := &bytes.Buffer{}, &bytes.Buffer{}
		k := root(t, &c)
		k.Writer, k.ErrWriter = out, said

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- k.Run(ctx, []string{"sync", "watch"}) }()

		select {
		case <-s.asked:
		case err := <-done:
			x.Fail("the command ended before it was interrupted", "%v", err)
		}
		cancel()

		x.NoError(<-done)
		x.Empty(said.String())
		x.Empty(out.String())
	})
}

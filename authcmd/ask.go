package authcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/lesomnus/xli"
	"golang.org/x/term"
)

// lineLimit is the most one answer is, a token included.
const lineLimit = 16 << 10

// asker is where answers come from: standard input, and the person at it if
// there is one.
type asker struct {
	in  io.Reader
	out io.Writer // standard error: what is asked is not what came of it

	tty *os.File // standard input where it is a terminal, and nil otherwise

	// seen is whether what is said is read at a terminal: standard error is
	// one. Where it is not -- `2>>login.log` -- what is said is kept, and
	// nothing that is shown once and kept nowhere is said there.
	seen bool
}

func askerOf(cmd *xli.Command) *asker {
	a := &asker{in: cmd.ReadCloser, out: cmd.ErrWriter}
	if f, ok := cmd.ReadCloser.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		a.tty = f
	}
	if f, ok := cmd.ErrWriter.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		a.seen = true
	}

	return a
}

func (a *asker) say(format string, vs ...any) { fmt.Fprintf(a.out, format, vs...) }

// aside runs a read and does not wait for it past the command being
// interrupted: a read of standard input does not end for that.
func aside(ctx context.Context, read func() (string, error)) (string, error) {
	type result struct {
		s   string
		err error
	}
	got := make(chan result, 1)
	go func() {
		s, err := read()
		got <- result{s, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-got:
		return r.s, r.err
	}
}

// line reads one line, a byte at a time: what follows it is somebody else's, the
// next answer's or the next program's. The end of the input ends a line too, and
// is an error where there is nothing on it.
func (a *asker) line(ctx context.Context) (string, error) {
	return aside(ctx, func() (string, error) {
		var out []byte
		b := make([]byte, 1)
		for {
			n, err := a.in.Read(b)
			if n > 0 {
				if b[0] == '\n' {
					break
				}
				if out = append(out, b[0]); len(out) > lineLimit {
					return "", errors.New("the line is too long")
				}
			}
			if errors.Is(err, io.EOF) && len(out) > 0 {
				break
			}
			if errors.Is(err, io.EOF) {
				return "", io.ErrUnexpectedEOF
			}
			if err != nil {
				return "", err
			}
		}

		return strings.TrimSuffix(string(out), "\r"), nil
	})
}

// ask asks the person, who sees what they type.
func (a *asker) ask(ctx context.Context, what string) (string, error) {
	a.say("%s: ", what)
	v, err := a.line(ctx)
	if err != nil {
		a.say("\n")

		return "", unread(err)
	}

	return strings.TrimSpace(v), nil
}

// hidden asks the person, who does not.
func (a *asker) hidden(ctx context.Context, what string) (string, error) {
	fd := int(a.tty.Fd())
	was, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	// The read is left where it is when the person interrupts it, and with it a
	// terminal that does not echo: so the interruption is heard here, whether
	// or not the app listens for one.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	a.say("%s: ", what)
	defer func() {
		_ = term.Restore(fd, was)
		a.say("\n")
	}()

	v, err := aside(ctx, func() (string, error) {
		b, err := term.ReadPassword(fd)
		if err == nil && len(b) >= 4095 {
			// Linux hands over no more of a typed line than this and drops the
			// rest, so what was pasted may not be all of it.
			return "", errors.New("this is too long to go through a terminal; give it on a pipe")
		}

		return string(b), err
	})
	if err != nil {
		return "", unread(err)
	}

	return v, nil
}

func unread(err error) error { return fmt.Errorf("the answer could not be read: %w", err) }

// yes asks for a yes, and takes anything else for a no.
func (a *asker) yes(ctx context.Context, what string) (bool, error) {
	v, err := a.ask(ctx, what+" [y/N]")
	if err != nil {
		return false, err
	}
	v = strings.ToLower(v)

	return v == "y" || v == "yes", nil
}

// secret is what a `--...-file` names: `-` is a line of standard input, read
// when it is needed, and anything else a file whose last line break is not of
// it.
func (a *asker) secret(ctx context.Context, path string) (string, error) {
	if path == "-" {
		v, err := a.line(ctx)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return "", errors.New("standard input has no more lines")
		}

		return v, err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, lineLimit+1))
	if err != nil {
		return "", err
	}
	if len(b) > lineLimit {
		return "", fmt.Errorf("%s is too long to be one", path)
	}

	return strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r"), nil
}

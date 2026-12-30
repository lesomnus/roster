// signin-walk signs a person in at a terminal through a real Hydra, by the
// package an app's command line uses: `signin`, with a password and an
// authenticator app's code on a device grant of a public client.
//
// `docker/terminal.sh` walks the same grant with curl, as far as the
// registration goes. What it cannot say is whether `signin` finds its way
// through it: where Hydra sends a browser between a device's code and the
// Login App, which of its cookies it wants back, and what it does with a grant
// whose code was spent. `login/terminal_test.go` asks that of a stand-in, which
// answers what whoever wrote it believed.
//
// Run through `scripts/hydra.sh`, from inside the compose network. Not in the
// image a deployment runs.
package main

import (
	"context"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/signin"
	"github.com/lesomnus/roster/terminal"
)

func env(name, otherwise string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}

	return otherwise
}

func step(what, came string) { fmt.Printf("%-38s %s\n", what, came) }

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := walk(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "signin:", err)
		os.Exit(1)
	}
	fmt.Println("signin: ok")
}

func walk(ctx context.Context) error {
	who, password := env("SEED_USER", "erin"), env("SEED_PASSWORD", "correct horse battery staple")
	audience := env("AUDIENCE", "urn:roster:demo:api")

	// A name of this run's own, beside the one `flow.sh` left on her account: a
	// name is one factor's, and `scripts/hydra.sh --hold` is walked again.
	app := fmt.Sprintf("terminal-%d", time.Now().Unix())
	seed, err := enrol(ctx, who, app)
	if err != nil {
		return fmt.Errorf("an authenticator: %w", err)
	}
	step(who+" enrols an authenticator", "confirmed")

	// The app's server, which says no more than where its people sign in.
	m := http.NewServeMux()
	m.Handle(terminal.WayPath, terminal.Way{
		Issuer: env("ISSUER", "http://127.0.0.1:4444"), ClientId: env("TERMINAL_CLIENT", "cli"), Audience: audience,
	}.Handler())
	server := httptest.NewServer(m)
	defer server.Close()

	dir, err := os.MkdirTemp("", "signin")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	c, err := signin.New(signin.Config{Server: server.URL, File: filepath.Join(dir, "sign-in.json"), Http: &http.Client{Transport: inside()}})
	if err != nil {
		return err
	}

	in, err := c.Open(ctx, signin.Asking{})
	if err != nil {
		return err
	}
	ways, err := in.Ways(ctx)
	// The issuer was started again just now under this name.
	for end := time.Now().Add(30 * time.Second); err != nil && time.Now().Before(end) && ctx.Err() == nil; ways, err = in.Ways(ctx) {
		time.Sleep(time.Second)
	}
	if err != nil {
		return fmt.Errorf("the ways in: %w", err)
	}
	if !slices.Contains(ways, signin.Way{Kind: signin.Password, Here: true}) {
		return fmt.Errorf("a password is not among the ways in: %v", ways)
	}
	step("a terminal asks the ways in", fmt.Sprintf("%d, at %s", len(ways), in.Tenant))

	if _, err := in.Password(ctx, who, "not it"); !errors.Is(err, signin.ErrPassword) {
		return fmt.Errorf("a wrong password was answered %v", err)
	}
	step("  a wrong password", "said as one, and the flow goes on")

	next, err := in.Password(ctx, who, password)
	if err != nil {
		return fmt.Errorf("the password: %w", err)
	}
	if next.Next != signin.Prove || !slices.Contains(next.Factors, signin.Factor{Kind: signin.Totp, Name: app, Here: true}) {
		return fmt.Errorf("a password was asked no code of the authenticator on the account: %s, %v", next.Next, next.Factors)
	}
	step("  "+who+" types the password", "one more to prove")
	if next, err = in.Prove(ctx, signin.Totp, app, vouch.CodeAt(seed, time.Now().Unix()/30)); err != nil {
		return fmt.Errorf("the code: %w", err)
	}
	if next.Next != signin.Agree {
		return fmt.Errorf("a device grant was asked no consent: %s", next.Next)
	}
	step("  and the code", fmt.Sprintf("%s asks for %s", next.Client, strings.Join(next.Scopes, " ")))
	if _, err := c.Token(ctx); !errors.Is(err, signin.ErrNotSignedIn) {
		return errors.New("somebody was signed in before they agreed")
	}
	if next, err = in.Agree(ctx, true); err != nil {
		return fmt.Errorf("the consent: %w", err)
	}
	if next.Next != signin.Done {
		return fmt.Errorf("agreed, and still asked: %s", next.Next)
	}

	st, err := c.State()
	if err != nil {
		return err
	}
	if want := os.Getenv("EXPECT_SUB"); st.Subject != want {
		return fmt.Errorf("signed in as %s, and %s is %s", st.Subject, who, want)
	}
	if !st.Renews {
		return errors.New("the issuer handed out no refresh token")
	}
	token, err := c.Token(ctx)
	if err != nil {
		return err
	}
	if aud, err := audienceOf(token); err != nil || !slices.Contains(aud, audience) {
		return fmt.Errorf("the access token is for %v: %v", aud, err)
	}
	step("  and agrees", "signed in, sub "+st.Subject+", aud "+audience)

	ended, err := c.Logout(ctx)
	if err != nil || !ended {
		return fmt.Errorf("signing out: told the issuer %t: %w", ended, err)
	}
	if _, err := c.Token(ctx); !errors.Is(err, signin.ErrNotSignedIn) {
		return fmt.Errorf("signed out, and a token is still answered: %v", err)
	}
	step("the terminal signs out", "ended at the issuer")

	return nil
}

// inside dials this network's names for the ones a browser on the host is told:
// the issuer's own, which has to be a loopback address for a terminal to take it
// in the clear, and the Login App's, which Hydra sends a browser to.
func inside() http.RoundTripper {
	to := map[string]string{
		"127.0.0.1:4444": env("HYDRA", "hydra:4444"),
		"localhost:8091": env("LOGIN_APP", "login:8091"),
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if v, ok := to[addr]; ok {
			addr = v
		}

		return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, addr)
	}

	return t
}

// enrol gives the person an authenticator by this name, with a key of their own,
// and proves it with the step before, so that this one's code is unspent.
func enrol(ctx context.Context, who, app string) ([]byte, error) {
	conn, err := grpc.NewClient(env("ROSTER_GRPC", "roster:50051"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+os.Getenv("INVALIDATE_KEY"))
	res, err := rstr.NewCredentialServiceClient(conn).Enrol(ctx, rstr.CredentialEnrolRequest_builder{
		Holder: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Alias:  proto.String(who),
			Tenant: rstr.TenantRef_builder{Alias: proto.String(env("SEED_CUSTOMER", "contoso"))}.Build(),
		}.Build()}.Build(),
		Kind: vouch.KindTotp, Name: app,
	}.Build())
	if err != nil {
		return nil, err
	}
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(res.GetSeed())
	if err != nil {
		return nil, err
	}

	// Not at the very end of a step, where the one before is two before by the
	// time it is read.
	for time.Now().Unix()%30 >= 27 {
		time.Sleep(200 * time.Millisecond)
	}
	got, err := rstr.NewVouchServiceClient(conn).Verify(ctx, rstr.VouchVerifyRequest_builder{
		Who:  rstr.VouchWho_builder{Alias: who}.Build(),
		Kind: vouch.KindTotp, Name: app, Secret: []byte(vouch.CodeAt(seed, time.Now().Unix()/30-1)),
	}.Build())
	if err != nil {
		return nil, err
	}
	if !slices.Contains(got.GetSatisfied(), vouch.KindTotp) {
		return nil, errors.New("the factor did not confirm")
	}

	return seed, nil
}

func audienceOf(token string) ([]string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("it is no JWT")
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var v struct {
		Aud []string `json:"aud"`
	}

	err = json.Unmarshal(b, &v)

	return v.Aud, err
}

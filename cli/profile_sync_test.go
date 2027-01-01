package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/profilepull"
	"github.com/lesomnus/roster/rstr"
)

type profileTransport func(*http.Request) (*http.Response, error)

func (f profileTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProfileSyncRunsOnTheBox(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	c := &cmd.Config{}
	x.ErrorContains(NewCmdProfileSync(c).Run(ctx, nil), "--tenant")
	x.ErrorContains(NewCmdProfileSync(c).Run(ctx, []string{"--tenant", "acme", "--interval", "0s"}), "--interval")
	x.ErrorContains(NewCmdProfileSync(c).Run(ctx, []string{"--tenant", "acme", "--email-domain", "*.example.org"}), "--email-domain")
	x.ErrorContains(NewCmdProfileSync(c).Run(ctx, []string{"--tenant", "acme", "--interval", "6h", "--slack-team", "T123"}), "--slack-listen")
	x.ErrorContains(NewCmdProfileSync(c).Run(ctx, []string{"--tenant", "acme", "--slack-team", "T123", "--slack-signing-secret-file", "/no-file", "--slack-listen", "localhost:0"}), "--interval")
	c.Client.Addr = "roster.example.org:443"
	x.ErrorContains(NewCmdProfileSync(c).Run(ctx, []string{"--tenant", "acme"}), "--HAL")
}

func TestProfileSyncRefusesAGitHubTokenFileWithoutSayingWhatItHolds(t *testing.T) {
	dir := t.TempDir()
	const held = "synthetic"
	for _, tc := range []struct{ name, content, want string }{
		{"missing", "", "--github-token-file: cannot open file"},
		{".", "", "--github-token-file: cannot read file"},
		{"empty", " \n", "--github-token-file: expected one token"},
		{"two-lines", held + "\n" + held + "\n", "--github-token-file: expected one token"},
		{"control", held + "\x00" + held, "--github-token-file: expected one token"},
		{"long", strings.Repeat(held, 500), "--github-token-file: expected one token"},
		{"long-by-space", strings.Repeat(" ", 4090) + held, "--github-token-file: expected one token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			path := filepath.Join(dir, tc.name)
			if tc.content != "" {
				x.NoError(os.WriteFile(path, []byte(tc.content), 0o600))
			}
			err := NewCmdProfileSync(&cmd.Config{}).Run(t.Context(), []string{"--tenant", "acme", "--github-token-file", path})
			x.ErrorContains(err, tc.want)
			x.NotContains(err.Error(), held)
		})
	}
}

func TestProfileSyncKeepsLocalDataAndPinsTheWorkspace(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	c, _ := initialised(t)
	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	at := rstr.TenantById(tenantCalled(t, s, "profiles"))
	person, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "alice", Name: "Local name"}.Build())
	x.NoError(err)
	mail := func(address string, verified bool) *rstr.Email {
		v, err := s.Ungated.Email().Add(ctx, rstr.EmailAddRequest_builder{Holder: person.Ref(), Address: address}.Build())
		x.NoError(err)
		if verified {
			_, err = s.Ungated.Email().Patch(ctx, rstr.EmailPatchRequest_builder{Ref: v.Ref(), DateUpdated: v.GetDateUpdated(), DateVerified: timestamppb.Now()}.Build())
			x.NoError(err)
		}
		return v
	}
	mail("alice@personal.example", true)
	mail("pending@office.example", false)
	address := mail("alice@office.example", true)
	provider, err := s.Ungated.ProfileProvider().Add(ctx, rstr.ProfileProviderAddRequest_builder{
		Tenant: at, Alias: "work", Name: "Work", Spec: rstr.ProfileProviderSpec_builder{Kind: "slack", SlackSecretRef: "env:PROFILE_TEST_SLACK"}.Build(),
	}.Build())
	x.NoError(err)
	t.Setenv("PROFILE_TEST_SLACK", "test-token")
	const user = `{"ok":true,"user":{"id":"U1","team_id":"T1","profile":{"email":"alice@office.example","display_name":"Alice","is_custom_image":true,"image_512":"https://avatars.slack-edge.com/pic.jpg"}}}`
	reply := user
	calls := 0
	saved := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = saved })
	http.DefaultTransport = profileTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		x.Equal("slack.com", r.URL.Host)
		x.Equal("Bearer test-token", r.Header.Get("Authorization"))
		if calls == 1 {
			x.Equal("/api/users.lookupByEmail", r.URL.Path)
			x.Equal("alice@office.example", r.URL.Query().Get("email"))
		} else {
			x.Equal("/api/users.info", r.URL.Path)
			x.Equal("U1", r.URL.Query().Get("user"))
			x.Empty(r.URL.Query().Get("email"))
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	pull := func(want string) error {
		cl := NewCmdProfile(&c)
		out := new(bytes.Buffer)
		cl.Writer = out
		err := cl.Run(ctx, []string{"sync", "--tenant", "profiles", "--email-domain", "office.example"})
		x.Contains(out.String(), want)
		x.NotContains(out.String(), "test-token")
		x.NotContains(out.String(), "Alice")
		x.NotContains(out.String(), "alice@")
		return err
	}
	get := func() *rstr.ProfileSource {
		source, err := s.Ungated.ProfileSource().Get(ctx, rstr.ProfileSourceGetByPair(person.Ref(), provider.Ref()))
		x.NoError(err)
		return source
	}
	x.NoError(pull("updated 1"))
	fresh := get()
	x.Equal(address.GetId(), fresh.GetAnchorId())
	x.Equal("Alice", fresh.GetValues().GetDisplayName())
	x.NotEmpty(fresh.GetValues().GetPicture())
	x.NoError(pull("updated 0"))
	reply = `{"ok":false,"error":"internal_error"}`
	x.Error(pull("failed 1"))
	x.Equal(fresh.GetDateUpdated().AsTime(), get().GetDateUpdated().AsTime())
	reply = strings.NewReplacer("Alice", "Renamed", "true,\"image_512\"", "false,\"image_512\"").Replace(user)
	x.NoError(pull("updated 1"))
	x.Equal("Renamed", get().GetValues().GetDisplayName())
	x.Empty(get().GetValues().GetPicture())
	conn, close, err := local{&c}.Connect(ctx)
	x.NoError(err)
	defer close()
	job := profilepull.Job{Tenant: "profiles", Domain: "office.example", Secret: account.EnvSecret}
	refresh := func(team, user string) profilepull.Report {
		t.Helper()
		report, err := job.SyncSlackMember(ctx, conn, team, user)
		x.NoError(err)
		return report
	}
	reply = user
	x.Empty(refresh("T2", "U1"))
	x.Empty(refresh("T1", "U2"))
	x.Equal(4, calls)
	x.Equal(1, refresh("T1", "U1").Updated)
	x.Equal("Alice", get().GetValues().GetDisplayName())
	reply = strings.Replace(user, "T1", "T2", 1)
	x.NoError(pull("cleared 1"))
	_, err = s.Ungated.ProfileSource().Get(ctx, rstr.ProfileSourceGetByPair(person.Ref(), provider.Ref()))
	x.Equal(codes.NotFound, status.Code(err))
	still, err := s.Ungated.Holder().Get(ctx, person.Pick())
	x.NoError(err)
	x.Equal("Local name", still.GetName())
	x.Empty(refresh("T1", "U1"))
	x.Equal(6, calls)
}

func TestProfileSyncUsesOnlyAnExistingGitHubLink(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	c, _ := initialised(t)
	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	tenant := rstr.TenantById(tenantCalled(t, s, "profiles"))
	_, err = s.Ungated.Connection().Add(ctx, rstr.ConnectionAddRequest_builder{
		Tenant: tenant, Name: "github", Issuer: "https://github.com", ClientId: "test-client",
	}.Build())
	x.NoError(err)
	// A distinct sign-in remains after GitHub is disconnected.
	h := rstr.HolderById(erinOf(t, s, tenant.GetId()))
	id, err := s.Ungated.Identity().Add(ctx, rstr.IdentityAddRequest_builder{
		Holder: h, Provider: "github", Subject: "42",
	}.Build())
	x.NoError(err)
	github, err := s.Ungated.ProfileProvider().Add(ctx, rstr.ProfileProviderAddRequest_builder{
		Tenant: tenant, Alias: "public", Name: "Public", Spec: rstr.ProfileProviderSpec_builder{Kind: "github"}.Build(),
	}.Build())
	x.NoError(err)
	requests := 0
	saved := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = saved })
	http.DefaultTransport = profileTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		x.Equal("https://api.github.com/user/42", r.URL.String())
		x.Empty(r.Header.Get("Authorization"))
		reply := `{"id":42,"type":"User","name":"New Name","avatar_url":"https://avatars.githubusercontent.com/u/42"}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	pull := func() {
		x.NoError(NewCmdProfileSync(&c).Run(ctx, []string{"--tenant", "profiles"}))
	}
	pull()
	source, err := s.Ungated.ProfileSource().Get(ctx, rstr.ProfileSourceGetByPair(h, github.Ref()))
	x.NoError(err)
	x.Equal(id.GetId(), source.GetAnchorId())
	x.Equal("42", source.GetSubject())
	x.Equal("github.com", source.GetWorkspace())
	x.Equal("New Name", source.GetValues().GetDisplayName())
	_, err = s.Ungated.Identity().Erase(ctx, id.Ref())
	x.NoError(err)
	pull()
	x.Equal(1, requests)
	_, err = s.Ungated.ProfileSource().Get(ctx, source.Pick())
	x.Equal(codes.NotFound, status.Code(err))
}

// until ends a command that runs on, once it has said something.
type until struct {
	bytes.Buffer
	said string
	end  func()
}

func (u *until) Write(b []byte) (int, error) {
	n, err := u.Buffer.Write(b)
	if strings.Contains(u.String(), u.said) {
		u.end()
	}
	return n, err
}

func TestProfileSyncSaysTheNextPassGoesOnPastALimit(t *testing.T) {
	x := require.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	c, _ := initialised(t)
	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	tenant := rstr.TenantById(tenantCalled(t, s, "profiles"))
	_, err = s.Ungated.Connection().Add(ctx, rstr.ConnectionAddRequest_builder{
		Tenant: tenant, Name: "github", Issuer: "https://github.com", ClientId: "test-client",
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Identity().Add(ctx, rstr.IdentityAddRequest_builder{
		Holder: rstr.HolderById(erinOf(t, s, tenant.GetId())), Provider: "github", Subject: "42",
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.ProfileProvider().Add(ctx, rstr.ProfileProviderAddRequest_builder{
		Tenant: tenant, Alias: "public", Name: "Public", Spec: rstr.ProfileProviderSpec_builder{Kind: "github"}.Build(),
	}.Build())
	x.NoError(err)
	token := filepath.Join(t.TempDir(), "token")
	x.NoError(os.WriteFile(token, []byte("synthetic-token\n"), 0o600))
	saved := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = saved })
	http.DefaultTransport = profileTransport(func(r *http.Request) (*http.Response, error) {
		x.Equal("Bearer synthetic-token", r.Header.Get("Authorization"))
		return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	args := []string{"--tenant", "profiles", "--github-token-file", token}
	x.ErrorIs(NewCmdProfileSync(&c).Run(ctx, args), profilepull.ErrLimited)
	out := &until{said: "goes on where this one stopped.\n", end: cancel}
	cl := NewCmdProfileSync(&c)
	cl.Writer = out
	x.NoError(cl.Run(ctx, append(args, "--interval", "1h")))
	x.Contains(out.String(), "failed 1\nprofile sync: a provider's limit was reached. The next scheduled pass goes on where this one stopped.\n")
	x.NotContains(out.String(), "synthetic-token")
}

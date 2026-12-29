package login

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	rstr "github.com/lesomnus/roster/rstr"
)

func TestResolvedDisplayFieldsStayInTheProfileScope(t *testing.T) {
	const picture = "https://images.example.com/face.png"
	v := rstr.MeGetResponse_builder{
		Alias: "erin", Name: "Erin Kim",
		EffectiveProfile: rstr.EffectiveProfile_builder{
			Provider: "shared",
			Values: rstr.ProfileValues_builder{
				DisplayName: "Erin Kim", Picture: picture, TimeZone: "Asia/Seoul",
				Locale: "ko-KR", Department: "Product", EmployeeNo: "42", Title: "Developer",
			}.Build(),
		}.Build(),
	}.Build()
	require.Equal(t, map[string]any{
		"preferred_username": "erin", "name": "Erin Kim", "picture": picture,
		"zoneinfo": "Asia/Seoul", "locale": "ko-KR",
	}, claimsOf(v, []string{"openid", "profile"}, "site"))
	require.Empty(t, claimsOf(v, []string{"openid", "email"}, "site"))
	v.ClearEffectiveProfile()
	require.Equal(t, map[string]any{"preferred_username": "erin", "name": "Erin Kim"},
		claimsOf(v, []string{"openid", "profile"}, "site"))
}

// The person's teams are `teams`, and not `groups`: every relying party reads
// `groups` as permission groups, and a team is an organisation's structure.
func TestTeamsAreTeamsInAToken(t *testing.T) {
	v := rstr.MeGetResponse_builder{
		Alias: "erin",
		Teams: []*rstr.MeTeam{rstr.MeTeam_builder{Alias: "ops"}.Build(), rstr.MeTeam_builder{Alias: "release"}.Build()},
	}.Build()

	got := claimsOf(v, []string{"openid", "profile"}, "contoso-web")
	require.Equal(t, []string{"ops", "release"}, got["teams"])
	require.NotContains(t, got, "groups")

	require.NotContains(t, claimsOf(v, []string{"openid"}, "contoso-web"), "teams", "a claim the client did not ask the scope for")
}

// A token's `groups` is the person's groups shown to the client it is for, and
// none of the rest -- present whenever the scope is, so that a relying party
// syncing its teams from it sees somebody's last group go.
func TestGroupsAreTheOnesShownToTheClient(t *testing.T) {
	v := rstr.MeGetResponse_builder{
		Alias: "erin",
		Groups: []*rstr.MeGroup{
			rstr.MeGroup_builder{Alias: "cluster-admins", Clients: []string{"kube"}}.Build(),
			rstr.MeGroup_builder{Alias: "dtrack-triage", Clients: []string{"dtrack", "kube"}}.Build(),
			rstr.MeGroup_builder{Alias: "on-call"}.Build(),
		},
	}.Build()

	x := require.New(t)
	x.Equal([]string{"dtrack-triage"}, claimsOf(v, []string{"openid", "groups"}, "dtrack")["groups"])
	x.Equal([]string{"cluster-admins", "dtrack-triage"}, claimsOf(v, []string{"openid", "groups"}, "kube")["groups"])
	x.Equal([]string{}, claimsOf(v, []string{"openid", "groups"}, "wiki")["groups"], "shown none, and saying so")
	x.NotContains(claimsOf(v, []string{"openid", "profile"}, "dtrack"), "groups", "a claim the client did not ask the scope for")
}

// A token's `identities` is every account at a provider the person has, each
// as `<provider>:<subject>`, sorted and each once -- for a relying party whose
// allow list is written by somebody who cannot name anybody in roster, and
// can name an account at a provider. Present whenever the scope is, and empty
// when they have none, as `groups` is; and only when it is.
func TestATokensIdentitiesAreTheAccountsThePersonHas(t *testing.T) {
	at := func(provider, subject string) *rstr.SignInIdentity {
		return rstr.SignInIdentity_builder{Id: []byte{1}, Provider: provider, Subject: subject}.Build()
	}
	v := rstr.MeGetResponse_builder{
		Alias: "erin",
		Groups: []*rstr.MeGroup{
			rstr.MeGroup_builder{Alias: "dtrack-triage", Clients: []string{"site"}}.Build(),
		},
		Emails: []*rstr.MeEmail{
			rstr.MeEmail_builder{Address: "erin@contoso.example", DateVerified: timestamppb.Now()}.Build(),
		},
		Identities: []*rstr.SignInIdentity{
			at("github", "10667035"),
			at("entra", "4c1b5b2e-7a3f-4f4e-9d0e-0b8f5c2a1d33"),
			at("github", "583231"),
			at("github", "10667035"),
		},
	}.Build()

	x := require.New(t)
	x.Equal([]string{
		"entra:4c1b5b2e-7a3f-4f4e-9d0e-0b8f5c2a1d33",
		"github:10667035",
		"github:583231",
	}, claimsOf(v, []string{"openid", "identities"}, "site")["identities"])

	x.NotContains(claimsOf(v, []string{"openid"}, "site"), "identities", "a claim the client did not ask the scope for")
	x.NotContains(claimsOf(v, []string{"openid", "profile", "email", "groups"}, "site"), "identities",
		"carried by another scope")

	none := rstr.MeGetResponse_builder{Alias: "erin"}.Build()
	x.Equal([]string{}, claimsOf(none, []string{"openid", "identities"}, "site")["identities"], "none, and saying so")
}

// A subject is the provider's and may hold anything, a colon among them; it is
// carried as it is. A provider's name cannot hold one, so whoever reads the
// claim splits it at the first colon.
func TestASubjectWithAColonIsCarriedAsItIs(t *testing.T) {
	v := rstr.MeGetResponse_builder{
		Alias: "erin",
		Identities: []*rstr.SignInIdentity{
			rstr.SignInIdentity_builder{Provider: "corp", Subject: "urn:corp:erin"}.Build(),
		},
	}.Build()

	require.Equal(t, []string{"corp:urn:corp:erin"}, claimsOf(v, []string{"openid", "identities"}, "site")["identities"])
}

// The other scopes' claims are what they were, with `identities` asked for and
// without it.
func TestTheOtherClaimsAreTheSameBesideIdentities(t *testing.T) {
	v := rstr.MeGetResponse_builder{
		Alias: "erin",
		Name:  "Erin",
		Teams: []*rstr.MeTeam{rstr.MeTeam_builder{Alias: "ops"}.Build()},
		Groups: []*rstr.MeGroup{
			rstr.MeGroup_builder{Alias: "dtrack-triage", Clients: []string{"site"}}.Build(),
		},
		Emails: []*rstr.MeEmail{
			rstr.MeEmail_builder{Address: "erin@contoso.example", DateVerified: timestamppb.Now()}.Build(),
		},
		Identities: []*rstr.SignInIdentity{
			rstr.SignInIdentity_builder{Provider: "github", Subject: "10667035"}.Build(),
		},
	}.Build()

	without := claimsOf(v, []string{"openid", "profile", "email", "groups"}, "site")
	with := claimsOf(v, []string{"openid", "profile", "email", "groups", "identities"}, "site")

	x := require.New(t)
	x.Equal([]string{"github:10667035"}, with["identities"])
	delete(with, "identities")
	x.Equal(without, with)
	x.Equal(map[string]any{
		"preferred_username": "erin",
		"name":               "Erin",
		"teams":              []string{"ops"},
		"groups":             []string{"dtrack-triage"},
		"email":              "erin@contoso.example",
		"email_verified":     true,
	}, without)
}

// A token's `credentials` is the kinds of credential the person has here that
// roster would ask them for, sorted and each once -- for a client that wants
// to know beforehand whether a sign-in it asks for could ask them for
// something (#757). A code nobody verified is not one roster asks for, and is
// not among them. Present and empty for somebody with none, as `identities`
// is; absent where the scope was not asked; and kinds only.
func TestATokensCredentialsAreTheKindsRosterWouldAskFor(t *testing.T) {
	cred := func(kind, name string, unconfirmed bool) *rstr.SignInCredential {
		return rstr.SignInCredential_builder{
			Kind: kind, Name: name, Unconfirmed: unconfirmed,
			DateRotated: timestamppb.Now(), DateUnlocked: timestamppb.Now(),
		}.Build()
	}
	scope := []string{"openid", "credentials"}

	t.Run("the kinds, sorted, each once", func(t *testing.T) {
		v := rstr.MeGetResponse_builder{
			Alias: "erin",
			Credentials: []*rstr.SignInCredential{
				cred("webauthn", "desk", false),
				cred("password", "", false),
				cred("totp", "phone", false),
				cred("webauthn", "pocket", false),
				cred("totp", "tablet", false),
			},
		}.Build()
		require.Equal(t, []string{"password", "totp", "webauthn"}, claimsOf(v, scope, "site")["credentials"])
	})

	t.Run("and an unconfirmed code is not among them", func(t *testing.T) {
		v := rstr.MeGetResponse_builder{
			Alias:       "erin",
			Credentials: []*rstr.SignInCredential{cred("password", "", false), cred("totp", "", true)},
		}.Build()
		require.Equal(t, []string{"password"}, claimsOf(v, scope, "site")["credentials"])
	})

	t.Run("somebody with none is told an empty list", func(t *testing.T) {
		v := rstr.MeGetResponse_builder{
			Alias:       "erin",
			Credentials: []*rstr.SignInCredential{cred("totp", "", true)},
		}.Build()
		got := claimsOf(v, scope, "site")
		require.Contains(t, got, "credentials")
		require.Equal(t, []string{}, got["credentials"])

		got = claimsOf(rstr.MeGetResponse_builder{Alias: "erin"}.Build(), scope, "site")
		require.Equal(t, []string{}, got["credentials"])
	})

	t.Run("and a client that did not ask is told nothing", func(t *testing.T) {
		v := rstr.MeGetResponse_builder{
			Alias:       "erin",
			Credentials: []*rstr.SignInCredential{cred("password", "", false)},
		}.Build()
		require.NotContains(t, claimsOf(v, []string{"openid", "profile", "email", "identities"}, "site"), "credentials")
	})
}

// The other scopes' claims are what they were, with `credentials` asked for
// and without it.
func TestTheOtherClaimsAreTheSameBesideCredentials(t *testing.T) {
	v := rstr.MeGetResponse_builder{
		Alias: "erin",
		Name:  "Erin",
		Teams: []*rstr.MeTeam{rstr.MeTeam_builder{Alias: "ops"}.Build()},
		Emails: []*rstr.MeEmail{
			rstr.MeEmail_builder{Address: "erin@contoso.example", DateVerified: timestamppb.Now()}.Build(),
		},
		Identities: []*rstr.SignInIdentity{
			rstr.SignInIdentity_builder{Provider: "github", Subject: "10667035"}.Build(),
		},
		Credentials: []*rstr.SignInCredential{rstr.SignInCredential_builder{Kind: "password"}.Build()},
	}.Build()

	without := claimsOf(v, []string{"openid", "profile", "email", "identities"}, "site")
	with := claimsOf(v, []string{"openid", "profile", "email", "identities", "credentials"}, "site")

	x := require.New(t)
	x.Equal([]string{"password"}, with["credentials"])
	delete(with, "credentials")
	x.Equal(without, with)
}

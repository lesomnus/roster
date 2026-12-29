package login

import (
	"slices"

	rstr "github.com/lesomnus/roster/rstr"
)

// claimsOf is what goes in the `id_token`, from the one read this app makes.
//
// # Scope decides, and nothing else does
//
// A claim is in the token because the client asked for the scope that carries
// it. That is the OIDC contract and it is also the useful boundary: an tenant
// grants a client `email` by registering it with that scope, not by this app
// having an opinion. A scope nobody asked for produces no claim even when the
// read answered with one.
//
// `openid` is the subject and the subject alone, and it is not written here:
// Hydra puts `sub` in from what `acceptLoginRequest` was told, which is where
// it belongs -- one place decides who this is.
//
// # What is deliberately absent
//
// **`methods`.** `MeGetResponse` carries every RPC the person may call, and
// none of it goes in a token: it is roster's answer about roster, it is long,
// and a product reading permissions out of an `id_token` is a product holding a
// copy of an answer that changes without it. What a product wants is its own
// authorisation, keyed on `sub`.
//
// **Anything unverified, under `email`.** An address nobody has confirmed is a
// fact roster keeps on purpose, and it is not one to hand a relying party as
// *this is their email* -- `email_verified: false` reads as a smaller claim
// than it is, because most consumers of it do not branch. So the claim is a
// verified address -- the one verified first -- or there is no claim.
//
// **Any group not shown to this client.** `groups` is for the relying parties
// that cannot ask roster and grant on a list of names -- Dependency-Track,
// kube-apiserver -- and it carries the person's groups that a `GroupExposure`
// shows to `client`, the one the token is for. Never the rest of their
// membership: a client learns the groups a tenant's administrator chose for
// it, whatever else the person is in.
//
// **Anything of an identity but whose account it is.** `identities` is for the
// relying parties whose allow list is written by somebody with no view of
// roster, who cannot name a holder or a group and can name an account at a
// provider. It is `<provider>:<subject>` and nothing more: not the row's
// identifier, which means nothing outside roster, and not when it was linked.
// Nor is it folded into `profile` or `email`: account numbers are for a
// relying party registered to be told them.
//
// **Anything of a credential but its kind.** `credentials` says which kinds
// somebody has that roster would ask them for, and never a name, a date or
// whether one is locked: what a client weighs before a sensitive act is what
// could be asked, and the rest is the person's own page's.
func claimsOf(v *rstr.MeGetResponse, scope []string, client string) map[string]any {
	claims := map[string]any{}

	if slices.Contains(scope, "profile") {
		claims["preferred_username"] = v.GetAlias()
		if n := v.GetName(); n != "" {
			claims["name"] = n
		}
		// The directory already resolved display preferences. Source
		// identifiers, staff records and the raw observations stay there.
		if p := v.GetEffectiveProfile().GetValues(); p != nil {
			if p.GetPicture() != "" {
				claims["picture"] = p.GetPicture()
			}
			if p.GetTimeZone() != "" {
				claims["zoneinfo"] = p.GetTimeZone()
			}
			if p.GetLocale() != "" {
				claims["locale"] = p.GetLocale()
			}
		}

		// `teams`, and not `groups`. It was `groups`, which every relying
		// party reads as *permission groups* -- Keycloak's, Okta's, Entra's --
		// and a team is an organisation's structure, nothing to grant on. What
		// somebody may do is `HolderService/Reaches`, and `groups`, below, is
		// roster's own `Group`s, for the relying parties that cannot ask.
		//
		// Each alias once, in order. A team's alias is unique within a site
		// and not within a tenant, so somebody in `operators` at Seoul and at
		// Busan is in two teams of one name -- and the claim said it twice, in
		// whatever order the store answered. The site is not in a token, so
		// the second says nothing the first did not.
		teams := []string{}
		for _, t := range v.GetTeams() {
			teams = append(teams, t.GetAlias())
		}
		slices.Sort(teams)
		teams = slices.Compact(teams)
		if len(teams) > 0 {
			claims["teams"] = teams
		}
	}

	// Present whenever the scope is, and empty when none of their groups is
	// shown to this client: a relying party that syncs its teams from the
	// claim takes somebody out of the last one with it.
	if slices.Contains(scope, "groups") {
		groups := []string{}
		for _, g := range v.GetGroups() {
			if slices.Contains(g.GetClients(), client) {
				groups = append(groups, g.GetAlias())
			}
		}
		claims["groups"] = groups
	}

	// The address they proved first, of the ones they still have. `Me.Get`
	// answers proved addresses in the order they were proved (`server/me`), so
	// the first proved one of its answer is that: proving another does not
	// change what a relying party keys an account on, and the next one proved
	// is the claim only once the first is erased.
	if slices.Contains(scope, "email") {
		for _, e := range v.GetEmails() {
			if e.GetDateVerified() == nil {
				continue
			}

			claims["email"] = e.GetAddress()
			claims["email_verified"] = true

			break
		}
	}

	// Every account at a provider the person has, as `<provider>:<subject>`,
	// sorted and each once. Present whenever the scope is, and empty when they
	// have none, for `groups`' reason: a relying party that syncs who may come
	// in from the claim takes somebody out with their last account.
	//
	// Every one `Me.Get` answers, whichever this sign-in came through and
	// whether or not any sign-in has used it yet: the claim is roster's word
	// that these accounts are this person's, and an account an administrator
	// linked ahead is that word too. So a relying party that grants on it
	// trusts whoever may write an identity in that tenant, as one that grants
	// on `groups` trusts whoever may write a membership.
	//
	// A provider is a connection's name, held to an alias's grammar, and has
	// no colon in it (`server/core`'s `named`); a subject is the provider's and
	// may hold anything. So whoever reads the claim splits it at the first
	// colon, and nothing after it is escaped.
	if slices.Contains(scope, "identities") {
		identities := []string{}
		for _, i := range v.GetIdentities() {
			identities = append(identities, i.GetProvider()+":"+i.GetSubject())
		}
		slices.Sort(identities)
		claims["identities"] = slices.Compact(identities)
	}

	// The kinds of credential they have here that roster would ask them for,
	// sorted and each once: `password`, `totp`, `webauthn`. A second factor
	// nobody would be asked for, because it was never confirmed, is not among
	// them (`SignInCredential.unconfirmed`, by `server/vouch`'s rule), and nor
	// are recovery codes: a code is asked of nobody, and stands where a second
	// factor would only when that factor is what is asked. Present
	// whenever the scope is, and empty when there is none, for `identities`'
	// reason: a client can tell *has none* from *was not told*. Kinds only --
	// no name, no date, no lockout: what an app asks before a sensitive act is
	// whether roster would ask them for something, and their accounts at
	// providers are `identities`'.
	if slices.Contains(scope, "credentials") {
		kinds := []string{}
		for _, c := range v.GetCredentials() {
			if c.GetUnconfirmed() || c.GetKind() == recovery {
				continue
			}
			kinds = append(kinds, c.GetKind())
		}
		slices.Sort(kinds)
		claims["credentials"] = slices.Compact(kinds)
	}

	return claims
}

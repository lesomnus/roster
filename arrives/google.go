package arrives

import (
	"net/url"
	"slices"
	"strings"
)

// Google's sign-in: what it says about when it asked somebody, and about whose
// account it is.
//
// # Only when asked by name, and only where it was let
//
// Deleting an account reads when the provider last authenticated the person
// (`auth_time`, [Caller.Authenticated]). Google sends that only to an app that
// asks for it by name -- the `claims` parameter, with `auth_time` essential in
// the ID token -- and only where the app's Google Auth Platform project is
// published, verified and has *Session age claims* turned on, which it is not
// by default. So every round trip to Google's issuer asks ([asking]): a project
// with the setting answers with the time, and one without answers with none,
// which is a sign-in that cannot say.
//
// # And it does not ask again when asked
//
// Google lists the parameters its authorization endpoint takes, and `max_age`
// is not one of them; its `prompt` takes `none`, `consent` and
// `select_account`, and its own guide says it does not support Google Account
// reauthentication requests. So a round trip that wants a sign-in a moment ago
// ([Providers.Begin] with `again`) sends Google nothing more than any other
// round trip to it, and what it answers is when it last asked -- which is a
// moment ago when the browser was not signed in to Google.
//
// # And a company's address is not a company's account
//
// Anybody may make a Google account with an address they read mail at, and
// `email_verified` then says Google checked it when the account was made.
// Google's guide on verifying its ID token says which addresses it is
// authoritative for: one at `gmail.com`, and one whose token says
// `email_verified` and has `hd`, the domain of the Google Workspace or Cloud
// organisation the account belongs to. With no `hd`, Google is not, and the
// ownership of the mailbox may have changed since -- somebody the company let
// go, or who once read one of its mailboxes, still has the account. Under
// `domains`, and under `routed_only`, a domain routed to a connection at Google
// would make them one of its people.
//
// So `hd` is read, at Google's issuer and nowhere else, as `xms_edov` is read
// only in a token Microsoft signed, and what is made of it is
// [Caller.Personal]: a token with no `hd` is a personal account. Nothing is sent
// for it: `hd` in the authorization request is a hint for Google's page, and
// Google says to check the claim.
//
// Present and not empty is enough; it is **not** compared with the address's
// domain ([organisation]). An organisation has more than one domain and Google
// documents the claim as the organisation's, so a comparison would turn away
// its people at its second one. What makes presence enough is that the address
// is verified too: an organisation's account is at a domain the organisation
// proved to Google, so a verified address on it is one the organisation keeps.

// googleHosts is where Google signs people in and issues their ID tokens.
var googleHosts = []string{"accounts.google.com"}

// authTimeClaims asks for `auth_time` by name in the ID token, essential.
// Google uses it on every trip; Microsoft uses it when asking again without
// `max_age`, which otherwise makes the claim mandatory.
const authTimeClaims = `{"id_token":{"auth_time":{"essential":true}}}`

// google is whether an issuer is Google's sign-in, which decides what its
// authorization request asks for ([asking]) and whether a token's `hd` is
// anybody's word ([Caller.Personal]).
//
// By the host and over https, as [Providers.microsoft] reads Microsoft's: the
// fact is the host, and a name or a path is the operator's to choose.
func (p *Providers) google(issuer string) bool {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" {
		return false
	}
	if p.Google != "" {
		at, err := url.Parse(p.Google)

		return err == nil && at.Scheme == u.Scheme && strings.EqualFold(at.Host, u.Host)
	}

	return u.Scheme == "https" && slices.ContainsFunc(googleHosts, func(h string) bool { return strings.EqualFold(h, u.Host) })
}

// organisation is whether a token's `hd` names the organisation an account
// belongs to: a string, and not empty. Its value is not compared with anything
// (the file comment says why), and anything else -- absent, empty, not a
// string -- is no organisation.
func organisation(hd any) bool {
	v, ok := hd.(string)

	return ok && v != ""
}

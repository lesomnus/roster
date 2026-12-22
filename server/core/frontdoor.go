package core

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pderr"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/quote"
	"github.com/lesomnus/roster/server/vouch"
)

// What a tenant may write as where its people sign in.
//
// `TenantConfig.front_door` is an origin and nothing more, and this is the
// refusal that keeps it one: the front door's routes are the front door's, and
// a path written here would be a second copy of one of them -- `/login` today,
// and whatever the app renames it to tomorrow, kept in step by nobody.
//
// Held on the way in rather than read leniently on the way out. The value is
// read by two things -- the user console, which sends a browser to it, and
// `Vouch.Accept`, which refuses to mint while it is empty -- and a value that
// parses one way for the page and another for the mint is exactly the drift a
// rule on the write prevents.

// configOf is the settings as they are written: the front door trimmed to its
// origin, or refused, the profile's Slack reference held to being one, and who
// a sign-in may make a person of held to a level this build knows.
func configOf(c *app.TenantConfig) (*app.TenantConfig, error) {
	// A number no name is written as is stored as a number, and read by
	// every front door as no level at all; refused rather than kept as a
	// setting that says nothing anybody can read.
	if _, ok := app.TenantEnrol_name[int32(c.GetEnrol())]; !ok {
		return nil, pderr.Invalidf("config.enrol",
			"one of invited, expected, domains and enrolling, or unset for the front door's own")
	}
	if ref := c.GetProfile().GetSlackSecretRef(); ref != "" &&
		(len(ref) > 256 || strings.TrimSpace(ref) != ref || !strings.Contains(ref, ":")) {
		return nil, pderr.Invalidf("config.profile.slack_secret_ref",
			"a reference to where the deployment keeps the token -- `env:NAME` -- and not the token")
	}

	if err := recoveryLinkOf(c); err != nil {
		return nil, err
	}

	at, err := frontDoor(c.GetFrontDoor())
	if err != nil {
		return nil, err
	}
	if at == c.GetFrontDoor() {
		return c, nil
	}

	out := proto.Clone(c).(*app.TenantConfig)
	out.SetFrontDoor(at)

	return out, nil
}

// maySlack refuses a new Slack reference from anybody narrower than the
// deployment, which `tenant.ext.proto` argues for: what it names is one of the
// deployment's secrets, and the front door hands it to Slack. Keeping the one
// already written, and taking it away, hand nothing to anybody, so a tenant's
// administrator saving their settings with it unchanged is not refused.
func (s Core) maySlack(ctx context.Context, was, now *app.TenantConfig) error {
	ref := now.GetProfile().GetSlackSecretRef()
	if ref == "" || ref == was.GetProfile().GetSlackSecretRef() || s.deployment(ctx) {
		return nil
	}

	return status.Error(codes.PermissionDenied,
		"config.profile.slack_secret_ref: names one of the deployment's secrets, which the deployment writes; a tenant may keep it or take it away")
}

// mayHoldFactors refuses a tenant's `second_factor` or `recovery_codes` turned
// on where it could not work: a deployment that holds no key to wrap a secret
// with (`vouch.keys`, [WithKeyring]) can set nobody's authenticator app up and
// keep nobody's recovery codes, so the switch would shut out everybody of the
// tenant with a password, or offer codes nobody could make. One check for the
// two, naming whichever was said. Turning either off, and writing it false, is
// never refused.
func (s Core) mayHoldFactors(now *app.TenantConfig) error {
	if s.keyring.Current != "" {
		return nil
	}
	if now.GetSecondFactor() {
		return status.Error(codes.FailedPrecondition,
			"config.second_factor: this deployment holds no key to wrap a seed with (vouch.keys), so nobody could set an authenticator app up "+
				"and everybody with a password would be shut out; give it a key first")
	}
	if now.GetRecoveryCodes() {
		return status.Error(codes.FailedPrecondition,
			"config.recovery_codes: this deployment holds no key to keep recovery codes under (vouch.keys), so nobody could make a set; "+
				"give it a key first")
	}

	return nil
}

// recoveryLinkOf refuses a list of what finishes a recovery link
// (`TenantConfig.recovery_link`) that says a word roster does not read there,
// or one word twice: a kind nothing checks would be a list that says more
// than roster does, and a word twice is a list somebody misread. What is kept
// is the list as written, its order too.
func recoveryLinkOf(c *app.TenantConfig) error {
	seen := map[string]bool{}
	for _, k := range c.GetRecoveryLink() {
		switch k {
		case vouch.KindTotp, vouch.KindWebAuthn, vouch.KindRecovery:
		default:
			return pderr.Invalidf("config.recovery_link",
				"%s is not a kind that finishes a recovery link; each is one of totp, webauthn and recovery", quote.Sent(k))
		}
		if seen[k] {
			return pderr.Invalidf("config.recovery_link", "%s is listed twice; each kind is listed once", quote.Sent(k))
		}
		seen[k] = true
	}

	return nil
}

// mayLinkRecovery refuses settings, as they would stand after a write, whose
// `recovery_link` names `recovery` where the tenant does not say
// `recovery_codes`: a code would be listed as finishing a recovery link where
// nobody may keep one. One check on what the write leaves, so it holds
// whichever of the two was written last -- the list naming `recovery` in a
// tenant without codes, or the codes turned off under a list that names it --
// and the message says which to change, by the write that was made: `was` is
// the settings before it, nil where there were none.
func mayLinkRecovery(was, now *app.TenantConfig) error {
	if now.GetRecoveryCodes() || !slices.Contains(now.GetRecoveryLink(), vouch.KindRecovery) {
		return nil
	}
	if was.GetRecoveryCodes() && slices.Contains(was.GetRecoveryLink(), vouch.KindRecovery) {
		return status.Error(codes.FailedPrecondition,
			"config.recovery_codes: config.recovery_link names recovery, a recovery code, as finishing a recovery link; "+
				"take recovery out of that list first, or leave recovery_codes on")
	}

	return status.Error(codes.FailedPrecondition,
		"config.recovery_link: recovery is a recovery code, and this tenant does not let its people keep them (config.recovery_codes); "+
			"turn recovery_codes on first, or leave recovery out of the list")
}

// addWithConfig is [configOf] over the other write that carries settings.
func addWithConfig(req *app.TenantAddRequest) (*app.TenantAddRequest, error) {
	if !req.HasConfig() {
		return req, nil
	}
	cfg, err := configOf(req.GetConfig())
	if err != nil {
		return nil, err
	}
	if cfg == req.GetConfig() {
		return req, nil
	}

	out := proto.Clone(req).(*app.TenantAddRequest)
	out.SetConfig(cfg)

	return out, nil
}

// frontDoor is an origin -- scheme, host, a port if the deployment needs one
// -- and empty for none. Anything after the host is refused, and so is a
// scheme a browser would not be sent to.
func frontDoor(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}

	u, err := url.Parse(v)
	switch {
	case err != nil,
		u.Scheme != "http" && u.Scheme != "https",
		u.Host == "", u.User != nil, u.Opaque != "",
		u.Path != "" && u.Path != "/",
		u.RawQuery != "", u.ForceQuery, u.Fragment != "":
		return "", pderr.Invalidf("config.front_door",
			"an origin -- `https://account.contoso.example` -- and nothing after the host")
	}

	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

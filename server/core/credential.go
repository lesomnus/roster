package core

import (
	"context"
	"encoding/base32"
	"time"

	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	"google.golang.org/protobuf/types/known/timestamppb"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/quote"
	"github.com/lesomnus/roster/server/vouch"
)

// coreCredential is the layer over the generated `CredentialService`.
//
// The service is served now -- see `cmd/serve`'s register/closed -- but its
// generated reads and raw `Add` stay closed by method, so what reaches the
// wire is these overlays and `Erase`, and nothing that answers with a stored
// verifier. The
// hashing that made `Vouch.Set` a service rather than a `Credential.Add` lives
// here as a layer; this file is the beginning of moving that surface onto the
// entity it was always about. See `CLAUDE.md`, *Overlay before service, layer
// before overlay*.
type coreCredential struct {
	Core
	app.CredentialServiceServer
}

func (s Core) Credential() app.CredentialServiceServer {
	return coreCredential{s, s.Next().Credential()}
}

// Unlock opens an account too many wrong answers closed, without touching the
// secret. It is the operator write `Vouch.Unlock` was, now on the entity it is
// about and named by reference rather than by a sign-in form.
//
// Held to `mayReach`: a lockout you may clear is one you could have caused, so
// you may clear it for nobody whose permissions are not a subset of yours. That
// rule is `server/core`'s own -- the same `mayReach` every credential write
// meets -- so it is a line here rather than a service reaching back for it.
func (s coreCredential) Unlock(ctx context.Context, req *app.CredentialUnlockRequest) (*app.CredentialUnlockResponse, error) {
	kind := req.GetKind()
	if kind == "" {
		kind = vouch.KindPassword
	}

	v, err := s.Next().Credential().Get(ctx, app.CredentialGetRequest_builder{
		Ref: app.CredentialRef_builder{
			Kind: app.CredentialRefByKind_builder{
				Holder: req.GetHolder(),
				Kind:   z.Ptr(kind),
			}.Build(),
		}.Build(),
		Select: app.CredentialSelect_builder{
			DateUnlocked: z.Ptr(true),
			DateUpdated:  z.Ptr(true),
			Holder:       app.HolderSelect_builder{}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	holder, err := pdid.From(v.GetHolder().GetId())
	if err != nil {
		return nil, err
	}
	if err := s.mayReach(ctx, "holder", holder); err != nil {
		return nil, err
	}

	was := v.GetDateUnlocked()
	if _, err := s.Next().Credential().Patch(ctx, app.CredentialPatchRequest_builder{
		Ref:              app.CredentialRef_builder{Id: v.GetId()}.Build(),
		Failures:         z.Ptr(int32(0)),
		DateUnlockedNull: z.Ptr(true),
		DateUpdated:      v.GetDateUpdated(),
	}.Build()); err != nil {
		return nil, err
	}

	res := app.CredentialUnlockResponse_builder{}
	if was != nil {
		res.DateUnlocked = was
	}

	return res.Build(), nil
}

// Set writes the caller's own secret to the one given, hashing it -- what
// `Vouch.Set` was, now on the entity and named by a reference. The
// email/sign-in-form addressing stays with the recovery flow (option 2), so
// this takes a HolderRef and does no address lookup.
//
// A first password and a rotation are one call: absent, it is added; present,
// it is replaced and the lockout cleared. The three rules `Vouch.Set` carried
// travel with it -- the settable-kind check, the leaked-corpus refusal, and
// `mayReach` -- the last two now `server/core`'s own.
//
// **It is your own row or nothing.** Naming somebody else is refused here and
// pointed at [coreCredential.Issue], which is the verb for giving somebody a
// password they did not choose: it generates one, answers with it once, and
// voids what came before. Both used to be this method, held apart by
// `mayReach` -- and `mayReach` is the wrong shape for this one write. It asks
// whether the target is no wider than the caller, which protects an
// administrator from a junior and does nothing for an ordinary person, who is
// narrower than almost everybody. A password is the most persistent thing there is to write on
// somebody's row and it now has one door, which an operator walks through on
// purpose.
//
// Unframed callers are unaffected: `roster init`, `roster vouch set` and the
// Wasm sandbox reach the unwalled server, where there is nobody to refuse and
// the wiring is the control (`mayReach` reads the same way).
//
// `current` is required and verified first, a wrong one is counted like a
// wrong sign-in (`vouch.MaxFailures`, `vouch.LockFor`), and a locked row is not
// compared at all. That is what `ChangeMine` was for, folded back in here so
// that a person and an operator call one method about one row and only the
// layer knows the difference.
//
// # A first password of your own takes a sign-in a few minutes old
//
// With no `current`, because there is nothing to hold -- and on a sign-in made
// within [FirstPasswordWithin], by the credential the call arrived with
// (`keys.Authenticated`): a password typed, a provider that says it just asked,
// a recovery link spent.
//
// It was allowed from any session at all, and that was the wrong trade. A
// bearer that merely acts as somebody -- a session left open since the
// morning, a cookie lifted from a browser -- could set a password they never
// chose, and unlike the bearer it does not expire and they are not told:
// temporary access became permanent access, quietly, which is a takeover that
// outlives everything a sign-out ends. It was allowed because the one thing
// that would close it without mail was a fresh credential and nothing said
// which credential a call arrived on. `Delegation.date_authenticated` says so
// now, and `MeService.Leave` reads it for the same reason.
//
// What it costs is somebody whose way in cannot say when it asked them --
// GitHub never does, Google only where its project lets it -- and who has never
// had a password. The road for them is a recovery link to an address of theirs
// somebody proved, where the tenant offers one, which hands them a password and
// a sign-in with it is minutes old; where it does not, an operator. An
// operator giving somebody a password (`Issue`) and a change that proves the
// one held are not this rule: neither is a bearer minting itself a way in.
func (s coreCredential) Set(ctx context.Context, req *app.CredentialSetRequest) (*app.CredentialSetResponse, error) {
	if len(req.GetSecret()) == 0 {
		return nil, status.Error(codes.InvalidArgument, "secret: must not be empty")
	}

	kind := req.GetKind()
	if kind == "" {
		kind = vouch.KindPassword
	}
	// Only a kind something can later check, which is `vouch.Settable`'s whole
	// subject: a second factor is `Enrol`'s and a kind nothing checks is a row
	// no call on any plane can take back. See its comment.
	if err := vouch.Settable(kind); err != nil {
		return nil, err
	}

	// A leaked secret is refused before anything is read or hashed -- a fact
	// about the secret, not about the person, so the refusal cannot depend on
	// whether they exist.
	// Length before the corpus and before the hash: the cheapest refusal
	// first, and the ceiling is what keeps the hash from being made to cost
	// whatever a caller likes.
	if kind == vouch.KindPassword {
		switch n := len(req.GetSecret()); {
		case n < s.password.MinLength:
			return nil, status.Errorf(codes.InvalidArgument, "secret: at least %d characters", s.password.MinLength)
		case n > MaxSecretLength:
			return nil, status.Errorf(codes.InvalidArgument, "secret: at most %d characters", MaxSecretLength)
		}
	}

	if s.breached != nil {
		bad, err := s.breached(ctx, req.GetSecret())
		if err != nil {
			return nil, status.Error(codes.Internal, "whether this secret is known cannot be answered just now")
		}
		if bad {
			return nil, status.Error(codes.FailedPrecondition,
				"this one is in a corpus of leaked passwords; pick another")
		}
	}

	sum, err := vouch.Hash(req.GetSecret())
	if err != nil {
		return nil, status.Error(codes.Internal, "the secret cannot be stored just now")
	}

	// Read the person before writing, so the escalation rule has an id to
	// compare and an Add cannot point its edge at somebody who is gone.
	who, err := s.Next().Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref:    req.GetHolder(),
		Select: app.HolderSelect_builder{All: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	holder, err := pdid.From(who.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.mayReach(ctx, "holder", holder); err != nil {
		return nil, err
	}

	// Whose row this is decides one thing: your own asks for the password you
	// hold, anybody else's must not be asked for it.
	// Whose row this is decides what has to be proved. Your own asks for the
	// password you hold; anybody else's is an operator write and must not be
	// asked for it, and `mayReach` below is what holds that to somebody no
	// wider than the caller.
	//
	// Whether a **caller** may name anybody else at all is not decided here:
	// that is [Self], a layer above this one, which `Issue` enters below.
	f, framed := frame.From(ctx)
	own := framed && !f.Actor.IsZero() && f.Actor == holder
	if !own && len(req.GetCurrent()) != 0 {
		return nil, status.Error(codes.InvalidArgument,
			"current: is for your own password; naming somebody else, leave it out")
	}

	ref := app.HolderRef_builder{Id: who.GetId()}.Build()
	byKind := app.CredentialRef_builder{
		Kind: app.CredentialRefByKind_builder{Holder: ref, Kind: z.Ptr(kind)}.Build(),
	}.Build()

	// The stored verifier is read here, in process, and only for the caller's
	// own row -- the wire method that would answer it (`Get`) is closed.
	v, err := s.Next().Credential().Get(ctx, app.CredentialGetRequest_builder{
		Ref: byKind,
		Select: app.CredentialSelect_builder{
			DateUpdated:  z.Ptr(true),
			Secret:       z.Ptr(own || s.password.NoReuse > 0),
			Previous:     z.Ptr(s.password.NoReuse > 0),
			Failures:     z.Ptr(own),
			DateUnlocked: z.Ptr(own),
		}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) != codes.NotFound {
			return nil, err
		}
		// None yet: add it, and for your own row that means with nothing to
		// prove but a sign-in a few minutes old -- see the method comment.
		// `current` is ignored rather than refused: a page that sent one has
		// not done anything wrong, it has guessed about a row it cannot read.
		if own {
			if err := s.freshlySignedIn(ctx, holder, "a first password of your own",
				"a recovery link mailed to your address hands you one instead"); err != nil {
				return nil, err
			}
		}
		if _, err := s.Next().Credential().Add(ctx, app.CredentialAddRequest_builder{
			Holder: ref,
			Kind:   kind,
			Secret: sum,
		}.Build()); err != nil {
			return nil, err
		}

		return &app.CredentialSetResponse{}, nil
	}

	if own {
		// Refused here rather than by the comparison below, which would count
		// it as a wrong answer: a page that sends nothing has not guessed, and
		// somebody holding the session could otherwise lock the account out by
		// sending nothing repeatedly. There **is** a password now -- the branch
		// above is the case where there is not.
		if len(req.GetCurrent()) == 0 {
			return nil, status.Error(codes.PermissionDenied,
				"current: your own password is changed by proving the one you hold")
		}
		if err := s.reauth(ctx, v, req.GetCurrent()); err != nil {
			return nil, err
		}
	}

	// Replace it, clearing the lockout -- somebody who set it is not who the
	// lockout was protecting against -- under the version read, so a concurrent
	// write is reported rather than lost.
	patch := app.CredentialPatchRequest_builder{
		Ref:              app.CredentialRef_builder{Id: v.GetId()}.Build(),
		Secret:           sum,
		Failures:         z.Ptr(int32(0)),
		DateUnlockedNull: z.Ptr(true),
		DateRotated:      timestamppb.Now(),
		DateUpdated:      v.GetDateUpdated(),
	}
	if kind == vouch.KindPassword && s.password.NoReuse > 0 {
		// Against the one held and the ones before it, compared the way a
		// sign-in compares -- which is what makes this cost a hash per
		// remembered password and is the price of the setting. After the
		// re-authentication above, so a wrong current password is counted
		// before anything is said about the new one.
		previous, err := s.unused(v, req.GetSecret())
		if err != nil {
			return nil, err
		}
		patch.Previous = previous
	}

	if own && kind == vouch.KindPassword {
		// Their own password, replaced by proving the one before it: and what
		// that one opened is ended with it, as [coreCredential.Issue] ends it
		// for a password somebody else wrote.
		//
		// It did not, on purpose -- *somebody changing their own password would
		// sign themselves out of everything with nothing having said so*. That
		// is who it was for and not who it protects: a password is changed
		// because somebody else may have it, and whoever that is was signed in
		// already, and went on being for as long as their session had left
		// (#275).
		//
		// Everything, the session making this call too: one stamp every door
		// reads, which is what `Holder.Invalidate` is. Keeping one back would
		// be a list of sessions, and there is none.
		//
		// One transaction with the write, so that neither is there without the
		// other.
		if err := s.only(ctx, who.GetId(), func(next app.Server, tx dialect.Driver) error {
			if _, err := next.Credential().Patch(ctx, patch.Build()); err != nil {
				return err
			}

			_, err := s.over(next, tx).Holder().Invalidate(ctx, app.HolderInvalidateRequest_builder{Ref: ref}.Build())

			return err
		}); err != nil {
			return nil, err
		}

		return &app.CredentialSetResponse{}, nil
	}

	if _, err := s.Next().Credential().Patch(ctx, patch.Build()); err != nil {
		return nil, err
	}

	return &app.CredentialSetResponse{}, nil
}

// FirstPasswordWithin is how recently somebody has to have proved who they are
// to give themselves a first password: five minutes, `me.LeaveWithin`'s, for
// its reason. Shorter than a delegation lives, so a page open since the morning
// signs in again first; longer than the walk from a sign-in to the form, so
// doing it at once never has to.
const FirstPasswordWithin = 5 * time.Minute

// freshlySignedIn refuses a call whose credential does not say `who` proved who
// they are within [FirstPasswordWithin].
//
// `what` is the act, as the refusal names it; `instead` is what to do where no
// sign-in could ever say so.
func (s coreCredential) freshlySignedIn(ctx context.Context, who pdid.Id, what, instead string) error {
	since, err := keys.Authenticated(ctx, s.Next(), who)
	if err != nil {
		return err
	}

	switch ago := time.Since(since); {
	case since.IsZero():
		return status.Errorf(codes.FailedPrecondition,
			"%s takes a sign-in that says when you proved who you are, and this call "+
				"came with none -- a key somebody else minted for you, a session at a console, or a directory "+
				"that does not say when it asked you; %s", what, instead)
	case ago > FirstPasswordWithin:
		return status.Errorf(codes.FailedPrecondition,
			"you proved who you are %s ago; sign in again, and %s takes being within %s of doing so",
			ago.Truncate(time.Minute), what, FirstPasswordWithin)
	}

	return nil
}

// ownFactor holds taking away a second factor of the caller's **own** to a
// sign-in a few minutes old.
//
// # Why
//
// It asked that the caller be the person and nothing more, and a credential
// that acts as somebody is not somebody having just proved it. `Set` asks for
// the password held, and a first one for this same fresh sign-in, *so that
// temporary access cannot be turned into a way in of its own choosing*. Taking
// a second factor off is the mirror: what is left is the password alone, for
// whoever has it, and a key minted last year or a page open since the morning
// did it (#275).
//
// The whole sign-in and not the password alone. Since roster's own sign-in
// asks the second factor, somebody who has one has just answered it -- which
// is what taking it off should take. Somebody who has lost it cannot, and is
// who the next paragraph is for.
//
// Somebody else's is not asked this. It is the reach rule's, and a lost phone
// is taken off by whoever administers the person.
//
// Adding one is not asked either, yet: it is what a person with a key of their
// own does from a terminal (`roster vouch enrol`), and what somebody a
// directory signed in does where the directory does not say when.
func (s coreCredential) ownFactor(ctx context.Context, holder pdid.Id) error {
	f, framed := frame.From(ctx)
	if !framed || f.Actor.IsZero() || f.Actor != holder {
		return nil
	}

	return s.freshlySignedIn(ctx, holder, "taking a second factor off your own account",
		"sign in at your account page and do it there, or ask whoever administers you")
}

// Issue makes a password nobody chose, answers with it once, and ends every
// session the person had.
//
// It is `Vouch.Reset` and `IssueService.IssuePassword`, which were one verb on
// two services -- see `credential_svc.ext.proto` for why each was somewhere
// else and why neither reason survived. What is here that was in neither: the
// write is this layer's own [coreCredential.Set], so the length rule, the
// leaked corpus, `NoReuse`, `date_rotated` and `mayReach` all run.
// `IssuePassword` wrote through the generated verbs and had none of them.
//
// # It is somebody else's row, and that is a rule rather than a habit
//
// Refused for your own, and pointed at `Set`. The two are the halves of one
// column and the line between them is *what did you have to know*: `Set` asks
// for the password you hold, and that is what stops a credential which merely
// **acts as** somebody -- a session, a delegation lifted from an app -- from
// turning temporary access into a password of its own choosing that does not
// expire and that they are never told about. `Issue` asks for nothing, so
// letting it name the caller would be that same door with no lock on it.
//
// `Vouch.Reset` refused it too, but by accident and in the wrong words: it
// wrote through `Set`, so an operator asking for a fresh password of their own
// was answered *current: your own password is changed by proving the one you
// hold* -- about a request that has no `current` in it and never could. The
// refusal was right and unreadable. It is one line here now, and it says which
// verb to use.
//
// # Both writes, or neither
//
// D26 left the invalidation out of `Set` deliberately -- somebody changing
// their own password should not be signed out of everything with nothing having
// said so -- and it belongs to this act, which is the one recovery from a
// takeover goes through. `Vouch.Reset` did it after the fact and best effort,
// because failing the whole call would have left the caller unsure which half
// happened. Inside [Core.only] there is no such half: a stack built on a driver
// runs both in one transaction, and one that was rebound onto somebody else's
// runs inside theirs. A stack with neither -- the admin port, which is built
// with no `On` -- is where the old best-effort shape remains, and it is written
// here rather than discovered.
func (s coreCredential) Issue(ctx context.Context, req *app.CredentialIssueRequest) (*app.CredentialIssueResponse, error) {
	kind := req.GetKind()
	if kind == "" {
		kind = vouch.KindPassword
	}
	if kind != vouch.KindPassword {
		// A second factor is `Enrol`, which generates a seed and answers with it
		// once -- the same shape as this and a different act, because what
		// somebody does with a seed is scan it rather than read it out.
		return nil, status.Errorf(codes.InvalidArgument,
			"kind: %s is not a password; a second factor is Enrol", quote.Sent(kind))
	}

	// Whoever this is about, resolved **here** and once, before the passphrase
	// is made -- so a call about nobody costs nothing, and so both writes below
	// are about the same person by construction rather than by agreement.
	// `Vouch.Reset` resolved twice and the second one forgot the address form,
	// which left a reset by email changing the password and no sessions.
	ref, err := s.whosePassword(ctx, req)
	if err != nil {
		return nil, err
	}

	if f, ok := frame.From(ctx); ok && !f.Actor.IsZero() {
		who, err := pdid.From(ref.GetId())
		if err != nil {
			return nil, err
		}
		if who == f.Actor {
			return nil, status.Error(codes.PermissionDenied,
				"a password of your own is Set, which asks for the one you hold; this one asks for nothing")
		}
	}

	secret, err := vouch.Passphrase()
	if err != nil {
		return nil, status.Error(codes.Internal, "a secret cannot be made just now")
	}

	if err := s.only(ctx, ref.GetId(), func(next app.Server, tx dialect.Driver) error {
		// This layer again over the transaction's server, so `Set`'s rules run
		// inside it rather than beside it. `Next()` alone would be the bare
		// server, where a credential write has no rules at all.
		in := s.over(next, tx)
		if _, err := (coreCredential{in, next.Credential()}).Set(ctx, app.CredentialSetRequest_builder{
			Holder: ref,
			Kind:   kind,
			Secret: []byte(secret),
		}.Build()); err != nil {
			return err
		}

		// And everything issued before now is void: a password reset that
		// leaves the old sessions alive is not a reset, and this is where
		// recovery from a takeover happens.
		_, err := in.Holder().Invalidate(ctx, app.HolderInvalidateRequest_builder{Ref: ref}.Build())

		return err
	}); err != nil {
		return nil, err
	}

	return app.CredentialIssueResponse_builder{Secret: secret}.Build(), nil
}

// whosePassword resolves whom a password is issued for -- the three ways
// `Vouch.Reset` and `IssuePassword` took between them, told apart by the plane.
//
// `ApiKey.Issue`'s `whoseKey` is the same function one file over and the same
// reasoning: which plane a caller is on is `WithPrefix`, a fact about the stack
// that answered, so `holder_alias` off the control plane and `holder`/`email` on
// it are refused by the wiring rather than by a flag.
func (s coreCredential) whosePassword(ctx context.Context, req *app.CredentialIssueRequest) (*app.HolderRef, error) {
	// One of the three or none: they are a `oneof`, so a request cannot carry
	// two.
	alias, ref, email := req.GetHolderAlias(), req.GetHolder(), req.GetEmail()
	byName, byRef, byMail := alias != "", ref != nil, email != nil

	switch {
	case s.prefix == "":
		// A stack assembled without `WithPrefix` cannot say which plane it is,
		// and the two differ in whether a name matching nobody is a new
		// operator or a typo. It issues nothing rather than guess.
		return nil, status.Error(codes.Unimplemented,
			"this server was not told which plane it answers for")

	case s.prefix == keys.PrefixTenant:
		switch {
		case byName:
			return nil, status.Error(codes.InvalidArgument,
				"holder_alias: a bare alias names one row only where there is one tenant, which is the "+
					"control plane; here somebody is a `holder` or an `email` of theirs")

		case byMail:
			// Through the wall like every other read here, so an address in a
			// tenant this caller cannot see is a NotFound rather than a
			// password issued into it.
			v, err := s.Next().Email().Get(ctx, app.EmailGetRequest_builder{
				Ref:    email,
				Select: app.EmailSelect_builder{Holder: app.HolderSelect_builder{}.Build()}.Build(),
			}.Build())
			if err != nil {
				return nil, err
			}

			return app.HolderRef_builder{Id: v.GetHolder().GetId()}.Build(), nil

		case !byRef:
			return nil, status.Error(codes.InvalidArgument, "holder: whose password this is")
		}

		// Read back through the wall, so a reference this caller cannot see is
		// a NotFound. `put` would narrow it too; this is so the refusal names
		// the field.
		w, err := s.Next().Holder().Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
		if err != nil {
			return nil, err
		}

		return app.HolderRef_builder{Id: w.GetId()}.Build(), nil

	case byRef || byMail:
		return nil, status.Error(codes.InvalidArgument,
			"this plane has one tenant, so somebody is a `holder_alias`")

	case !byName:
		return nil, status.Error(codes.InvalidArgument, "holder_alias: whose password this is")
	}

	return s.holderNamed(ctx, alias)
}

// reauth is the proof a caller gives before their own password is replaced:
// the one they hold, compared timing-safe against the stored verifier.
//
// A wrong answer is a wrong sign-in and is counted as one -- the same
// `MaxFailures` and `LockFor` as `Verify`, on the same columns -- so a stolen
// delegation cannot guess its way past this any faster than past the sign-in
// form. `ChangeMine` compared without counting, which was a hole this closes.
// A locked row is refused before it is compared, for the reason the sign-in
// refuses one: the lock is what the comparison's cost was buying.
func (s coreCredential) reauth(ctx context.Context, v *app.Credential, current []byte) error {
	if until := v.GetDateUnlocked(); until != nil && until.AsTime().After(time.Now()) {
		return status.Errorf(codes.PermissionDenied,
			"locked until %s after too many wrong answers", until.AsTime().Format(time.RFC3339))
	}

	same, err := vouch.Compare(v.GetSecret(), current)
	if err != nil {
		return status.Error(codes.Internal, "the stored password cannot be read")
	}
	if same {
		return nil
	}

	n := v.GetFailures() + 1
	patch := app.CredentialPatchRequest_builder{
		Ref:         app.CredentialRef_builder{Id: v.GetId()}.Build(),
		Failures:    z.Ptr(n),
		DateUpdated: v.GetDateUpdated(),
	}
	if n >= s.lockout.Failures {
		patch.DateUnlocked = timestamppb.New(time.Now().Add(s.lockout.For))
		patch.Failures = z.Ptr(int32(0))
	}
	// Best effort, like `Verify`'s: a count lost to a concurrent write is a
	// worse thing to fail the call over than to under-count.
	_, _ = s.Next().Credential().Patch(ctx, patch.Build())

	return status.Error(codes.PermissionDenied, "the current password is not the one held")
}

// Enrol makes a second factor and answers with it once -- the write `Vouch.Enrol`
// was, on the entity it writes a row to. A `totp` seed is generated, wrapped
// with the deployment's key and answered once (the row itself is the secret, so
// it cannot go through `Set`, which hashes); a `webauthn` public key is checked
// and kept, with nothing to answer.
//
// The seed is wrapped with `server/core`'s keyring, which is the same one
// `server/vouch` reads a code back with -- handed to the layer by
// `core.WithKeyring` so the crypto stays in `server/vouch` and only the
// orchestration is here. A deployment that holds no key refuses a `totp`, since
// a seed it cannot wrap is one nothing can ever read back.
//
// Held to `mayReach` like every credential write: adding a way in for somebody
// is one of the two things they sign in with, so you may enrol a factor for
// nobody whose permissions are not a subset of yours. The row goes in
// unconfirmed (`Verify` moves its step), which is `server/vouch`'s to enforce.
// enrol is `Enrol`'s work: a factor made for `ref`, answered as a seed and URI
// (both empty for webauthn). One path whoever `ref` is -- `mayReach` passes for
// a caller writing their own and refuses one wider than the caller -- which is
// why there is no self-only twin of it; see the service comment in
// `credential_svc.ext.proto`.
func (s coreCredential) enrol(ctx context.Context, ref *app.HolderRef, kind, name, issuer string, attestation []byte) (string, string, error) {
	switch kind {
	case vouch.KindTotp:
		if len(attestation) > 0 {
			return "", "", pderr.Invalidf("attestation",
				"a seed is made here; a request carrying one has not decided which ceremony it is doing")
		}
		if s.keyring.Current == "" {
			return "", "", status.Error(codes.Unimplemented,
				"this deployment holds no key to wrap a seed with, so it cannot hold a second factor")
		}

	case vouch.KindWebAuthn:
		if len(attestation) == 0 {
			return "", "", pderr.Invalidf("attestation",
				"an authenticator makes this one; roster is handed the public half")
		}

	default:
		// A password is `Set` or `Issue`, and neither is a thing a phone or a
		// key holds. Refused rather than routed: a caller asking for one here
		// has misunderstood which act they are doing.
		return "", "", status.Errorf(codes.InvalidArgument,
			"kind: %s is not something to enrol; a password is Set or Issued", quote.Sent(kind))
	}

	// Read the person before writing, for the alias the URI carries and the id
	// the escalation rule compares -- and through `Next()`, so a caller who
	// cannot see them cannot enrol a way into their account either.
	who, err := s.Next().Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref:    ref,
		Select: app.HolderSelect_builder{Alias: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return "", "", err
	}

	holder, err := pdid.From(who.GetId())
	if err != nil {
		return "", "", err
	}
	if err := s.mayReach(ctx, "holder", holder); err != nil {
		return "", "", err
	}

	on := app.HolderRef_builder{Id: who.GetId()}.Build()

	if kind == vouch.KindWebAuthn {
		// Checked before it is written: an attestation nobody verified is a row
		// that answers to whoever sent it.
		v, err := vouch.Register(attestation)
		if err != nil {
			return "", "", pderr.Invalidf("attestation", "%s", err)
		}

		if _, err := s.Next().Credential().Add(ctx, app.CredentialAddRequest_builder{
			Holder: on,
			Kind:   vouch.KindWebAuthn,
			Name:   name,
			Secret: v.Stored,

			// The counter the authenticator reported, so the first assertion has
			// something to exceed. Registering **is** the proof here, so unlike a
			// seed there is no unconfirmed state to be in.
			LastStep: v.Count,
		}.Build()); err != nil {
			return "", "", err
		}

		// The private half never left the authenticator, so there is nothing to
		// answer with.
		return "", "", nil
	}

	seed, err := vouch.TotpSeed()
	if err != nil {
		return "", "", status.Error(codes.Internal, "a seed cannot be made just now")
	}

	stored, err := s.keyring.Wrap(seed)
	if err != nil {
		return "", "", status.Error(codes.Internal, "a seed cannot be stored just now")
	}

	if _, err := s.Next().Credential().Add(ctx, app.CredentialAddRequest_builder{
		Holder: on,
		Kind:   vouch.KindTotp,
		Name:   name,
		Secret: stored,
	}.Build()); err != nil {
		return "", "", err
	}

	if issuer == "" {
		issuer = "roster"
	}

	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(seed),
		vouch.TotpUri(issuer, who.GetAlias(), seed), nil
}

// Enrol makes a second factor and answers with it once -- the write `Vouch.Enrol`
// was, on the entity it writes a row to, named by a reference. See [coreCredential.enrol].
// A set of recovery codes is [coreCredential.recovery].
func (s coreCredential) Enrol(ctx context.Context, req *app.CredentialEnrolRequest) (*app.CredentialEnrolResponse, error) {
	if req.GetKind() == vouch.KindRecovery {
		return s.recovery(ctx, req)
	}

	seed, uri, err := s.enrol(ctx, req.GetHolder(), req.GetKind(), req.GetName(), req.GetIssuer(), req.GetAttestation())
	if err != nil {
		return nil, err
	}

	return app.CredentialEnrolResponse_builder{Seed: seed, Uri: uri}.Build(), nil
}

// recovery makes a set of recovery codes for somebody, replacing the one they
// had, and answers the ten once (`server/vouch/recovery.go`).
//
// # Who, and from what
//
// **The person's own, and nobody else's.** A framed caller who is not them
// -- no actor, or another -- is refused whatever they hold: an administrator
// who could make somebody's codes would be handed them, and nobody reads
// anybody's codes. A call with no frame is the deployment's own and is not
// asked, as [coreCredential.ownFactor] does not ask it. `mayReach` runs as it
// does for every kind.
//
// For oneself it takes a sign-in a few minutes old ([coreCredential.freshlySignedIn]),
// which is what taking one's own factor off takes: a new set ends the old
// one, so it is a removal too, and what it hands out stands for the second
// factor. A page open since the morning must not be able to mint that.
//
// # And only where it could stand for something
//
// The tenant says `recovery_codes`, and the person has a second factor of
// their own ([vouch.OwnFactor]): an authenticator app somebody confirmed, or
// a security key. A set of codes is not one.
//
// # One row
//
// A new set replaces the old: where there is a row, its `secret` is patched
// under the `date_updated` just read, and a patch that lost -- a code struck
// that instant -- is the store's refusal, passed on; where there is none, the
// row is added.
func (s coreCredential) recovery(ctx context.Context, req *app.CredentialEnrolRequest) (*app.CredentialEnrolResponse, error) {
	if req.GetName() != "" {
		return nil, pderr.Invalidf("name", "recovery codes are one set a person, and have no name")
	}
	if len(req.GetAttestation()) > 0 {
		return nil, pderr.Invalidf("attestation",
			"recovery codes are made here; a request carrying an attestation has not decided which ceremony it is doing")
	}
	if s.keyring.Current == "" {
		return nil, status.Error(codes.Unimplemented,
			"this deployment holds no key to keep recovery codes under, so it cannot make a set")
	}

	who, err := s.Next().Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: req.GetHolder(),
		Select: app.HolderSelect_builder{
			Tenant: app.TenantSelect_builder{Config: z.Ptr(true)}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	holder, err := pdid.From(who.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.mayReach(ctx, "holder", holder); err != nil {
		return nil, err
	}
	f, framed := frame.From(ctx)
	if framed && (f.Actor.IsZero() || f.Actor != holder) {
		return nil, status.Error(codes.PermissionDenied,
			"recovery codes are made by their own person and by nobody else: whoever made them would be handed them")
	}

	if !vouch.RecoveryCodesOn(who.GetTenant()) {
		return nil, status.Error(codes.FailedPrecondition,
			"this tenant does not let its people keep recovery codes (config.recovery_codes)")
	}

	on := app.HolderRef_builder{Id: who.GetId()}.Build()
	var was *app.Credential
	own := false
	after := ""
	for {
		vs, err := s.Next().Credential().List(ctx, app.CredentialListRequest_builder{
			Filters: []*app.CredentialFilter{app.CredentialFilter_builder{Holder: on}.Build()},
			After:   after,
		}.Build())
		if err != nil {
			return nil, err
		}
		for _, v := range vs.GetItems() {
			own = own || vouch.OwnFactor(v.GetKind(), v.GetLastStep())
			if v.GetKind() == vouch.KindRecovery && v.GetName() == "" {
				was = v
			}
		}

		after = vs.GetNext()
		if after == "" {
			break
		}
	}
	if !own {
		return nil, status.Error(codes.FailedPrecondition,
			"recovery codes stand where a second factor would, and there is none here: "+
				"set an authenticator app up, or register a security key, first")
	}

	if framed {
		if err := s.freshlySignedIn(ctx, holder, "making recovery codes",
			"sign in at your account page and make them there"); err != nil {
			return nil, err
		}
	}

	shown, stored, err := vouch.NewRecoveryCodes(s.keyring)
	if err != nil {
		return nil, status.Error(codes.Internal, "recovery codes cannot be made just now")
	}

	if was == nil {
		if _, err := s.Next().Credential().Add(ctx, app.CredentialAddRequest_builder{
			Holder: on,
			Kind:   vouch.KindRecovery,
			Secret: stored,
		}.Build()); err != nil {
			return nil, err
		}
	} else if _, err := s.Next().Credential().Patch(ctx, app.CredentialPatchRequest_builder{
		Ref:         app.CredentialRef_builder{Id: was.GetId()}.Build(),
		Secret:      stored,
		DateUpdated: was.GetDateUpdated(),
	}.Build()); err != nil {
		return nil, err
	}

	return app.CredentialEnrolResponse_builder{Codes: shown}.Build(), nil
}

// Erase takes away a second factor. The admin port also lets an operator
// remove a password when the holder has another working sign-in method.
func (s coreCredential) Erase(ctx context.Context, req *app.CredentialRef) (*app.CredentialEraseResponse, error) {
	v, err := s.CredentialServiceServer.Get(ctx, app.CredentialGetRequest_builder{
		Ref: req,
		Select: app.CredentialSelect_builder{
			Kind:   z.Ptr(true),
			Holder: app.HolderSelect_builder{}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			// Erasing what is not there succeeds, which is `Erase`'s rule.
			return app.CredentialEraseResponse_builder{}.Build(), nil
		}

		return nil, err
	}
	if v.GetKind() == vouch.KindPassword && !s.operators {
		return nil, status.Error(codes.FailedPrecondition,
			"password removal is available on the admin port")
	}
	holder, err := pdid.From(v.GetHolder().GetId())
	if err != nil {
		return nil, err
	}
	if err := s.mayReach(ctx, "ref", holder); err != nil {
		return nil, err
	}
	if err := s.ownFactor(ctx, holder); err != nil {
		return nil, err
	}

	var out *app.CredentialEraseResponse
	err = s.only(ctx, v.GetHolder().GetId(), func(next app.Server, tx dialect.Driver) error {
		if vouch.Begins(v.GetKind()) {
			if err := s.over(next, tx).notTheirLastWayIn(ctx, v.GetHolder().GetId(), v.GetId(), nil); err != nil {
				return err
			}
		}

		w, err := next.Credential().Erase(ctx, app.CredentialRef_builder{Id: v.GetId()}.Build())
		if err != nil {
			return err
		}
		out = w

		return nil
	})
	if err != nil {
		return nil, err
	}

	return out, nil
}

// unused refuses a new password that is the one held or one of the last
// `NoReuse` before it, and answers with what `previous` becomes: the one held
// in front, the rest behind it, cut to the number kept.
func (s coreCredential) unused(v *app.Credential, secret []byte) ([][]byte, error) {
	was := append([][]byte{v.GetSecret()}, v.GetPrevious()...)
	for _, sum := range was {
		if len(sum) == 0 {
			continue
		}
		same, err := vouch.Compare(sum, secret)
		if err != nil {
			return nil, status.Error(codes.Internal, "a stored password cannot be read")
		}
		if same {
			return nil, status.Errorf(codes.FailedPrecondition,
				"this one was used before; the last %d are refused", s.password.NoReuse)
		}
	}
	if len(was) > s.password.NoReuse {
		was = was[:s.password.NoReuse]
	}

	return was, nil
}

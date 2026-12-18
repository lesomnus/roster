package vouch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"strings"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// Recovery codes: a set of ten a person keeps, each good once where a second
// factor is asked, in a tenant that says so (`TenantConfig.recovery_codes`,
// #760).
//
// # What a code is, and what it is not
//
// Not a way in ([Begins] is false of it) and not a second factor somebody
// **has**: it stands where every one of theirs would. So it is offered only
// beside a second factor of their own still to prove, and always last
// ([Server.factors]); it is refused presented first ([Server.verify]); and
// proved, nothing of theirs is left to ask ([stoodFor]). Somebody whose phone
// is lost gives a code where the code from the phone is asked, and is in.
//
// # What is kept
//
// One row a person, kind `recovery`, name empty. Its `secret` is the SHA-256
// of each code not yet used, one after another, **and the whole wrapped by
// the keyring** a TOTP seed is wrapped by ([Keyring.Wrap]). Both, each for its
// own reason:
//
//   - A code is short enough for a person to type -- fifty bits -- so its
//     digest alone falls to whoever has a copy of the database and an
//     afternoon. The keyring is what a second factor is kept under already,
//     and a copy of the rows without it is a copy of nothing.
//   - The digest inside means what roster holds is not the codes. Nothing
//     unwraps a row into something to show: not a read somebody may make, not
//     a mistake of roster's own. A code is readable once, in the answer that
//     made it.
//
// `last_step` is not used: codes are spent in no order, so a step cannot say
// which are gone. The list says it, and spending one is writing the list
// again ([Server.strike]).

// KindRecovery is a set of recovery codes.
const KindRecovery = "recovery"

const (
	// RecoveryCodes is how many codes a set holds.
	RecoveryCodes = 10

	// recoveryLen is how many characters of the base32 alphabet a code is:
	// fifty bits, typed in two halves of five.
	recoveryLen = 10
)

// OwnFactor is whether a credential of `kind`, whose last accepted step is
// `lastStep`, is a **second factor of somebody's own**: not what begins a
// sign-in, not a set of recovery codes, and not a `totp` nobody confirmed.
//
// The one sentence for every place that asks: whether somebody may make
// codes at all (`CredentialService.Enrol`), and whether a code is offered
// beside what is left ([Server.factors]). A `recovery` row is not one, here
// or anywhere: it stands where one would, and a code standing for a code is
// a way in made of nothing.
func OwnFactor(kind string, lastStep int64) bool {
	return ownKind(kind) && !Unconfirmed(kind, lastStep)
}

// ownKind is [OwnFactor] of a kind, before anything is known of a row.
func ownKind(kind string) bool {
	k := kindOf(kind)

	return !Begins(k) && k != KindRecovery
}

// NewRecoveryCodes is a set, as a person is shown it -- lower-case, a hyphen
// in the middle -- and as it is kept: the keyring's wrap of each code's
// digest, one after another.
func NewRecoveryCodes(keys Keyring) ([]string, []byte, error) {
	enc := base32.StdEncoding.WithPadding(base32.NoPadding)

	shown := make([]string, 0, RecoveryCodes)
	sums := make([]byte, 0, RecoveryCodes*sha256.Size)
	for range RecoveryCodes {
		// Ten characters of base32 are fifty bits, which is what seven bytes
		// begin with; the rest of the last one is dropped.
		b := make([]byte, 7)
		if _, err := randRead(b); err != nil {
			return nil, nil, status.Error(codes.Internal, "recovery codes cannot be made just now")
		}
		code := strings.ToLower(enc.EncodeToString(b)[:recoveryLen])

		sum := sha256.Sum256([]byte(code))
		sums = append(sums, sum[:]...)
		shown = append(shown, code[:recoveryLen/2]+"-"+code[recoveryLen/2:])
	}

	stored, err := keys.Wrap(sums)
	if err != nil {
		return nil, nil, err
	}

	return shown, stored, nil
}

// KeepRecoveryCodes makes a set for `holder` and writes it, answering the ten
// once: the one function a set is written by, asked by
// `CredentialService.Enrol` at the account page and by [Server.Enrol] in the
// sign-in that sets an app up. Who may ask, and when, is each caller's, and
// stays where it is.
//
// One row a person. Where `was` is their row, its `secret` is patched under
// the `date_updated` it was read with, so a new set ends the old one, and a
// patch that lost -- a code struck that instant -- is the store's refusal,
// passed on. Where `was` is nil, the row is added.
func KeepRecoveryCodes(ctx context.Context, creds app.CredentialServiceServer, keys Keyring, holder *app.HolderRef, was *app.Credential) ([]string, error) {
	shown, stored, err := NewRecoveryCodes(keys)
	if err != nil {
		return nil, status.Error(codes.Internal, "recovery codes cannot be made just now")
	}

	if was == nil {
		if _, err := creds.Add(ctx, app.CredentialAddRequest_builder{
			Holder: holder,
			Kind:   KindRecovery,
			Secret: stored,
		}.Build()); err != nil {
			return nil, err
		}

		return shown, nil
	}

	if _, err := creds.Patch(ctx, app.CredentialPatchRequest_builder{
		Ref:         app.CredentialRef_builder{Id: was.GetId()}.Build(),
		Secret:      stored,
		DateUpdated: was.GetDateUpdated(),
	}.Build()); err != nil {
		return nil, err
	}

	return shown, nil
}

// recoveryAtSetUp is the set [Server.Enrol] hands somebody beside the app it
// just set up, where their tenant says `recovery_codes`: a fresh one,
// replacing whatever they had ([KeepRecoveryCodes]).
//
// Replacing always is one rule for every set-up. Somebody with a set and no
// factor is somebody whose factor was taken off, and whoever takes a factor
// off because it was lost with its codes takes the codes too: setting up
// anew does that for them. And a set made by a set-up nobody finished was
// never shown, which nothing stored tells apart from one that was.
//
// It opens nothing until the app is confirmed, and nothing here makes that
// so: a code is offered only beside a second factor of their own
// ([Server.factors]), which an app nobody confirmed is not, and taken only
// where it is offered.
func (s *Server) recoveryAtSetUp(ctx context.Context, holder pdid.Id) ([]string, error) {
	who := app.HolderRef_builder{Id: holder.Bytes()}.Build()

	was, err := s.credentialNamed(ctx, s.open, who, KindRecovery, "")
	switch {
	case status.Code(err) == codes.NotFound:
		was = nil
	case err != nil:
		return nil, err
	}

	return KeepRecoveryCodes(ctx, s.open.Credential(), s.keys, who, was)
}

// recoveryDigest is what is kept of what somebody typed: case, hyphens and
// spaces are not part of a code.
func recoveryDigest(typed []byte) [sha256.Size]byte {
	code := strings.Map(func(r rune) rune {
		switch r {
		case '-', ' ', '\t', '\n', '\r':
			return -1
		}

		return r
	}, strings.ToLower(string(typed)))

	return sha256.Sum256([]byte(code))
}

// Recovery is a wrapped list of digests and a code.
type Recovery struct{ Keys Keyring }

// Compare answers whether `secret` is one of the codes left, at step `0`:
// nothing here is counted by a step, so `claim` and `passed` write none.
func (v Recovery) Compare(stored, secret []byte, _ int64) (bool, int64, error) {
	_, ok, err := v.without(stored, secret)

	return ok, 0, err
}

// without is the list less the code `secret` is, and whether it was there.
//
// **Every** digest left is compared, in constant time, whichever matches: the
// time taken says neither whether one did nor which.
func (v Recovery) without(stored, secret []byte) ([]byte, bool, error) {
	sums, err := v.Keys.Unwrap(stored)
	if err != nil {
		return nil, false, err
	}
	if len(sums)%sha256.Size != 0 {
		return nil, false, ErrMalformed
	}

	want := recoveryDigest(secret)
	at := -1
	for i := 0; i < len(sums); i += sha256.Size {
		if subtle.ConstantTimeCompare(sums[i:i+sha256.Size], want[:]) == 1 {
			at = i
		}
	}
	if at < 0 {
		return nil, false, nil
	}

	return append(bytes.Clone(sums[:at]), sums[at+sha256.Size:]...), true, nil
}

// Burn is the unwrap and the ten comparisons a real one would have done,
// against a set made for nobody and kept nowhere -- [Totp.Burn]'s shape.
func (v Recovery) Burn(secret []byte) {
	_, stored, err := NewRecoveryCodes(v.Keys)
	if err != nil {
		return
	}

	_, _, _ = v.Compare(stored, secret, 0)
}

// RecoveryCodesOn is whether a tenant lets its people keep recovery codes. A
// nil tenant has said nothing.
func RecoveryCodesOn(t *app.Tenant) bool { return t.GetConfig().GetRecoveryCodes() }

// recoveryCodes is [RecoveryCodesOn] of `who`'s tenant, read here, at the
// step, and never taken from a caller: as [Server.secondFactor] reads its own.
func (s *Server) recoveryCodes(ctx context.Context, who pdid.Id) (bool, error) {
	h, err := s.open.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref:    app.HolderRef_builder{Id: who.Bytes()}.Build(),
		Select: app.HolderSelect_builder{Tenant: app.TenantSelect_builder{Config: z.Ptr(true)}.Build()}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return false, nil
		}

		return false, err
	}

	return RecoveryCodesOn(h.GetTenant()), nil
}

// strike spends the code `secret` is from `v`, a `recovery` row, and answers
// whether **this** call is the one that spent it -- with the row as it is now.
// It is [Server.claim] for a kind whose spent codes are a list and not a step,
// by claim's rule.
//
// # The write decides
//
// Always a patch of `secret` under `date_updated`: the list less that code,
// wrapped again. Two attempts holding one code both compared it true; the one
// whose write lands spent it, and the other reads the row again, finds the
// code gone, and is `no`. It is never decided by an erase, since erasing a row
// that is gone succeeds, and two attempts holding the last code would both be
// told they had it.
//
// A write that lost reads `secret`, `failures`, `date_unlocked` and
// `date_updated` again, as many times as claim does ([claimTries]): a code
// still there is tried again, a code or a row gone is somebody else's, and one
// that never lands is refused rather than accepted unrecorded.
//
// # The last code
//
// Struck, the row is erased after that patch, so that *has a `recovery` row*
// and *has a code left* are one fact. An erase that fails is the step's error,
// as a failed write in [Server.passed] is; a row left with nothing in it
// compares false to everything and is replaced by the next set. The row
// handed back carries the `date_updated` the patch answered, so a count
// cleared next is cleared against the row as it is, and is handed back even
// erased: a finished step's row is what [Server.Delegate] mints from, and it
// reads only whose it is.
func (s *Server) strike(ctx context.Context, v *app.Credential, secret []byte) (*app.Credential, bool, error) {
	r := Recovery{Keys: s.keys}

	for range claimTries {
		left, ok, err := r.without(v.GetSecret(), secret)
		if err != nil {
			return nil, false, status.Error(codes.Internal, "the stored verifier cannot be read")
		}
		if !ok {
			// Spent, by whoever got there first.
			return nil, false, nil
		}

		stored, err := s.keys.Wrap(left)
		if err != nil {
			return nil, false, status.Error(codes.Internal, "the stored verifier cannot be written")
		}

		got, err := s.open.Credential().Patch(ctx, app.CredentialPatchRequest_builder{
			Ref:         app.CredentialRef_builder{Id: v.GetId()}.Build(),
			Secret:      stored,
			DateUpdated: v.GetDateUpdated(),
		}.Build())
		if err == nil {
			next := proto.CloneOf(v)
			next.SetSecret(stored)
			next.SetDateUpdated(got.GetDateUpdated())

			if len(left) == 0 {
				if _, err := s.open.Credential().Erase(ctx, app.CredentialRef_builder{Id: v.GetId()}.Build()); err != nil {
					return nil, false, err
				}
			}

			return next, true, nil
		}
		if !raced(err) {
			return nil, false, err
		}

		at, err := s.open.Credential().Get(ctx, app.CredentialGetRequest_builder{
			Ref: app.CredentialRef_builder{Id: v.GetId()}.Build(),
			Select: app.CredentialSelect_builder{
				Secret:       z.Ptr(true),
				Failures:     z.Ptr(true),
				DateUnlocked: z.Ptr(true),
				DateUpdated:  z.Ptr(true),
			}.Build(),
		}.Build())
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return nil, false, nil
			}

			return nil, false, err
		}

		next := proto.CloneOf(v)
		next.SetSecret(at.GetSecret())
		next.SetFailures(at.GetFailures())
		next.SetDateUpdated(at.GetDateUpdated())
		if u := at.GetDateUnlocked(); u != nil {
			next.SetDateUnlocked(u)
		} else {
			next.ClearDateUnlocked()
		}
		v = next
	}

	// Never landed. Refused, since accepting it is accepting a code nothing
	// records as used.
	return nil, false, nil
}

// offers is whether `kind` is among what is left to prove for this attempt:
// [Server.factors], asked of it. A `recovery` code is taken at a step only
// where it is offered -- beside a second factor of their own still to prove,
// where the tenant says `recovery_codes` -- and the one rule decides both.
func (s *Server) offers(ctx context.Context, who pdid.Id, satisfied []string, kind string) (bool, error) {
	left, err := s.factors(ctx, who, satisfied)
	if err != nil {
		return false, err
	}
	for _, f := range left {
		if f.GetKind() == kind {
			return true, nil
		}
	}

	return false, nil
}

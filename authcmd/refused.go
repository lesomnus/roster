package authcmd

import (
	"errors"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pderr"

	"github.com/lesomnus/roster/signin"
)

// What an app's server refuses a sign-in for, as `relying.Api` writes it beside
// the refusal. By their names and not imported: a command line does not link
// what its server asks roster with, and a test holds these to those.
const (
	rosterDomain      = "roster"
	rosterSignedOut   = "SIGNED_OUT"
	rosterNotAdmitted = "NOT_ADMITTED"
)

// errEnded is a sign-in that is kept here and is one nowhere else. It is
// [signin.ErrNotSignedIn] to whoever asks.
var errEnded error = worded{signin.ErrNotSignedIn, "the server no longer takes the sign-in kept here: it was ended somewhere else, by signing out everywhere, a password that was changed or its key being removed; sign in again"}

// over is whether err is a server saying that the credential has ended, where
// signing in again is what helps.
func over(err error) bool {
	switch pderr.ReasonOf(err) {
	case pderr.UnknownToken, pderr.CredentialExpired:
		return true
	}

	return rosterReason(err) == rosterSignedOut
}

func rosterReason(err error) string {
	for _, d := range status.Convert(err).Details() {
		if v, ok := d.(*errdetails.ErrorInfo); ok && v.GetDomain() == rosterDomain {
			return v.GetReason()
		}
	}

	return ""
}

// notTaken is what the server said of the credential it was asked about, in its
// words, with the status left for the exit code.
func notTaken(err error) error {
	words := err.Error()
	var s interface{ GRPCStatus() *status.Status }
	if errors.As(err, &s) {
		// Without `rpc error: code = …`, which is no word to a person.
		words = s.GRPCStatus().Message()
	}
	if rosterReason(err) == rosterNotAdmitted {
		words += "; signing in again does not help"
	}

	return worded{err, "the server did not take the sign-in: " + words}
}

// worded is an error told in other words than its own.
type worded struct {
	error
	words string
}

func (e worded) Error() string { return e.words }
func (e worded) Unwrap() error { return e.error }

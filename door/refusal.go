package door

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// The refusal, which is what somebody who was told nothing beforehand reads:
// what was wrong, and each request that gets a key, written out whole. `begin`
// is the account front door's own shape (`account/device.go`), which refuses a
// field it does not know, and `rostertest/door_test.go` sends it there as it
// is written here.
type (
	refusal struct {
		Error  string `json:"error"`
		Reason string `json:"reason"`
		Help   string `json:"help"`
		SignIn signIn `json:"sign_in"`
	}
	signIn struct {
		Begin request[begin] `json:"begin"`
		Show  string         `json:"show"`
		Poll  request[poll]  `json:"poll"`
		Send  string         `json:"send"`
	}
	request[T any] struct {
		Method string `json:"method"`
		Url    string `json:"url"`
		Json   T      `json:"json"`
	}
	// begin has no `allow`, which the front door takes for a key that is for an
	// app: the door reads whose a key is and where it is good, so a method on
	// one would be read by nobody.
	//
	// And it says `sign_in`. Whoever sends this was refused at a site and is to
	// be let in as the person who says yes: the door reads whose the key is and
	// passes them on (`Config.Headers`), with what they may do there left to the
	// app, or to their bindings, and not to the key. That is somebody signed in
	// where a cookie cannot be, so it ends when they sign out everywhere, as the
	// browser's sign-in beside it does, and they are told that it is them there
	// rather than that it allows nothing, which at a door is not so. A script
	// whose key is to go on is handed one (`roster key add --app`), which no
	// refusal proposes.
	begin struct {
		Name        string `json:"name"`
		App         string `json:"app"`
		Scope       string `json:"scope"`
		DateExpired string `json:"date_expired"`
		SignIn      bool   `json:"sign_in"`
	}
	poll struct {
		DeviceCode string `json:"device_code"`
	}
)

// help is the one text here an agent acts on, so every name in it is one the
// refusal has, or an answer of the account front door's.
const help = "This site is behind a door that takes a person's key. " +
	"To get one, send `sign_in.begin` as it is written. " +
	"Show the person the address it answers as `verification_uri_complete`, and ask them to open it and say yes. " +
	"Send `sign_in.poll`, with the `device_code` begin answered, every `interval` seconds, which begin answers too, until it answers `token`: " +
	"`authorization_pending` is keep asking, `slow_down` is keep asking five seconds slower, and anything else is over. " +
	"Send the token as `Authorization: Bearer` with every request to this host, and keep it: it is good here until `date_expired`, or until the person signs out everywhere, for reading. " +
	"A key that writes is asked for on purpose, by the same request without `read-only` in its `scope`, and the person is told so."

// refuse says no, why, and what to do about it. Nothing is begun by it.
func (d *Door) refuse(w http.ResponseWriter, status int, a asked, reason string) {
	v := refusal{
		Error:  "forbidden",
		Reason: reason,
		Help:   help,
		SignIn: signIn{
			Begin: request[begin]{http.MethodPost, d.account + "/device/begin", begin{
				Name:        keyName(a.host),
				App:         d.app,
				Scope:       proposed(a.host),
				DateExpired: d.now().Add(d.life).UTC().Truncate(time.Second).Format(time.RFC3339),
				SignIn:      true,
			}},
			Show: "verification_uri_complete",
			Poll: request[poll]{http.MethodPost, d.account + "/device/poll", poll{"<device_code, from what begin answered>"}},
			Send: "Authorization: Bearer <token, from what poll answered>",
		},
	}
	if status == http.StatusUnauthorized {
		v.Error = "unauthorized"
		w.Header().Set("WWW-Authenticate", "Bearer")
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	e := json.NewEncoder(w)
	e.SetEscapeHTML(false) // it is read as text too, and `<` is in it
	e.SetIndent("", "  ")
	_ = e.Encode(v)
}

// maxScope is the most bytes a key's scope is: `rstr.MaxKeyScope`, which this
// does not import and `rostertest/door_test.go` holds it to.
const maxScope = 256

// proposed is the scope a refusal proposes: the host that was asked, to read.
func proposed(host string) string { return host + " " + readOnly }

// maxName is the most characters a key's name has: payday's `slug.AliasMaxLen`,
// which this does not import and `rostertest/door_test.go` holds it to.
const maxName = 63

// keyName is a name for a key at `host`: the host and six digits nobody chose,
// so that two terminals of one person are two names.
//
// A key's name is small letters and digits in groups joined by one hyphen, a
// letter first. So what else a host has is a hyphen, one for however many
// stand together; a host that begins with a digit has `at-` before it; and a
// long one is cut, since its end says least of which site it is.
func keyName(host string) string {
	var n [3]byte
	_, _ = rand.Read(n[:]) // it fills it or the process stops

	words := strings.FieldsFunc(host, func(c rune) bool { return !('a' <= c && c <= 'z' || '0' <= c && c <= '9') })
	name := strings.Join(words, "-")
	if name == "" || name[0] <= '9' {
		name = strings.TrimSuffix("at-"+name, "-")
	}
	name = strings.TrimSuffix(name[:min(len(name), maxName-7)], "-")

	return name + "-" + hex.EncodeToString(n[:])
}

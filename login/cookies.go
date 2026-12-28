package login

import (
	"net/http"
	"slices"
	"strings"
)

// cookies is one kind of this app's own cookies: a prefix, and one cookie a
// key under it -- the round trip's state, one a trip, and the way a browser
// came in last, one a tenant.
//
// # Eight of a kind, and no more
//
// A browser sends every cookie of this host on every request, and a request's
// headers are what the proxy in front of this app takes, to a bound of its
// own: a browser that held one of a kind for each trip it ever began, or each
// tenant it ever signed in to, would one day be answered 431 by that proxy at
// every page here, which is a login that does not work and says nothing of
// why. Neither kind is worth that. So setting a ninth drops all the others:
// what is lost is a trip somebody left half way, or a press of a button at a
// tenant they visit least, and the next sign-in has the one it just set.
//
// # One name, once, in an answer
//
// An answer that carries two `Set-Cookie` of one name leaves which wins to the
// browser (RFC 6265 § 4.1.1: a server should not), and the callback decides
// what it remembers only at its end, having said the opposite at its start.
// So every cookie written here takes the place of any `Set-Cookie` of its
// name already in the answer ([put]).
type cookies struct {
	// prefix is what every name of the kind begins with, before `__Host-`.
	prefix string

	// insecure is [Config.InsecureCookie]: the names bare, and no `Secure`.
	insecure bool
}

// held is how many of a kind a browser keeps before a ninth drops the rest.
const held = 8

// name is the cookie key's goes by: `__Host-` in front wherever cookies are
// `Secure`, as the session's always has, so that no other host of the domain
// can write one over it.
func (k cookies) name(key string) string {
	if k.insecure {
		return k.prefix + key
	}

	return "__Host-" + k.prefix + key
}

// set hands the browser key's cookie, for maxAge seconds, and where that is a
// ninth of the kind drops all the others.
func (k cookies) set(w http.ResponseWriter, r *http.Request, key, value string, maxAge int) {
	name := k.name(key)
	if others := slices.DeleteFunc(k.names(r), func(v string) bool { return v == name }); len(others) >= held {
		for _, v := range others {
			put(w, k.dropping(v))
		}
	}

	put(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   !k.insecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
}

// read is key's cookie, as the browser sent it.
func (k cookies) read(r *http.Request, key string) (string, bool) {
	c, err := r.Cookie(k.name(key))
	if err != nil {
		return "", false
	}

	return c.Value, true
}

// drop clears key's cookie.
func (k cookies) drop(w http.ResponseWriter, key string) {
	put(w, k.dropping(k.name(key)))
}

// dropAll clears every cookie of the kind the browser sent.
func (k cookies) dropAll(w http.ResponseWriter, r *http.Request) {
	for _, v := range k.names(r) {
		put(w, k.dropping(v))
	}
}

// names is the names of the kind the browser sent, each once.
func (k cookies) names(r *http.Request) []string {
	prefix := k.name("")

	var vs []string
	for _, c := range r.Cookies() {
		if strings.HasPrefix(c.Name, prefix) && len(c.Name) > len(prefix) && !slices.Contains(vs, c.Name) {
			vs = append(vs, c.Name)
		}
	}

	return vs
}

// dropping is a cookie that clears the one of that name, with the marks it
// was set with: a browser takes no `__Host-` cookie that is not `Secure`, a
// clearing one included.
func (k cookies) dropping(name string) *http.Cookie {
	return &http.Cookie{Name: name, Path: "/", MaxAge: -1, HttpOnly: true, Secure: !k.insecure}
}

// put adds c to the answer in place of any `Set-Cookie` of its name the answer
// already carries.
func put(w http.ResponseWriter, c *http.Cookie) {
	omitCookie(w, c.Name)
	http.SetCookie(w, c)
}

// omitCookie leaves a browser's existing cookie untouched, even if this
// response was going to replace or delete it.
func omitCookie(w http.ResponseWriter, key string) {
	h := w.Header()
	h["Set-Cookie"] = slices.DeleteFunc(h["Set-Cookie"], func(v string) bool {
		name, _, _ := strings.Cut(v, "=")

		return strings.TrimSpace(name) == key
	})
}

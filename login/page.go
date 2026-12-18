package login

import (
	"context"
	"encoding/json"
	"net/http"
)

// The page, built rather than served.
//
// `ts/login/` over the same `ts/lib/` the admin console and the account page are
// over, which is where the sign-in they both draw lives. It was one file of
// plain HTML for a day, on a reason that was about something else: `frontdoor`
// ships its browser half with **no build on purpose**, so that somebody else's
// Go product app can mount one route and write plain markup, and
// `examples/sso/account.html` is that page. roster's own pages were never the
// subject -- and roster already had one drawing this exact flow, with a
// security key and the rule about one attempt per first form, which the plain
// copy did not.
//
// So `login.page.dir` names a build, the way `account.page.dir` and
// `admin.console.dir` do. A deployment that serves the page from somewhere
// else leaves it out; what it must keep is the last hop, `POST /accept`,
// because that is the half no other front door has.

// page serves the built page: every screen at its own path, and the assets under
// them.
//
// One handler for both, because they are one page -- it reads which screen it
// is from the challenge in its own URL. A file server would answer 404 for
// `/login`, which is a path in the app and not a file in the build.
func (a *App) page() http.Handler {
	if a.c.Page == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "this deployment serves no sign-in page", http.StatusNotFound)
		})
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login", "/consent", "/logout", "/device", "/signed-out":
			// A screen, and the build has one document. Rewritten rather than
			// redirected: the challenge is in the query and a redirect that
			// dropped it would be a page with nothing to ask about.
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}

		// A form for one flow: a stale copy of the document is a browser
		// posting to a challenge that has been spent, so it is not kept at
		// all. The document, and not what it loads. The bundles under
		// `assets/` are named by their content and carry no challenge, and
		// what a browser may keep of them is the file server's to say
		// (`cmd.Page`) -- it was `no-store` on everything, which threw away
		// the caching of the one thing here that is safe to cache, and was
		// the one page of the four that set anything at all (#69).
		if r.URL.Path == "/" {
			w.Header().Set("cache-control", "no-store")
		}
		a.c.Page.ServeHTTP(w, r)
	})
}

func writeJson(w http.ResponseWriter, v any) {
	w.Header().Set("content-type", "application/json")
	w.Header().Set("cache-control", "no-store")

	_ = json.NewEncoder(w).Encode(v)
}

// What a request carries between `inFlow` and everything under it: the tenant
// whose flow this is, and -- for the outgoing calls -- the **name** that narrows
// this app's one key to that tenant's nominated holder.
//
// It was the tenant's own key here, one per customer. What the name buys over a
// key is that it is not a secret: a deployment adding a customer writes a `Host`
// row rather than distributing and later rotating a credential
// (`login/at.go`, #36).
type (
	atKey     struct{}
	tenantKey struct{}
	loginKey  struct{}
)

func withAt(ctx context.Context, at string) context.Context {
	return context.WithValue(ctx, atKey{}, at)
}

func atOf(ctx context.Context) (string, bool) {
	k, ok := ctx.Value(atKey{}).(string)

	return k, ok && k != ""
}

func withTenant(ctx context.Context, o *tenant) context.Context {
	return context.WithValue(ctx, tenantKey{}, o)
}

func tenantOf(ctx context.Context) (*tenant, bool) {
	o, ok := ctx.Value(tenantKey{}).(*tenant)

	return o, ok && o != nil
}

// withLogin carries the login request `inFlow` read beside the tenant, so that
// what is under it reads what the authorization request asked -- `prompt`, for
// a provider's round trip (`provider.go`) -- from the one read of Hydra a
// request makes, and asks it nothing again.
func withLogin(ctx context.Context, v *loginRequest) context.Context {
	return context.WithValue(ctx, loginKey{}, v)
}

func loginOf(ctx context.Context) (*loginRequest, bool) {
	v, ok := ctx.Value(loginKey{}).(*loginRequest)

	return v, ok && v != nil
}

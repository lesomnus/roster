package arrives

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	rstr "github.com/lesomnus/roster/rstr"
)

// What a sign-in says about somebody, kept where their profile has nothing.
//
// # Why at a sign-in
//
// It is the one moment anything here holds what a directory says about
// somebody, and for a picture the one moment anything can fetch it. Entra hands
// its photo only to a caller with a token for Microsoft Graph, and the token a
// sign-in is handed is used once and dropped: keeping it means `offline_access`
// and a refresh token in a database, which is a credential to the directory
// held for the sake of a photograph. So the front door that has the token
// reads the picture, and roster keeps it (`Holder.portrait`).

// fillTimeout bounds the whole of [Providers.Fill], which runs inside somebody's
// sign-in.
const fillTimeout = 10 * time.Second

// maxPicture is the most a picture may weigh. It is roster's limit
// (`HolderPortrayRequest.image`), so one larger is not fetched only to be
// refused.
const maxPicture = 2 << 20

// maxPictureURL is the longest `profile.picture` roster keeps.
const maxPictureURL = 2048

// Fill initializes the local display name and picture after the holder's
// first successful external sign-in. The marker is shared by all connections.
// Even an empty result finishes initialization, so clearing a field later is
// permanent. A failure here never decides authentication.
func (p *Providers) Fill(ctx context.Context, holder pdid.Id, who Caller) error {
	ctx, cancel := context.WithTimeout(ctx, fillTimeout)
	defer cancel()

	ref := rstr.HolderRef_builder{Id: holder.Bytes()}.Build()
	missing, err := p.roster.Holder().Fill(ctx, rstr.HolderFillRequest_builder{Ref: ref, CheckOnly: true}.Build())
	if err != nil || missing.GetInitialized() {
		return err
	}
	req := rstr.HolderFillRequest_builder{Ref: ref}
	if missing.GetNameless() {
		req.DisplayName = strings.TrimSpace(who.Name)
	}

	// Leave room for the final write even when the directory never answers.
	deadline, _ := ctx.Deadline()
	reserve := min(time.Second, time.Until(deadline)/4)
	read, stop := context.WithDeadline(ctx, deadline.Add(-reserve))
	missed := p.initial(read, who, missing, &req)
	stop()
	_, err = p.roster.Holder().Fill(ctx, req.Build())
	if len(req.Image) > 0 && (status.Code(err) == codes.InvalidArgument || status.Code(err) == codes.FailedPrecondition) {
		// A rejected image must not cost the name or a usable public URL.
		req.Image = nil
		_, err = p.roster.Holder().Fill(ctx, req.Build())
	}
	if req.Picture != "" && status.Code(err) == codes.InvalidArgument {
		req.Picture = ""
		_, err = p.roster.Holder().Fill(ctx, req.Build())
	}

	return errors.Join(err, missed)
}

func (p *Providers) initial(ctx context.Context, who Caller, missing *rstr.HolderFillResponse, req *rstr.HolderFillRequest_builder) error {
	needName := missing.GetNameless() && req.DisplayName == "" && who.token != nil
	needPicture := missing.GetPictureless() && (who.Picture != "" || who.token != nil)
	if !needName && !needPicture {
		return nil
	}
	c, v, err := p.discover(ctx, who.Tenant, who.Provider)
	if err != nil {
		return err
	}
	if c.GetIssuer() != who.issuer {
		// The row may have moved while the person was signing in.
		return fmt.Errorf("connection %s was moved to another issuer during this sign-in, and the first one's token is not sent to the second", who.Provider)
	}
	if api := p.gitHub(c.GetIssuer()); api != "" {
		// GitHub supplied the name and avatar in the original exchange.
		if needPicture && who.Picture != "" {
			req.Image, req.Picture, err = p.pictureAt(ctx, who.Picture, api, who.token)
		}
		return err
	}

	return p.openIDProfile(ctx, v, who, needName, needPicture, req)
}

// openIDProfile asks userinfo at most once for fields missing from the ID
// token. A missing or refused userinfo response cannot discard a token claim.
func (p *Providers) openIDProfile(ctx context.Context, v *oidc.Provider, who Caller, name, picture bool, req *rstr.HolderFillRequest_builder) error {
	var missed error
	if name || picture && who.Picture == "" {
		info, err := p.userinfo(ctx, v, who)
		if err != nil {
			missed = err
		} else {
			if name {
				req.DisplayName = strings.TrimSpace(info.Name)
			}
			if who.Picture == "" {
				who.Picture = info.Picture
			}
		}
	}
	if !picture || who.Picture == "" {
		return missed
	}
	var err error
	req.Image, req.Picture, err = p.pictureAt(ctx, who.Picture, v.UserInfoEndpoint(), who.token)
	return errors.Join(err, missed)
}

// pictureAt reads the image and returns a URL only when a browser can
// fetch it directly. A provider can require its own token on its API host.
//
// # Where the token goes
//
// To the provider's own API, and nowhere else: a picture on the host its
// userinfo answers from is fetched with the token, as Entra's must be, and is
// never a URL roster keeps, since no browser has that token. Anywhere else is
// fetched without it, over https, and only from an address on the internet --
// a `picture` claim is a URL somebody else wrote, and this process can reach
// what its author cannot. The provider's own API is held to an address on the
// internet too, or to one the deployment named (`dial.go`): where a provider
// is, is a row's word, and a row is a tenant's to write.
func (p *Providers) pictureAt(ctx context.Context, at, api string, tok *oauth2.Token) ([]byte, string, error) {
	u, err := url.Parse(at)
	if err != nil || u.Host == "" {
		return nil, "", fmt.Errorf("picture %q: not a URL", at)
	}

	if own(u, api) {
		img, err := get(ctx, p.own, u, tok)

		return img, "", err
	}
	if u.Scheme != "https" {
		return nil, "", nil
	}

	img, err := get(ctx, p.anywhere, u, nil)
	if err != nil || len(img) == 0 {
		return nil, "", err
	}
	if len(at) > maxPictureURL || u.User != nil {
		return img, "", nil
	}

	return img, at, nil
}

type profileClaims struct {
	Name    string `json:"name"`
	Picture string `json:"picture"`
}

func (p *Providers) userinfo(ctx context.Context, v *oidc.Provider, who Caller) (profileClaims, error) {
	if v.UserInfoEndpoint() == "" || who.token == nil {
		return profileClaims{}, nil
	}

	info, err := v.UserInfo(p.through(ctx), oauth2.StaticTokenSource(who.token))
	if err != nil {
		return profileClaims{}, fmt.Errorf("userinfo: %w", said(err))
	}

	// OpenID Connect Core 5.3.2 binds the response to the ID token's sub,
	// including when roster identifies this account by a different claim.
	if info.Subject != who.tokenSub() {
		return profileClaims{}, errors.New("userinfo: answered about somebody other than who signed in")
	}

	var claims profileClaims
	if err := info.Claims(&claims); err != nil {
		return profileClaims{}, fmt.Errorf("userinfo: %w", err)
	}
	return claims, nil
}

// own is whether a URL is on the provider's own API, which is where its
// userinfo is.
func own(u *url.URL, userinfo string) bool {
	w, err := url.Parse(userinfo)

	return err == nil && w.Host != "" && u.Scheme == w.Scheme && strings.EqualFold(u.Host, w.Host)
}

// get is one picture, as a browser showing it would fetch it. A 404 is
// somebody with no picture, which is not an error.
func get(ctx context.Context, c *http.Client, u *url.URL, tok *oauth2.Token) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "image/jpeg, image/png, image/webp, image/gif")
	if tok != nil {
		tok.SetAuthHeader(req)
	}

	res, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("picture: %w", err)
	}
	defer res.Body.Close()

	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, nil
	case tok != nil && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden):
		// The provider refusing its own token for its own picture is a
		// connection asking for too little, and worth saying in those words:
		// the status alone reads like a fault at the provider.
		return nil, fmt.Errorf("picture at %s: %s; does the connection ask for the scope its pictures need? Entra's is User.Read", u.Host, res.Status)
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("picture at %s: %s", u.Host, res.Status)
	}

	b, err := io.ReadAll(io.LimitReader(res.Body, maxPicture+1))
	if err != nil {
		return nil, fmt.Errorf("picture at %s: %w", u.Host, err)
	}
	if len(b) > maxPicture {
		return nil, fmt.Errorf("picture at %s: larger than %d bytes", u.Host, maxPicture)
	}

	return b, nil
}

// publicClient fetches from wherever a `picture` claim pointed: over https, and
// only from an address `allow` says is on the internet -- whatever the
// deployment said of its providers, since a claim is not one.
//
// The address is checked where the connection is made ([dialTo]), so it is
// the one actually dialled -- after every redirect, and after whatever DNS
// answered, including an answer that changed since anybody last looked. And no
// proxy, because a proxy is a host this process can reach and a claim's author
// cannot, which is the thing being refused.
func publicClient(allow func(netip.Addr) bool) *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: dialTo(func(_ string, ip netip.Addr) string {
				if allow(ip) {
					return ""
				}

				return "is not an address on the internet"
			}),
			TLSHandshakeTimeout: 5 * time.Second,
			ForceAttemptHTTP2:   true,
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 3 || r.URL.Scheme != "https" {
				return errors.New("a redirect away from https, or one too many")
			}

			return nil
		},
	}
}

// Ranges a public address is not in, beside what [netip.Addr] already knows.
var (
	// The space a carrier puts its subscribers behind (RFC 6598): private in
	// all but name.
	shared = netip.MustParsePrefix("100.64.0.0/10")

	// "This network" (RFC 1122), which some systems connect to themselves.
	here = netip.MustParsePrefix("0.0.0.0/8")
)

// public is whether an address is one on the internet: not this machine, not a
// private network, not a link, not a carrier's shared space.
func public(ip netip.Addr) bool {
	ip = ip.Unmap()

	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !shared.Contains(ip) && !here.Contains(ip)
}

package bearer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lesomnus/roster/rstr/wire"
)

// The messages, as protojson writes them, with the fields this package reads
// and no others. `rostertest/bearer_test.go` reads this file, and holds each
// field's name and kind to the message its type's comment begins with, so a
// field renamed at roster fails there and not here at run time, where it would
// read as empty.
type (
	// payday.TokenIntrospectRequest
	introspectRequest struct {
		Token string `json:"token"`
	}

	// payday.TokenIntrospectResponse
	introspectResponse struct {
		Id           []byte    `json:"id"`
		TenantId     []byte    `json:"tenantId"`
		Grant        grant     `json:"grant"`
		DateExpired  time.Time `json:"dateExpired"`
		Scope        string    `json:"scope"`
		CredentialId []byte    `json:"credentialId"`
		SignIn       bool      `json:"signIn"`
	}

	// payday.Grant. Each axis is a flag and a list, and a list that is empty
	// beside a flag that is off allows nothing.
	grant struct {
		AnyTenant bool     `json:"anyTenant"`
		AnySet    bool     `json:"anySet"`
		AnyAction bool     `json:"anyAction"`
		Actions   []string `json:"actions"`
	}

	// roster.HolderReachesRequest
	reachesRequest struct {
		Ref    holderRef `json:"ref"`
		App    holderRef `json:"app,omitzero"`
		Roster bool      `json:"roster,omitempty"`
	}

	// roster.HolderReachesResponse
	reachesResponse struct {
		Everywhere  []string  `json:"everywhere"`
		DateStarted time.Time `json:"dateStarted"`
		DateExpired time.Time `json:"dateExpired"`
	}

	// roster.HolderGetRequest
	getRequest struct {
		Ref    holderRef    `json:"ref"`
		Select holderSelect `json:"select"`
	}

	// roster.HolderRef
	holderRef struct {
		Id []byte `json:"id"`
	}

	// roster.HolderSelect. Only Profile can ask for the personal alias.
	// The ordinary standing check still reads no personal fields.
	holderSelect struct {
		Tenant          tenantSelect `json:"tenant,omitzero"`
		Alias           bool         `json:"alias,omitempty"`
		DateInvalidated bool         `json:"dateInvalidated,omitempty"`
		DateDisabled    bool         `json:"dateDisabled,omitempty"`
		DateStarted     bool         `json:"dateStarted,omitempty"`
		DateExpired     bool         `json:"dateExpired,omitempty"`
		DateErased      bool         `json:"dateErased,omitempty"`
	}

	// roster.TenantSelect
	tenantSelect struct {
		DateClosed bool `json:"dateClosed"`
	}

	// roster.Holder
	holder struct {
		Id              []byte    `json:"id"`
		Alias           string    `json:"alias"`
		Tenant          tenant    `json:"tenant"`
		DateInvalidated time.Time `json:"dateInvalidated"`
		DateDisabled    time.Time `json:"dateDisabled"`
		DateStarted     time.Time `json:"dateStarted"`
		DateExpired     time.Time `json:"dateExpired"`
		DateErased      time.Time `json:"dateErased"`
	}

	// roster.Tenant
	tenant struct {
		Id         []byte    `json:"id"`
		DateClosed time.Time `json:"dateClosed"`
	}

	// roster.EmailListRequest
	emailListRequest struct {
		Filters []emailFilter `json:"filters"`
		Size    int32         `json:"size"`
		After   string        `json:"after,omitempty"`
		Select  emailSelect   `json:"select"`
	}

	// roster.EmailFilter
	emailFilter struct {
		Holder holderRef `json:"holder"`
	}

	// roster.EmailSelect
	emailSelect struct {
		Holder       holderSelect `json:"holder"`
		TenantId     bool         `json:"tenantId"`
		Address      bool         `json:"address"`
		DateVerified bool         `json:"dateVerified"`
		DateErased   bool         `json:"dateErased"`
	}

	// roster.EmailListResponse
	emailListResponse struct {
		Items []email `json:"items"`
		Next  string  `json:"next"`
	}

	// roster.Email
	email struct {
		Holder       holder    `json:"holder"`
		TenantId     []byte    `json:"tenantId"`
		Address      string    `json:"address"`
		DateVerified time.Time `json:"dateVerified"`
		DateErased   time.Time `json:"dateErased"`
	}

	// roster.MeGetResponse. The application's own grants, never the
	// caller's memberships or linked accounts.
	appGrants struct {
		Id        []byte   `json:"id"`
		Tenant    []byte   `json:"tenant"`
		Methods   []string `json:"methods"`
		EverySite bool     `json:"everySite"`
		Sites     [][]byte `json:"sites"`
		Apps      [][]byte `json:"apps"`
	}

	// roster.GroupMembershipListRequest
	membershipListRequest struct {
		Filters []membershipFilter `json:"filters"`
		Size    int32              `json:"size"`
		After   string             `json:"after,omitempty"`
		Select  membershipSelect   `json:"select"`
	}

	// roster.GroupMembershipFilter
	membershipFilter struct {
		Holder holderRef `json:"holder"`
	}

	// roster.GroupMembershipSelect
	membershipSelect struct {
		Holder     holderSelect `json:"holder"`
		Group      groupSelect  `json:"group"`
		DateErased bool         `json:"dateErased"`
	}

	// roster.GroupMembershipListResponse
	membershipListResponse struct {
		Items []membership `json:"items"`
		Next  string       `json:"next"`
	}

	// roster.GroupMembership
	membership struct {
		Holder     holder    `json:"holder"`
		Group      group     `json:"group"`
		DateErased time.Time `json:"dateErased"`
	}

	// roster.GroupRef
	groupRef struct {
		Id []byte `json:"id"`
	}

	// roster.GroupSelect
	groupSelect struct {
		Tenant     tenantSelect `json:"tenant,omitzero"`
		Alias      bool         `json:"alias,omitempty"`
		DateErased bool         `json:"dateErased,omitempty"`
	}

	// roster.Group
	group struct {
		Id         []byte    `json:"id"`
		Tenant     tenant    `json:"tenant"`
		Alias      string    `json:"alias"`
		DateErased time.Time `json:"dateErased"`
	}

	// roster.GroupExposureListRequest
	exposureListRequest struct {
		Filters []exposureFilter `json:"filters"`
		Size    int32            `json:"size"`
		After   string           `json:"after,omitempty"`
		Select  exposureSelect   `json:"select"`
	}

	// roster.GroupExposureFilter
	exposureFilter struct {
		Ref exposureRef `json:"ref"`
	}

	// roster.GroupExposureRef
	exposureRef struct {
		Carried carried `json:"carried"`
	}

	// roster.GroupExposureRefByCarried
	carried struct {
		Group  groupRef `json:"group"`
		Client string   `json:"client"`
	}

	// roster.GroupExposureSelect
	exposureSelect struct {
		Group      groupSelect `json:"group"`
		Client     bool        `json:"client"`
		DateErased bool        `json:"dateErased"`
	}

	// roster.GroupExposureListResponse
	exposureListResponse struct {
		Items []exposure `json:"items"`
		Next  string     `json:"next"`
	}

	// roster.GroupExposure
	exposure struct {
		Group      group     `json:"group"`
		Client     string    `json:"client"`
		DateErased time.Time `json:"dateErased"`
	}

	// roster.IdentityListRequest
	identityListRequest struct {
		Filters []identityFilter `json:"filters"`
		Size    int32            `json:"size"`
		After   string           `json:"after,omitempty"`
		Select  identitySelect   `json:"select"`
	}

	// roster.IdentityFilter
	identityFilter struct {
		Holder holderRef `json:"holder"`
	}

	// roster.IdentitySelect
	identitySelect struct {
		Holder     holderSelect `json:"holder"`
		TenantId   bool         `json:"tenantId"`
		Provider   bool         `json:"provider"`
		Subject    bool         `json:"subject"`
		DateErased bool         `json:"dateErased"`
	}

	// roster.IdentityListResponse
	identityListResponse struct {
		Items []identity `json:"items"`
		Next  string     `json:"next"`
	}

	// roster.Identity
	identity struct {
		Holder     holder    `json:"holder"`
		TenantId   []byte    `json:"tenantId"`
		Provider   string    `json:"provider"`
		Subject    string    `json:"subject"`
		DateErased time.Time `json:"dateErased"`
	}
)

// standing is the account state and access period in `standing.Standing`.
type standing struct {
	tenant                                string
	invalidated, disabled, erased, closed time.Time
	started, expired                      time.Time
}

func (v standing) active(now time.Time) bool {
	return v.disabled.IsZero() && v.erased.IsZero() && v.closed.IsZero() &&
		wire.InWindow(now, v.started, v.expired)
}

// wait is [Wait], which a test makes short.
var wait = Wait

// maxBody bounds each answer, including one page of a holder's addresses.
const maxBody = 1 << 20

// roster is roster's HTTP listener, and the app there.
type roster struct {
	at   string
	key  string
	to   string // what `roster-at` says, empty for a tenant's own key
	http *http.Client
	wait time.Duration
}

func (r roster) introspect(ctx context.Context, token string) (Caller, error) {
	v, err := call[introspectResponse](ctx, r, introspect, introspectRequest{Token: token})
	if err != nil {
		return Caller{}, err
	}
	if len(v.Id) != idSize {
		return Caller{}, failed(ctx, fmt.Errorf("%s: an answer that names nobody", introspect))
	}
	if !v.Grant.AnyTenant || !v.Grant.AnySet {
		// roster narrows no key this way today. One that says so is narrower
		// than this can hold it to, so it is not held to less than it says.
		return Caller{}, fmt.Errorf("%w: it is narrowed to a tenant or a site, which is not read here", ErrRefused)
	}

	return Caller{
		Holder:     formatId(v.Id),
		Tenant:     formatId(v.TenantId),
		Credential: formatId(v.CredentialId),
		Scope:      v.Scope,
		Expires:    v.DateExpired,
		SignIn:     v.SignIn,
		byKey:      true,
		key:        v.Grant.Actions,
		whole:      v.Grant.AnyAction,
	}, nil
}

func (r roster) reaches(ctx context.Context, holder, app string) (reachesResponse, error) {
	id, err := parseId(holder)
	if err != nil {
		return reachesResponse{}, failed(ctx, err)
	}
	req := reachesRequest{Ref: holderRef{Id: id}}
	if app != "" {
		req.App.Id, err = parseId(app)
		if err != nil {
			return reachesResponse{}, failed(ctx, err)
		}
	}
	// An omitted app asks about the caller's own roles. In either case only
	// everywhere applies. Methods includes roles held at a single site.
	return call[reachesResponse](ctx, r, reaches, req)
}

func (r roster) standing(ctx context.Context, id []byte) (standing, error) {
	v, err := r.account(ctx, id, false)
	return v.standing(), err
}

func (r roster) account(ctx context.Context, id []byte, wantAlias bool) (holder, error) {
	return call[holder](ctx, r, get, getRequest{
		Ref: holderRef{Id: id},
		Select: holderSelect{
			Tenant:          tenantSelect{DateClosed: true},
			Alias:           wantAlias,
			DateInvalidated: true,
			DateDisabled:    true,
			DateStarted:     true,
			DateExpired:     true,
			DateErased:      true,
		},
	})
}

func (v holder) standing() standing {
	return standing{
		tenant:      formatId(v.Tenant.Id),
		invalidated: v.DateInvalidated,
		disabled:    v.DateDisabled,
		started:     v.DateStarted,
		expired:     v.DateExpired,
		erased:      v.DateErased,
		closed:      v.Tenant.DateClosed,
	}
}

// call is one unary call in Connect's JSON: the request as the body, and an
// answer that is the message at 200 and `{"code", "message"}` at anything else.
//
// `not_found` is roster saying no such token, or nobody, and is [ErrRefused].
// Every other failure is [ErrUnreachable], those about the app among them --
// its key refused, its role not naming the method -- and so is an answer that
// is not Connect's, since an address that is not roster's answers 404 too. A
// path roster does not serve is `unimplemented` and not `not_found`, so a
// mistake in [Config.At] is never told to a caller as a bad token.
func call[T any](ctx context.Context, r roster, method string, in any) (T, error) {
	var out T
	body, err := json.Marshal(in)
	if err != nil {
		return out, failed(ctx, err)
	}

	within, cancel := context.WithTimeout(ctx, r.wait)
	defer cancel()
	req, err := http.NewRequestWithContext(within, http.MethodPost, r.at+method, bytes.NewReader(body))
	if err != nil {
		return out, failed(ctx, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("Authorization", "Bearer "+r.key)
	if r.to != "" {
		req.Header.Set(wire.HeaderAt, r.to)
	}

	res, err := r.http.Do(req)
	if err != nil {
		return out, failed(ctx, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return out, failed(ctx, err)
	}

	if res.StatusCode == http.StatusOK {
		if err := json.Unmarshal(raw, &out); err != nil {
			var none T
			return none, failed(ctx, fmt.Errorf("%s: not an answer of roster's: %w", method, err))
		}

		return out, nil
	}

	var no struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &no) != nil || no.Code == "" {
		return out, failed(ctx, fmt.Errorf("%s: %s, and not in roster's words", method, res.Status))
	}
	if no.Code == "not_found" {
		return out, fmt.Errorf("%w: %s", ErrRefused, no.Message)
	}

	return out, failed(ctx, fmt.Errorf("%s: %s: %s", method, no.Code, no.Message))
}

// failed is an asking that got no answer: the caller's doing where the caller's
// own context ended, and a roster that could not be asked otherwise, [Wait]
// running out among them.
func failed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("the call ended before roster answered: %w", ctx.Err())
	}

	return fmt.Errorf("%w: %w", ErrUnreachable, err)
}

// idSize is how long an identifier of roster's is: a UUID's sixteen bytes, and
// its text is how a token's `sub` spells one.
const idSize = 16

func formatId(b []byte) string {
	if len(b) != idSize {
		return ""
	}
	h := hex.EncodeToString(b)

	return strings.Join([]string{h[:8], h[8:12], h[12:16], h[16:20], h[20:]}, "-")
}

func parseId(v string) ([]byte, error) {
	h := strings.Split(v, "-")
	if len(h) == 5 && len(h[0]) == 8 && len(h[1]) == 4 && len(h[2]) == 4 && len(h[3]) == 4 && len(h[4]) == 12 {
		if b, err := hex.DecodeString(strings.Join(h, "")); err == nil {
			return b, nil
		}
	}

	return nil, errors.New("not an identifier")
}

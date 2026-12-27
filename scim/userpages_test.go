package scim_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/scim"
)

// TestAUserOccupiesOnePlaceAcrossPages: a machine in the list of accounts
// used to count towards startIndex even though the page skipped it. Filling
// the page then took the first person of the next one too (#848).
func TestAUserOccupiesOnePlaceAcrossPages(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	ctx := t.Context()

	machine := func(alias, label string) {
		t.Helper()
		h, err := d.s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(),
			Alias:  alias, Labels: map[string]string{label: alias},
		}.Build())
		x.NoError(err)
		_, err = d.s.Ungated.Identity().Add(ctx, rstr.IdentityAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: h.GetId()}.Build(), Provider: "entra", Subject: guid(t),
		}.Build())
		x.NoError(err)
	}
	machine("loft", rstr.LabelApp)
	erin := d.someone(t, "erin", erinOid)
	machine("login-app", rstr.LabelDeclared)
	fred := d.someone(t, "fred", fredOid)

	page := func(start, count int, want ...string) {
		t.Helper()
		path := fmt.Sprintf("%s/Users?startIndex=%d&count=%d", scim.Base, start, count)
		code, got, _ := d.call(t, d.key, http.MethodGet, path, nil)
		x.Equal(http.StatusOK, code, "%v", got)
		x.EqualValues(start, got["startIndex"])
		x.EqualValues(len(want), got["itemsPerPage"])
		items := got["Resources"].([]any)
		x.Len(items, len(want))
		for i, id := range want {
			x.Equal(id, items[i].(map[string]any)["id"], "%s, item %d", path, i)
		}
		x.EqualValues(2, got["totalResults"])
	}
	page(2, 1, fred)
	page(1, 1, erin)
	page(3, 1)
	page(1, 2, erin, fred)
	page(3, 2)

	// The two machine labels are read with the page of accounts. Neither
	// a machine nor a person needs a separate personal read for the count.
	seen := 0
	d.recorded(t, &seen)
	page(1, 0)
	x.Equal(map[string]int{"IdentityService/List": 1}, d.recorded(t, &seen))
}

// TestAUserAnswersWithEveryAddress: the address a filter finds somebody
// by must itself be among the addresses the directory reads back (#849).
func TestAUserAnswersWithEveryAddress(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	id := d.someone(t, "erin", erinOid)
	ref := rstr.HolderRef_builder{Id: mustId(t, id)}.Build()
	at := scim.Base + "/Users"
	addresses := []string{"erin@contoso.example"}

	check := func(user map[string]any, want []string) {
		t.Helper()
		x.Equal(id, user["id"])
		emails := user["emails"].([]any)
		x.Len(emails, len(want))
		for i, address := range want {
			kind := "other"
			if i == 0 {
				kind = "work"
			}
			x.Equal(map[string]any{"type": kind, "value": address, "primary": i == 0}, emails[i])
		}
	}
	for i := 1; i <= 20; i++ {
		address := fmt.Sprintf("other%02d@contoso.example", i)
		_, err := d.s.Ungated.Email().Add(t.Context(), rstr.EmailAddRequest_builder{
			Holder: ref, Address: address,
		}.Build())
		x.NoError(err)
		addresses = append(addresses, address)
		if len(addresses) >= 20 {
			code, got, _ := d.call(t, d.key, http.MethodGet, at+"/"+id, nil)
			x.Equal(http.StatusOK, code, "%v", got)
			check(got, addresses)
		}
	}

	last := addresses[len(addresses)-1]
	for _, path := range []string{at, filter("emails.value", last)} {
		code, got, _ := d.call(t, d.key, http.MethodGet, path, nil)
		x.Equal(http.StatusOK, code, "%v", got)
		users := got["Resources"].([]any)
		x.Len(users, 1)
		check(users[0].(map[string]any), addresses)
	}

	// Move an address from the second page to the front. It is the one
	// primary now and should not appear again among the other addresses.
	code, got, _ := d.call(t, d.key, http.MethodPatch, at+"/"+id, patchOf(map[string]any{
		"op": "replace", "path": "emails.value", "value": last,
	}))
	x.Equal(http.StatusOK, code, "%v", got)
	check(got, append([]string{last}, addresses[:len(addresses)-1]...))
}

func TestAUserIsNotAnsweredWithHalfTheirAddresses(t *testing.T) {
	// Have roster give a page of one, then fail the next read.
	d := stand(t, grpc.ChainUnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if q, ok := req.(*rstr.EmailListRequest); ok {
			if q.GetAfter() != "" {
				return nil, unavailable()
			}
			q.SetSize(1)
		}
		return next(ctx, req)
	}))
	x := require.New(t)
	id := d.someone(t, "erin", erinOid)
	_, err := d.s.Ungated.Email().Add(t.Context(), rstr.EmailAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: mustId(t, id)}.Build(), Address: "other@contoso.example",
	}.Build())
	x.NoError(err)
	for _, path := range []string{scim.Base + "/Users/" + id, scim.Base + "/Users"} {
		code, got, _ := d.call(t, d.key, http.MethodGet, path, nil)
		x.Equal(http.StatusServiceUnavailable, code, "%v", got)
		x.NotContains(got, "emails")
		x.NotContains(got, "Resources")
	}
}

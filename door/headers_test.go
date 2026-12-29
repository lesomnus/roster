package door_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/door"
)

func TestDoorRejectsAmbiguousIdentityMappings(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields map[string]string
		domain string
	}{
		{"subject is stable", map[string]string{"x-auth-request-user": "alias"}, ""},
		{"subject cannot be an address", map[string]string{"X-Auth-Request-User": "verified_email"}, "office.example"},
		{"address cannot be an alias", map[string]string{"X-Auth-Request-Email": "alias"}, ""},
		{"same header twice", map[string]string{"X-Name": "alias", "x-name": "id"}, ""},
		{"cookie", map[string]string{"Cookie": "verified_email"}, "office.example"},
		{"set cookie", map[string]string{"set-cookie": "alias"}, ""},
		{"credential", map[string]string{"Authorization": "alias"}, ""},
		{"no email header", map[string]string{"X-Name": "alias"}, "office.example"},
		{"no domain", map[string]string{"X-Email": "verified_email"}, ""},
		{"domain pattern", map[string]string{"X-Email": "verified_email"}, "*.office.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			fields, err := door.ParseHeaders(tc.fields)
			x.NoError(err)
			var policy *door.EmailPolicy
			if tc.domain != "" {
				policy = &door.EmailPolicy{Domain: tc.domain}
			}
			c := door.Config{Keys: reading(t, func(*http.Request) (*http.Response, error) {
				t.Fatal("validation should not call roster")
				return nil, nil
			}), App: "door", Account: "https://account.example.com", Headers: fields, Email: policy}
			_, err = door.New(c)
			x.Error(err)
			c.Headers, c.Email = nil, nil
			restrictWiki(&c)
			c.Services[0].Headers, c.Services[0].Email = tc.fields, policy
			_, err = door.New(c)
			x.ErrorContains(err, "door: Services: wiki")
		})
	}
}

func TestDoorSnapshotsHeaderAndAddressSettings(t *testing.T) {
	p := &profileRoster{alias: "kim", addresses: []map[string]any{checkedAddress(workAddress)}}
	fields := map[string]door.Says{mailHeader: door.VerifiedEmail}
	policy := &door.EmailPolicy{Domain: "acme.example"}
	d := stand(t, nil, p.at(t), func(c *door.Config) {
		c.Headers, c.Email = fields, policy
	})
	fields[mailHeader] = door.Identifier
	fields[aliasHeader] = door.Alias
	policy.Domain = "elsewhere.example"
	w := answer(d, profileRequest("Bearer rt_kim"))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, workAddress, w.Header().Get(mailHeader))
	require.Empty(t, w.Header().Values(aliasHeader))
}

func TestDoorDoesNotForwardAProfilePastKeyExpiry(t *testing.T) {
	p := &profileRoster{alias: "kim", addresses: []map[string]any{checkedAddress(workAddress)}}
	d := stand(t, nil, p.at(t), publishProfile, func(c *door.Config) {
		c.Now = func() time.Time {
			if p.lists != 0 {
				return time.Date(2999, 1, 1, 0, 0, 0, 0, time.UTC)
			}
			return now
		}
	})
	w := answer(d, profileRequest("Bearer rt_kim"))
	require.Equal(t, 1, p.lists)
	noProfile(t, w, http.StatusUnauthorized)
}

package arrives

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/slug"
)

// Only a verified address can supply a new holder's alias. Profile
// initialization uses the connection's own claims independently of email.
func TestAnAddressNobodyCheckedNamesNobody(t *testing.T) {
	ctx := t.Context()

	// Somebody a directory signed in, with an address it carried and did not
	// check -- and then the same, checked.
	typed := Caller{
		Tenant: pdid.New(1), TenantAlias: "contoso", Provider: "example", Subject: "stranger-at-the-directory",
		Email: "ceo@contoso.example", Name: "A Stranger",
	}
	checked := typed
	checked.Verified = true

	t.Run("what they are called", func(t *testing.T) {
		x := require.New(t)
		enrolled := func(who Caller) string {
			r := &roster{}
			_, err := Enrolling()(ctx, r, who)
			x.NoError(err)
			x.Len(r.added, 1, "they were not enrolled, which is the policy's to decide and not the address's")

			return r.added[0].GetAlias()
		}

		got := enrolled(typed)
		x.NotEqual("ceo", got, "somebody was named by an address nobody checked")
		x.NoError(slug.Validate(got))
		x.Len(got, 7, "the name is not the one somebody with no address is given")

		x.Equal("ceo", enrolled(checked), "an address the provider checked no longer names them")
	})

	t.Run("an address is not a source of display data", func(t *testing.T) {
		for _, who := range []Caller{typed, checked} {
			r := &roster{}
			x := require.New(t)
			x.NoError(New(r, nil).Fill(ctx, pdid.New(2), who))
			x.Equal(who.Name, r.name)
			x.False(r.picture)
		}
	})
}

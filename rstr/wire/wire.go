// Package wire is the words a caller of roster writes on a request: two
// headers, and what a credential begins with.
//
// They are `rstr`'s, which says what each is and is where an app that links
// `rstr` reads them. They are defined here because importing `rstr` links every
// message roster has, and `bearer` is for an app that does not: a word it wrote
// again would be a second definition, and one that moved alone would be a header
// nobody reads. So this imports nothing.
package wire

const (
	// HeaderAt is `rstr.HeaderAt`.
	HeaderAt = "roster-at"

	// TenantMark is `rstr.TenantMark`.
	TenantMark = "@"

	// HeaderActing is `rstr.HeaderActing`.
	HeaderActing = "roster-as"

	// PrefixDeployment is `rstr.PrefixDeployment`.
	PrefixDeployment = "rk_"

	// PrefixTenant is `rstr.PrefixTenant`.
	PrefixTenant = "rt_"

	// PrefixDelegation is `rstr.PrefixDelegation`.
	PrefixDelegation = "rd_"
)

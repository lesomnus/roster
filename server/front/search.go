package front

import (
	"strings"
	"unicode"
)

// FoldForSearch gives Holder.Search and LDAP substrings the same character
// equivalence as strings.EqualFold. Each rune becomes the smallest member
// of its Unicode simple-fold cycle.
// Lowercasing alone leaves σ and ς distinct even though both match Σ.
func FoldForSearch(s string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, s)
}

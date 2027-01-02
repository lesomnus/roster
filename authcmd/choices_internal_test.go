package authcmd

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/signin"
)

// TestTheBrowserIsOneChoiceHoweverManyWaysAreIts: what there is to choose, of
// any ways an answer could have, and no address among the words.
func TestTheBrowserIsOneChoiceHoweverManyWaysAreIts(t *testing.T) {
	password := signin.Way{Kind: signin.Password, Here: true}
	corp := signin.Way{Kind: signin.Directory, Name: "corp", Issuer: "https://login.example.net/0f3c/v2.0"}
	github := signin.Way{Kind: signin.Directory, Name: "github", Issuer: "https://github.com"}
	page := signin.Way{Kind: signin.Browser}
	here := choice{"with a password, here", true}

	for name, c := range map[string]struct {
		ways []signin.Way
		want []choice
	}{
		"none":             {nil, nil},
		"here alone":       {[]signin.Way{password}, []choice{here}},
		"several here":     {[]signin.Way{password, password}, []choice{here, here}},
		"and the page":     {[]signin.Way{password, page}, []choice{here, {"in a browser, with a security key or any other way", false}}},
		"and directories":  {[]signin.Way{password, corp, github}, []choice{here, {"in a browser: corp, github", false}}},
		"and all of them":  {[]signin.Way{password, corp, github, page}, []choice{here, {"in a browser: corp, github, a security key or any other way", false}}},
		"a browser first":  {[]signin.Way{corp, password, page}, []choice{{"in a browser: corp, a security key or any other way", false}, here}},
		"between the two":  {[]signin.Way{password, corp, password, page}, []choice{here, {"in a browser: corp, a security key or any other way", false}, here}},
		"a name to clean":  {[]signin.Way{password, {Kind: signin.Directory, Name: "co\x1b[2Jrp\u202e\r\n"}}, []choice{here, {"in a browser: co[2Jrp", false}}},
		"no name":          {[]signin.Way{password, {Kind: signin.Directory, Issuer: corp.Issuer}, page}, []choice{here, {"in a browser: (no name), a security key or any other way", false}}},
		"none after clean": {[]signin.Way{password, {Kind: signin.Directory, Name: "\u200b"}}, []choice{here, {"in a browser: (no name)", false}}},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, c.want, choices(c.ways))
		})
	}
}

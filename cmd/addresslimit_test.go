package cmd_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/cmd"
)

// TestAFrontDoorsAddressLimitIsSaidWhole: `limit.address` under `login:` or
// `account:` is unset, or says where the address is and both of its numbers.
// A burst and a pace with nowhere to read the address count nothing, and a
// number left out is not one this file picks; each is refused at start,
// naming the key.
func TestAFrontDoorsAddressLimitIsSaidWhole(t *testing.T) {
	x := require.New(t)

	whole := cmd.AddressLimit{From: "CF-Connecting-IP", Burst: 20, Every: 3 * time.Second}
	x.NoError(cmd.LoginConfig{}.Meant())
	x.NoError(cmd.LoginConfig{Limit: cmd.DoorLimit{Address: whole}}.Meant())
	x.NoError(cmd.AccountConfig{Limit: cmd.DoorLimit{Address: cmd.AddressLimit{From: "peer", Burst: 1, Every: time.Minute}}}.Meant())

	for _, c := range []struct {
		v   cmd.AddressLimit
		key string
	}{
		{cmd.AddressLimit{Burst: 20, Every: 3 * time.Second}, "limit.address.from"},
		{cmd.AddressLimit{From: "CF Connecting IP", Burst: 20, Every: 3 * time.Second}, "limit.address.from"},
		{cmd.AddressLimit{From: "CF-Connecting-IP", Every: 3 * time.Second}, "limit.address.burst"},
		{cmd.AddressLimit{From: "CF-Connecting-IP", Burst: 20}, "limit.address.every"},
		{cmd.AddressLimit{From: "CF-Connecting-IP", Burst: 20, Every: -time.Second}, "limit.address.every"},
	} {
		err := cmd.LoginConfig{Limit: cmd.DoorLimit{Address: c.v}}.Meant()
		x.ErrorContains(err, "login."+c.key, "%+v", c.v)
		err = cmd.AccountConfig{Limit: cmd.DoorLimit{Address: c.v}}.Meant()
		x.ErrorContains(err, "account."+c.key, "%+v", c.v)
	}
}

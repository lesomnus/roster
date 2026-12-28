package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The read's version must be usable as-is in the next write. Read both
// sides even when a suspension takes precedence over the window.
func TestHolderWindowAndSchedule(t *testing.T) {
	x := require.New(t)
	c, _ := initialised(t)
	run := func(args ...string) string {
		t.Helper()
		root := Cmd(&c)
		var out bytes.Buffer
		root.Writer, root.ErrWriter = &out, io.Discard
		x.NoError(root.Run(t.Context(), args), "%v", args)
		return out.String()
	}
	run("tenant", "add", "@acme")
	run("holder", "add", "@acme/alice")

	window := func(ref string, prefix ...string) map[string]any {
		t.Helper()
		var v map[string]any
		x.NoError(json.Unmarshal([]byte(run(append(prefix, "holder", "window", ref)...)), &v))
		for _, key := range []string{"id", "state", "date_updated", "date_started", "date_expired", "date_disabled"} {
			x.Contains(v, key)
		}
		return v
	}
	v := window("@acme/alice")
	x.Equal("active", v["state"])
	x.Nil(v["date_started"])
	x.Nil(v["date_expired"])
	x.Nil(v["date_disabled"])

	// Use the UUID and version from that same read.
	id := v["id"].(string)
	nextYear := time.Now().UTC().Year() + 1
	request := fmt.Sprintf(`{"date_updated":%q,"date_started":"%d-01-01T09:00:00+09:00","date_expired":"%d-07-01T00:00:00.123456Z"}`,
		v["date_updated"], nextYear, nextYear)
	run("holder", "schedule", id, request)
	v = window(id)
	x.Equal("scheduled", v["state"])
	x.Equal(fmt.Sprintf("%d-01-01T00:00:00Z", nextYear), v["date_started"])
	x.Equal(fmt.Sprintf("%d-07-01T00:00:00.123456Z", nextYear), v["date_expired"])

	run("holder", "schedule", id, fmt.Sprintf(`{"date_updated":%q,"date_expired":"2000-01-01T00:00:00Z"}`, v["date_updated"]))
	v = window(id)
	x.Equal("expired", v["state"])
	x.Nil(v["date_started"])

	run("holder", "disable", id)
	v = window(id)
	x.Equal("disabled", v["state"])
	x.NotNil(v["date_expired"])
	x.NotNil(v["date_disabled"])
	run("holder", "schedule", id, fmt.Sprintf(`{"date_updated":%q,"clear":true}`, v["date_updated"]))
	cleared := window(id)
	x.Equal("disabled", cleared["state"])
	x.Equal(v["date_disabled"], cleared["date_disabled"])
	x.Nil(cleared["date_started"])
	x.Nil(cleared["date_expired"])

	// An operator can limit a second holder on the control plane too.
	run("control", "holder", "add", "@owner/temporary")
	op := window("@owner/temporary", "control")
	x.Equal("active", op["state"])
	run("control", "holder", "schedule", "@owner/temporary",
		fmt.Sprintf(`{"date_updated":%q,"date_expired":"2000-01-01T00:00:00Z"}`, op["date_updated"]))
	x.Equal("expired", window("@owner/temporary", "control")["state"])
}

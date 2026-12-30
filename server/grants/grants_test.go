package grants

import (
	"strings"
	"testing"
)

func TestValidClientID(t *testing.T) {
	for _, id := range []string{"calendar", "https://client.example/a?display=A&B", "팀 앱", strings.Repeat("x", 255)} {
		if !ValidClientID(id) {
			t.Errorf("refused client ID %q", id)
		}
	}
	for _, id := range []string{
		"", " ", " app", "app\u00a0", "a\x00b", "app\nclient", "ab\x7f", "ab\xff",
		strings.Repeat("x", 256), strings.Repeat("é", 128),
	} {
		if ValidClientID(id) {
			t.Errorf("accepted client ID %q", id)
		}
	}
}

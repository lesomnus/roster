package rstr_test

import (
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/rstr"
)

func TestHolderPeriodBoundaries(t *testing.T) {
	start := time.Date(2027, 1, 1, 9, 0, 0, 123000, time.FixedZone("KST", 9*3600))
	end := start.UTC().Add(time.Hour)
	h := rstr.Holder_builder{DateStarted: timestamppb.New(start), DateExpired: timestamppb.New(end)}.Build()
	for _, test := range []struct {
		at    time.Time
		state string
	}{
		{start.Add(-time.Nanosecond), "scheduled"},
		{start, "active"},
		{end.Add(-time.Nanosecond), "active"},
		{end, "expired"},
		{end.Add(time.Nanosecond), "expired"},
	} {
		if h.InWindow(test.at) != (test.state == "active") || h.AccessState(test.at) != test.state {
			t.Errorf("at %v got %s, want %s", test.at, h.AccessState(test.at), test.state)
		}
	}
	h.SetDateDisabled(timestamppb.New(start))
	if !h.InWindow(start) || h.AccessState(start) != "disabled" || h.AccessState(end) != "disabled" {
		t.Fatal("a suspension must be independent of either bound")
	}
	if !(&rstr.Holder{}).InWindow(end) {
		t.Fatal("old accounts without dates must remain active")
	}
}

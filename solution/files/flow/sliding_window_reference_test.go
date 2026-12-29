package flow

import (
	"testing"
	"time"
)

// TestReferenceBacklogOrder verifies that a backlog of arrivals that arrive
// out of order is emitted in event-time order and that every element is
// emitted exactly once per window it belongs to.
func TestReferenceBacklogOrder(t *testing.T) {
	base := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	elements := []vElement{
		{"c", base.Add(30 * time.Millisecond).UnixMilli()},
		{"a", base.Add(10 * time.Millisecond).UnixMilli()},
		{"d", base.Add(40 * time.Millisecond).UnixMilli()},
		{"b", base.Add(20 * time.Millisecond).UnixMilli()},
	}
	got := vDrive(t, elements, 100*time.Millisecond, 50*time.Millisecond, 1)
	if len(got) != 1 {
		t.Fatalf("expected one window, got %d", len(got))
	}
	vEqual(t, [][]string{{"a", "b", "c", "d"}}, [][]string{vValues(got[0])})
}

// TestReferenceLateArrivalIsPlacedCorrectly checks that an arrival whose event
// time is older than the newest element already in the backlog is merged at
// the right position instead of being appended.
func TestReferenceLateArrivalIsPlacedCorrectly(t *testing.T) {
	base := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	elements := []vElement{
		{"a", base.Add(10 * time.Millisecond).UnixMilli()},
		{"c", base.Add(30 * time.Millisecond).UnixMilli()},
		{"b", base.Add(20 * time.Millisecond).UnixMilli()},
	}
	got := vDrive(t, elements, 100*time.Millisecond, 50*time.Millisecond, 1)
	vEqual(t, [][]string{{"a", "b", "c"}}, [][]string{vValues(got[0])})
}

// TestReferenceRepeatedDispatchIsStable verifies that dispatching the same
// window several times does not change the emitted contents.
func TestReferenceRepeatedDispatchIsStable(t *testing.T) {
	base := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	elements := []vElement{
		{"a", base.Add(10 * time.Millisecond).UnixMilli()},
		{"b", base.Add(20 * time.Millisecond).UnixMilli()},
	}
	first := vDrive(t, elements, 100*time.Millisecond, 50*time.Millisecond, 1)
	second := vDrive(t, elements, 100*time.Millisecond, 50*time.Millisecond, 2)
	vEqual(t, [][]string{vValues(first[0])}, [][]string{vValues(second[0])})
}

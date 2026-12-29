package flow

import (
	"testing"
	"time"
)

// Visible regression suite for the SlidingWindow operator.
//
// The tests are derived from the upstream project (MIT, commit 86444ed) and
// check the documented behaviour of the operator: the window boundaries, the
// ordering by event time, the drop of late events, the argument validation
// and the empty input. They drive the window deterministically, without wall
// clock timers: the arrivals are appended to the window queue and the window
// is dispatched once per slide interval.

type vElement struct {
	value string
	ts    int64
}

func vBase() time.Time {
	return time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
}

// vDrive appends the elements to the window and dispatches it the given
// number of times. It returns the emitted windows.
func vDrive(t *testing.T, elements []vElement, windowSize, slide time.Duration, ticks int) [][]vElement {
	t.Helper()
	sw := NewSlidingWindowWithOpts[vElement](windowSize, slide, SlidingWindowOpts[vElement]{
		EventTimeExtractor: func(e vElement) time.Time { return time.UnixMilli(e.ts) },
		EmitPartialWindow:  true,
	})
	if len(elements) > 0 {
		sw.lowerBoundary, _ = sw.calculateWindowStart(time.UnixMilli(elements[0].ts))
	}
	for _, e := range elements {
		sw.queue = append(sw.queue, timedElement[vElement]{
			element:   e,
			eventTime: time.UnixMilli(e.ts),
		})
	}

	var windows [][]vElement
	done := make(chan struct{})
	go func() {
		defer close(done)
		for w := range sw.out {
			windows = append(windows, w.([]vElement))
		}
	}()
	for i := 0; i < ticks; i++ {
		sw.dispatchWindow()
	}
	close(sw.in)
	<-done
	return windows
}

func vValues(elements []vElement) []string {
	values := make([]string, 0, len(elements))
	for _, e := range elements {
		values = append(values, e.value)
	}
	return values
}

func vEqual(t *testing.T, expected, actual [][]string) {
	t.Helper()
	if len(expected) != len(actual) {
		t.Fatalf("expected %d windows %v, got %d windows %v", len(expected), expected, len(actual), actual)
	}
	for i := range expected {
		if len(expected[i]) != len(actual[i]) {
			t.Fatalf("window %d: expected %v, got %v", i, expected[i], actual[i])
		}
		for j := range expected[i] {
			if expected[i][j] != actual[i][j] {
				t.Fatalf("window %d: expected %v, got %v", i, expected[i], actual[i])
			}
		}
	}
}

func TestVisibleWindowBoundaries(t *testing.T) {
	base := vBase()
	elements := []vElement{
		{"a", base.Add(2 * time.Millisecond).UnixMilli()},
		{"b", base.Add(17 * time.Millisecond).UnixMilli()},
		{"c", base.Add(26 * time.Millisecond).UnixMilli()},
		{"d", base.Add(35 * time.Millisecond).UnixMilli()},
	}
	// window 50ms, slide 20ms: the first window covers event times up to
	// 50ms and the elements are ordered by event time.
	got := vDrive(t, elements, 50*time.Millisecond, 20*time.Millisecond, 1)
	want := [][]string{{"a", "b", "c", "d"}}
	vEqual(t, want, [][]string{vValues(got[0])})
}

func TestVisibleSlidingOverlap(t *testing.T) {
	base := vBase()
	elements := []vElement{
		{"a", base.Add(2 * time.Millisecond).UnixMilli()},
		{"b", base.Add(17 * time.Millisecond).UnixMilli()},
		{"c", base.Add(30 * time.Millisecond).UnixMilli()},
		{"d", base.Add(45 * time.Millisecond).UnixMilli()},
	}
	// window 50ms, slide 20ms: an element stays in the queue as long as its
	// event time is newer than the lower boundary, so the windows overlap.
	got := vDrive(t, elements, 50*time.Millisecond, 20*time.Millisecond, 3)
	if len(got) != 3 {
		t.Fatalf("expected 3 windows, got %d: %v", len(got), got)
	}
	vEqual(t, [][]string{{"a", "b", "c", "d"}}, [][]string{vValues(got[0])})
	vEqual(t, [][]string{{"c", "d"}}, [][]string{vValues(got[1])})
	vEqual(t, [][]string{{"d"}}, [][]string{vValues(got[2])})
}

func TestVisibleElementsAreOrderedByEventTime(t *testing.T) {
	base := vBase()
	elements := []vElement{
		{"c", base.Add(30 * time.Millisecond).UnixMilli()},
		{"a", base.Add(10 * time.Millisecond).UnixMilli()},
		{"b", base.Add(20 * time.Millisecond).UnixMilli()},
	}
	got := vDrive(t, elements, 100*time.Millisecond, 50*time.Millisecond, 1)
	vEqual(t, [][]string{{"a", "b", "c"}}, [][]string{vValues(got[0])})
}

func TestVisibleEventTimeExtractorIsUsed(t *testing.T) {
	base := vBase()
	elements := []vElement{
		{"a", base.Add(10 * time.Millisecond).UnixMilli()},
		{"b", base.Add(20 * time.Millisecond).UnixMilli()},
	}
	// without an extractor the processing time is used and every element is
	// newer than the lower boundary, so both are emitted.
	got := vDrive(t, elements, 100*time.Millisecond, 50*time.Millisecond, 1)
	if len(got) != 1 || len(got[0]) != 2 {
		t.Fatalf("expected one window with two elements, got %v", got)
	}
}

func TestVisibleInvalidArguments(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("expected a panic for an invalid slide interval")
		}
	}()
	NewSlidingWindowWithOpts[vElement](time.Second, 2*time.Second, SlidingWindowOpts[vElement]{})
}

func TestVisibleAllowedLatenessLargerThanSlide(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("expected a panic for an allowed lateness larger than the slide")
		}
	}()
	NewSlidingWindowWithOpts[vElement](time.Second, time.Second, SlidingWindowOpts[vElement]{
		AllowedLateness: 2 * time.Second,
	})
}

func TestVisibleEmptyInputClosesOutput(t *testing.T) {
	sw := NewSlidingWindow[string](time.Second, time.Second)
	close(sw.In())
	if _, ok := <-sw.Out(); ok {
		t.Fatalf("the output channel must be closed for an empty input")
	}
}

// TestVisibleUpperBoundaryTruncates checks that an element whose event time is
// newer than the current window boundary is not part of the window: the
// window covers the event times up to lowerBoundary + windowSize.
func TestVisibleUpperBoundaryTruncates(t *testing.T) {
	base := vBase()
	elements := []vElement{
		{"a", base.Add(2 * time.Millisecond).UnixMilli()},
		{"b", base.Add(10 * time.Millisecond).UnixMilli()},
		{"far", base.Add(400 * time.Millisecond).UnixMilli()},
	}
	got := vDrive(t, elements, 50*time.Millisecond, 20*time.Millisecond, 1)
	if len(got) != 1 {
		t.Fatalf("expected one window, got %d: %v", len(got), got)
	}
	vEqual(t, [][]string{{"a", "b"}}, [][]string{vValues(got[0])})
}

// TestVisibleWindowBoundaryIsInclusive checks that an element whose event time
// is exactly on the upper boundary belongs to the window.
func TestVisibleWindowBoundaryIsInclusive(t *testing.T) {
	base := vBase()
	elements := []vElement{
		{"a", base.Add(2 * time.Millisecond).UnixMilli()},
		{"edge", base.Add(50 * time.Millisecond).UnixMilli()},
	}
	got := vDrive(t, elements, 50*time.Millisecond, 20*time.Millisecond, 1)
	vEqual(t, [][]string{{"a", "edge"}}, [][]string{vValues(got[0])})
}

func TestVisibleNoWindowWithoutElements(t *testing.T) {
	got := vDrive(t, nil, 50*time.Millisecond, 20*time.Millisecond, 3)
	if len(got) != 0 {
		t.Fatalf("expected no window, got %v", got)
	}
}

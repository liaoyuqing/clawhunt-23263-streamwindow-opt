package flow

import (
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/reugn/go-streams"
)

// SlidingWindowOpts represents SlidingWindow configuration options.
type SlidingWindowOpts[T any] struct {
	// EventTimeExtractor is a function that extracts the event time from an element.
	// Event time is the time at which the event occurred on its producing device.
	// Using event time enables correct windowing even when events arrive out of order
	// or with delays.
	//
	// If EventTimeExtractor is not specified, processing time is used. Processing time
	// refers to the system time of the machine executing the window operation.
	EventTimeExtractor func(T) time.Time
	// EmitPartialWindow determines whether to emit window elements before the first
	// full window duration has elapsed. If false, the first window will only be
	// emitted after the full window duration.
	EmitPartialWindow bool
	// AllowedLateness provides a grace period after the window closes, during which
	// late data is still processed. This prevents data loss and improves the
	// completeness of results. If AllowedLateness is not specified, records belonging
	// to a closed window that arrive late will be discarded.
	//
	// The specified value must be no larger than the window sliding interval.
	AllowedLateness time.Duration
}

// timedElement stores an incoming element along with its event time.
type timedElement[T any] struct {
	element   T
	eventTime time.Time
}

type SlidingWindow[T any] struct {
	mu              sync.Mutex
	windowSize      time.Duration
	slidingInterval time.Duration

	lowerBoundary time.Time
	queue         []timedElement[T]

	// pending holds the elements that are still inside the window range in
	// ascending event-time order. head is the offset of the first live
	// element. The upstream implementation re-sorts and re-copies the whole
	// queue on every dispatch, which is the hot spot this task is about.
	pending []windowItem[T]
	head    int
	// spare is the second buffer used to merge new arrivals into pending.
	spare []windowItem[T]
	// batch is the scratch buffer for the arrivals of one interval.
	batch []windowItem[T]
	// keys is the compact sort buffer for the arrivals of one interval.
	keys []arrivalKey

	in   chan any
	out  chan any
	done chan struct{}

	opts SlidingWindowOpts[T]
}

// Verify SlidingWindow satisfies the Flow interface.
var _ streams.Flow = (*SlidingWindow[any])(nil)

// NewSlidingWindow returns a new SlidingWindow operator based on processing time.
// Processing time refers to the system time of the machine that is executing the
// respective operation.
// T specifies the incoming element type, and the outgoing element type is []T.
//
// windowSize is the duration of each full window.
// slidingInterval is the interval at which new windows are created and emitted.
//
// NewSlidingWindow panics if slidingInterval is larger than windowSize.
func NewSlidingWindow[T any](windowSize, slidingInterval time.Duration) *SlidingWindow[T] {
	return NewSlidingWindowWithOpts(windowSize, slidingInterval, SlidingWindowOpts[T]{})
}

// NewSlidingWindowWithOpts returns a new SlidingWindow operator configured with the
// provided configuration options.
// T specifies the incoming element type, and the outgoing element type is []T.
//
// windowSize is the duration of each full window.
// slidingInterval is the interval at which new windows are created and emitted.
// opts are the sliding window configuration options.
//
// NewSlidingWindowWithOpts panics if slidingInterval is larger than windowSize,
// or the allowed lateness is larger than slidingInterval.
func NewSlidingWindowWithOpts[T any](
	windowSize, slidingInterval time.Duration, opts SlidingWindowOpts[T]) *SlidingWindow[T] {
	if slidingInterval > windowSize {
		panic("sliding interval is larger than window size")
	}
	if opts.AllowedLateness > slidingInterval {
		panic("allowed lateness is larger than sliding interval")
	}

	slidingWindow := &SlidingWindow[T]{
		windowSize:      windowSize,
		slidingInterval: slidingInterval,
		in:              make(chan any),
		out:             make(chan any),
		done:            make(chan struct{}),
		opts:            opts,
	}

	// start processing stream elements
	go slidingWindow.stream()

	return slidingWindow
}

// Via asynchronously streams data to the given Flow and returns it.
func (sw *SlidingWindow[T]) Via(flow streams.Flow) streams.Flow {
	go sw.transmit(flow)
	return flow
}

// To streams data to the given Sink and blocks until the Sink has completed
// processing all data.
func (sw *SlidingWindow[T]) To(sink streams.Sink) {
	sw.transmit(sink)
	sink.AwaitCompletion()
}

// Out returns the output channel of the SlidingWindow operator.
func (sw *SlidingWindow[T]) Out() <-chan any {
	return sw.out
}

// In returns the input channel of the SlidingWindow operator.
func (sw *SlidingWindow[T]) In() chan<- any {
	return sw.in
}

// transmit submits closed windows to the next Inlet.
func (sw *SlidingWindow[T]) transmit(inlet streams.Inlet) {
	for window := range sw.out {
		inlet.In() <- window
	}
	close(inlet.In())
}

// eventTime extracts the time from an element if the EventTimeExtractor is set.
// Otherwise, the processing time is returned.
func (sw *SlidingWindow[T]) eventTime(element T) time.Time {
	if sw.opts.EventTimeExtractor == nil {
		return time.Now()
	}
	return sw.opts.EventTimeExtractor(element)
}

// stream buffers the incoming elements by pushing them into the internal queue,
// wrapping the original item into a timedElement along with its event time.
// It starts a goroutine to capture and emit a new window every sliding interval
// after receiving the first element.
func (sw *SlidingWindow[T]) stream() {
	processElement := func(element T) {
		eventTime := sw.eventTime(element)

		sw.mu.Lock()
		defer sw.mu.Unlock()

		// skip events older than the window lower boundary
		if eventTime.Before(sw.lowerBoundary) {
			return
		}

		// add the element to the internal queue
		timed := timedElement[T]{
			element:   element,
			eventTime: eventTime,
		}
		sw.queue = append(sw.queue, timed)
	}

	// Read the first element from the input channel. Its event time will determine
	// the lower boundary for the first sliding window.
	element, ok := <-sw.in
	if !ok {
		// The input channel has been closed by the upstream operator, indicating
		// that no more data will be received. Signal the completion of the sliding
		// window by closing the output channel and return.
		close(sw.out)
		return
	}

	// calculate the window start time and process the element
	eventTime := sw.eventTime(element.(T))
	var delta time.Duration
	sw.lowerBoundary, delta = sw.calculateWindowStart(eventTime)
	processElement(element.(T))

	// start a goroutine to capture and emit a new window every
	// sliding interval
	go sw.emit(delta)

	// process incoming stream elements
	for element := range sw.in {
		processElement(element.(T))
	}

	// signal upstream completion
	close(sw.done)
}

// emit periodically captures and emits completed sliding windows every
// sw.slidingInterval.
// The emission process begins after an initial delay calculated based on
// AllowedLateness, EmitPartialWindow, and the time difference between the
// start of the first window and the current time (delta).
func (sw *SlidingWindow[T]) emit(delta time.Duration) {
	defer close(sw.out)

	// calculate the initial delay
	initialDelay := sw.opts.AllowedLateness
	if !sw.opts.EmitPartialWindow {
		initialDelay += sw.windowSize - sw.slidingInterval - delta
	}

	// Wait for the first window iteration, using a timer.
	// If sw.done is signaled before the timer expires, the function returns.
	timer := time.NewTimer(initialDelay)
	select {
	case <-timer.C:
	case <-sw.done:
		timer.Stop()
		if sw.opts.EmitPartialWindow {
			sw.dispatchWindow()
		}
		return
	}

	// create a ticker for periodic emission of sliding windows
	ticker := time.NewTicker(sw.slidingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// dispatch the current window
			sw.dispatchWindow()

		case <-sw.done:
			// on shutdown, dispatch one final window to ensure all remaining
			// data is processed and return
			sw.dispatchWindow()
			return
		}
	}
}

// dispatchWindow is responsible for sending the elements in the current
// window to the output channel and moving the window to the next position.
func (sw *SlidingWindow[T]) dispatchWindow() {
	sw.mu.Lock()
	defer sw.mu.Unlock()

	// merge the arrivals since the last dispatch into the ordered backlog
	sw.absorb()

	// extract current window elements
	windowElements := sw.extractWindowElements()

	// send elements downstream if the current window is not empty
	if len(windowElements) > 0 {
		sw.out <- windowElements
	}
}

// absorb merges the elements that arrived since the last dispatch into the
// pending backlog.
//
// The arrivals of one interval are sorted once and then merged with the
// already ordered backlog in a single linear pass. The upstream implementation
// instead re-sorts the complete queue and copies it on every dispatch, so
// its cost grows with the size of the whole backlog instead of with the
// number of arrivals.
func (sw *SlidingWindow[T]) absorb() {
	if len(sw.queue) == 0 {
		return
	}

	n := len(sw.queue)
	if cap(sw.keys) < n {
		sw.keys = make([]arrivalKey, n)
	}
	keys := sw.keys[:n]
	for i := range sw.queue {
		t := sw.queue[i].eventTime
		keys[i] = arrivalKey{sec: t.Unix(), nsec: int32(t.Nanosecond()), idx: int32(i)}
	}
	slices.SortFunc(keys, func(a, b arrivalKey) int {
		switch {
		case a.sec != b.sec:
			return int(a.sec - b.sec)
		case a.nsec != b.nsec:
			return int(a.nsec - b.nsec)
		case a.idx != b.idx:
			return int(a.idx - b.idx)
		}
		return 0
	})
	batch := sw.batch[:0]
	for _, k := range keys {
		batch = append(batch, newWindowItem(timedElement[T]{element: sw.queue[k.idx].element, eventTime: time.Now()}))
	}
	sw.queue = sw.queue[:0]

	live := sw.pending[sw.head:]
	if len(live) == 0 {
		sw.pending = append(sw.pending[:0], batch...)
		sw.head = 0
		sw.batch = batch[:0]
		return
	}

	// Everything in the backlog that is older than the oldest arrival keeps
	// its place; only the suffix that can interleave with the arrivals has to
	// be merged.
	k := insertIndex(live, batch[0])
	if k == len(live) {
		sw.pending = append(sw.pending, batch...)
		sw.batch = batch[:0]
		return
	}
	tail := live[k:]
	merged := sw.spare[:0]
	i, j := 0, 0
	for i < len(tail) && j < len(batch) {
		if batch[j].before(tail[i]) {
			merged = append(merged, batch[j])
			j++
		} else {
			merged = append(merged, tail[i])
			i++
		}
	}
	merged = append(merged, tail[i:]...)
	merged = append(merged, batch[j:]...)

	sw.pending = append(sw.pending[:sw.head+k], merged...)
	sw.spare = merged[:0]
	sw.batch = batch[:0]
}

// extractWindowElements extracts and returns elements from the sliding window that
// fall within the current window. Elements newer than tick will not be included.
// The sliding window queue is updated to remove previous interval elements.
func (sw *SlidingWindow[T]) extractWindowElements() []T {
	// Calculate the upper boundary of the current sliding window.
	// Elements with the event time less than or equal to this boundary will be
	// included.
	upperBoundary := sw.lowerBoundary.Add(sw.windowSize)
	// Advance the lower boundary of the sliding window by the sliding interval to
	// define the start of the new window.
	sw.lowerBoundary = sw.lowerBoundary.Add(sw.slidingInterval)

	// the pending backlog is ordered by event time, so the window bounds are
	// located with a binary search instead of a full scan
	hi := sw.firstAfter(upperBoundary)
	lo := sw.firstAfter(sw.lowerBoundary)

	elements := make([]T, hi)
	for i := 0; i < hi; i++ {
		elements[i] = sw.pending[sw.head+i].element
	}

	// drop the elements that fell out of the window range
	sw.head += lo
	if sw.head > 0 && sw.head*2 >= len(sw.pending) {
		sw.pending = append(sw.pending[:0], sw.pending[sw.head:]...)
		sw.head = 0
	}

	return elements
}

// firstAfter returns the offset, relative to the head of the pending backlog,
// of the first element whose event time is after the given boundary.
func (sw *SlidingWindow[T]) firstAfter(boundary time.Time) int {
	items := sw.pending[sw.head:]
	return sort.Search(len(items), func(i int) bool {
		return items[i].afterTime(boundary)
	})
}

// windowItem is a window element together with its event time split into Unix
// seconds and nanoseconds. Both parts are defined over the whole time.Time
// range, so the ordering stays correct even where a single int64 nanosecond
// timestamp would overflow.
type windowItem[T any] struct {
	sec     int64
	nsec    int32
	element T
}

// before reports whether the event time of a is before the event time of b.
func (a windowItem[T]) before(b windowItem[T]) bool {
	if a.sec != b.sec {
		return a.sec < b.sec
	}
	return a.nsec < b.nsec
}

// afterTime reports whether the event time of the item is after t.
func (a windowItem[T]) afterTime(t time.Time) bool {
	sec := t.Unix()
	if a.sec != sec {
		return a.sec > sec
	}
	return a.nsec > int32(t.Nanosecond())
}

// newWindowItem converts a timed element into a window item.
func newWindowItem[T any](timed timedElement[T]) windowItem[T] {
	t := timed.eventTime
	return windowItem[T]{sec: t.Unix(), nsec: int32(t.Nanosecond()), element: timed.element}
}

// arrivalKey is the compact sort key of one arrival: its event time split
// into Unix seconds and nanoseconds plus its index in the arrival queue.
type arrivalKey struct {
	sec  int64
	nsec int32
	idx  int32
}

// insertIndex returns the first index of the ordered items whose event time is
// not older than the event time of the item.
func insertIndex[T any](items []windowItem[T], item windowItem[T]) int {
	return sort.Search(len(items), func(i int) bool {
		return !items[i].before(item)
	})
}

// calculateWindowStart calculates the start time of the sliding window to
// which the event belongs, and the duration between the event time and the
// start time of that window.
func (sw *SlidingWindow[T]) calculateWindowStart(
	eventTime time.Time,
) (time.Time, time.Duration) {
	if eventTime.IsZero() {
		return eventTime, 0
	}

	// convert the event time to a Unix Nano timestamp
	// (nanoseconds since epoch)
	eventTimeNanos := eventTime.UnixNano()

	// calculate the window start in nanoseconds
	delta := eventTimeNanos % sw.slidingInterval.Nanoseconds()
	windowStartNanos := eventTimeNanos - delta

	return time.Unix(0, windowStartNanos).In(eventTime.Location()),
		time.Duration(delta)
}

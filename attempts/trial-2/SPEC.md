# SlidingWindow semantics — specification

This task is derived from the upstream `github.com/reugn/go-streams` SlidingWindow operator
(MIT, commit 86444ed — see LICENSE and RIGHTS.md). The workspace contains a trimmed copy:
`streams.go`, `flow/sliding_window.go`, plus the fixed benchmark harness.

## API (must be preserved)

`type SlidingWindow[T any] struct{ ... }` with:

- `func NewSlidingWindow[T any](windowSize, slidingInterval time.Duration) *SlidingWindow[T]`
- `func NewSlidingWindowWithOpts[T any](windowSize, slidingInterval time.Duration, opts SlidingWindowOpts[T]) *SlidingWindow[T]`
- Methods required by the `streams.Flow` interface: `In() chan<- any`, `Out() <-chan any`, `Via(streams.Flow) streams.Flow`, `To(streams.Sink)`
- `type SlidingWindowOpts[T any] struct { EventTimeExtractor func(T) time.Time; EmitPartialWindow bool; AllowedLateness time.Duration }`
- The internal types/fields `type timedElement[T any] struct { element T; eventTime time.Time }` and the fields `queue []timedElement[T]` and `lowerBoundary time.Time` must keep their names and types: the fixed benchmark harness sets them directly (white-box, same package).

## Behavior

1. On the first element read from `in`, the lower boundary is `floor(eventTime / slidingInterval) * slidingInterval`
   in the event-time clock: `calculateWindowStart(eventTime)` returns that boundary and the remainder `delta`.
   Elements whose event time is before the current lower boundary are discarded as late (not counted).
2. Every tick of `slidingInterval`, `dispatchWindow` takes the elements whose eventTime is `<= lowerBoundary + windowSize`
   (i.e. NOT after the current upper boundary), emits them as `[]T` in event-time order (non-decreasing; ties keep
   queue order — the queue is stably sorted by eventTime only: use a stable sort when equal timestamps exist),
   then advances `lowerBoundary += slidingInterval`.
3. Elements with eventTime `> new lowerBoundary` remain in the queue (sliding windows overlap). Elements at or
   before the new lower boundary are dropped. The queue is sorted by eventTime as a side effect of dispatch.
4. `EmitPartialWindow` / `AllowedLateness` handling follows the upstream implementation in 
   `flow/sliding_window.go` (unchanged); only the performance path is in scope.
5. Empty input closes the output channel with no windows (as in upstream).
6. The fixed harness `flow/windowbench_test.go` drives the window deterministically: it builds `sw.queue` and sets
   `sw.lowerBoundary` from the first event, calls `dispatchWindow()` once per slide for `WBSpan / WBSlide` ticks,
   and compares the digest (sha256 over the emitted `[]WBEvent` stream, length-prefixed). It never uses timers.
7. The digest of the baseline (correct) implementation is the ground truth. Any candidate that produces a different
   digest fails the Blocking Criteria regardless of speed.
8. Event times are arbitrary `time.Time` values over the whole representable range; ordering is the `time.Time`
   ordering. Do not assume that an event time fits into a single int64 Unix nanosecond timestamp: the digest
   workload also covers the range around the UnixNano overflow (year 2262) and compares the window contents there
   with the baseline.

## Window math example

`windowSize=30s, slide=5s`; an event at ts=12.3s is in windows ending at 30s..? It is emitted in every tick whose
`lowerBoundary+windowSize >= 12.3s` and it has not been dropped when `lowerBoundary` passes it: the tick from
lowerBoundary=0 covers (., 30s]; the tick from 5s covers (5s, 35s], ... — see `extractWindowElements` in baseline.

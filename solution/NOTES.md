# Reference solution

## The hot spot

The upstream implementation of `flow/sliding_window.go` keeps every buffered
event in the field `queue` and, on **every** dispatch, it

1. sorts the complete queue again (`sort.Slice` over all buffered events),
2. copies the events that belong to the window into a new slice, and
3. copies the remaining events into a new queue slice.

With a growing backlog the cost per tick is therefore `O(n log n)` in the
number of buffered events, although only the events of the current tick are
new. The benchmark shows this clearly: the baseline spends about 85% of its
dispatch time in `sort.Slice` and `runtime.memmove`.

## The fix

The reference keeps the backlog **ordered** between the dispatches:

- `pending []windowItem[T]` holds the events that are still inside the window
  range, ordered by event time. `windowItem` stores the event time in
  nanoseconds, so the comparisons and the binary searches are plain integer
  operations.
- `head int` is the offset of the first live event; the dead prefix is
  dropped by moving the offset, and the buffer is only compacted when the dead
  prefix grew beyond half of the buffer.
- `absorb()` sorts only the arrivals of the current tick and merges them with
  the ordered backlog in a single linear pass into a second buffer (`spare`),
  so no allocation happens in the steady state.
- `extractWindowElements()` locates the window bounds with two binary
  searches instead of a linear scan and copies only the elements that are
  actually emitted.

The observable behaviour is unchanged: the same events are emitted, in the same
windows, with the same counts. The harness digest is identical to the one of
the pristine baseline for the public and for the hidden seeds.

## Measured effect

Inside the task container (4 vCPU, golang 1.23 bookworm, medians of three
runs):

| Metric | Baseline | Reference | Ratio |
| --- | --- | --- | --- |
| dispatch wall time | 514 ms | 269 ms | 0.52x |
| p99 dispatch latency | 17.3 ms | 15.6 ms | 0.91x |
| allocated bytes | 517 MB | 141 MB | 0.27x |

## Files

- `files/flow/sliding_window.go` — the optimized operator.
- `files/flow/sliding_window_reference_test.go` — three tests that cover the
  backlog ordering, the placement of a late arrival and the stability of a
  repeated dispatch.

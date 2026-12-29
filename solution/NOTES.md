# Reference solution

## The hot spot

The upstream implementation of `flow/sliding_window.go` keeps every buffered
event in the field `queue` and, on **every** dispatch, it

1. sorts the complete queue again (`sort.Slice` over all buffered events),
2. copies the events that belong to the window into a new slice, and
3. copies the remaining events into a new queue slice.

With a growing backlog the cost per tick is therefore `O(n log n)` in the
number of buffered events, although only the events of the current tick are
new. The benchmark shows this clearly: the baseline spends most of its
dispatch time in `sort.Slice` and `runtime.memmove`.

## The fix

The reference keeps the backlog **ordered** between the dispatches:

- `pending []windowItem[T]` holds the events that are still inside the window
  range, ordered by event time. `windowItem` stores the event time split into
  Unix seconds and nanoseconds, so the comparisons and the binary searches are
  plain integer operations and still correct where a single int64 nanosecond
  timestamp would overflow (the digest workload crosses the UnixNano wrap at
  year 2262).
- `head int` is the offset of the first live event; the dead prefix is
  dropped by moving the offset, and the buffer is only compacted when the dead
  prefix grew beyond half of the buffer.
- `absorb()` sorts only the arrivals of the current tick (with a compact
  `arrivalKey{sec, nsec, idx}` sort buffer that is reused across ticks) and
  merges them with the **suffix** of the ordered backlog that can interleave
  with them; the older part of the backlog keeps its place, so the merge is
  proportional to the arrivals and not to the whole backlog. A second buffer
  (`spare`) is reused, so no allocation happens in the steady state.
- `extractWindowElements()` locates the window bounds with two binary
  searches instead of a linear scan and copies only the elements that are
  actually emitted.

The observable behaviour is unchanged: the same events are emitted, in the same
windows, with the same counts. The harness digest is identical to the one of
the pristine baseline for the public and for the hidden seeds, including the
wrap workload.

## Measured effect

Inside the task container (`streamwindow-opt-14264`, golang:1.23-bookworm, 4 vCPU,
4 GB, medians of five interleaved runs; evidence in `proof/reference`):

| Metric | Baseline | Reference | Ratio |
| --- | --- | --- | --- |
| dispatch wall time | 918,560,098 ns | 291,633,825 ns | 0.3175x (3.15x faster) |
| p99 dispatch latency | 39,811,406 ns | 22,012,985 ns | 0.5529x |
| allocated bytes | 1,159,855,600 | 276,998,304 | 0.2388x |
| total wall time | 1,191,738,518 ns | 302,378,720 ns | 0.2537x |

The dispatch and allocation ratios are stable between runs; the p99 ratio is
bounded by the second slowest of only 60 ticks and fluctuates between about
0.40x and 0.60x. The rubric threshold for p99 is 0.60x on the second item.

## Files

- `files/flow/sliding_window.go` — the optimized operator.
- `files/flow/sliding_window_reference_test.go` — three tests that cover the
  backlog ordering, the placement of a late arrival and the stability of a
  repeated dispatch.

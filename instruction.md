# SlidingWindow performance optimization

## Context

`/workspace` contains the event-time sliding window operator of the Go stream
processing library `github.com/reugn/go-streams` (MIT). The operator assigns
incoming events to overlapping windows, keeps them ordered by event time and
emits the window contents every slide interval.

The implementation is correct but slow. It re-sorts the **whole** internal
queue on **every** dispatch and copies the remaining queue again, so the cost
of a tick grows with the number of buffered events instead of with the number
of new arrivals. The exact semantics are written down in
`/workspace/spec/SPEC.md`; that document is the contract.

Your job: make the operator fast without changing what it emits.

## Task

Optimize `/workspace/flow/sliding_window.go` so that, on the fixed benchmark
of the harness, the following ratios against the unmodified baseline are met:

| Metric | Requirement |
| --- | --- |
| dispatch wall time (all 60 ticks, sum of the per tick durations) | <= 0.40x of the baseline |
| p99 of the per tick dispatch duration | <= 0.60x of the baseline |
| heap bytes allocated during the benchmark | <= 0.30x of the baseline |

The benchmark is 600,000 synthetic events in 60 intervals of 10,000 arrivals.
The producer clock runs twice as fast as the window trigger, so the window
keeps a big growing backlog, and 20% of the arrivals carry the event time of
one of the previous two intervals, so the backlog is not ordered by arrival.

The event times are ordinary `time.Time` values. They are not bounded to the
range of an int64 nanosecond timestamp: the digest workload also runs across
the point where `time.Time.UnixNano` overflows (year 2262), so the ordering
has to follow the `time.Time` ordering and must not rely on a wrapped
nanosecond key.

## What must not change

1. **The emitted windows are byte for byte the same.** The harness hashes the
   emitted windows and compares the digest with the pristine baseline. The
   digest is order independent for elements that share an event time, but the
   event times inside a window must stay non-decreasing.
2. **The public API stays the same.** `NewSlidingWindow`,
   `NewSlidingWindowWithOpts`, `SlidingWindowOpts`, the exported methods and
   the internal types `timedElement` and the fields `queue` and
   `lowerBoundary` keep their names and their meaning; the harness sets them
   directly.
3. **The upstream behaviour of the public surface stays the same**: late events
   are discarded, the empty input closes the output channel, the argument
   validation panics as before, `EmitPartialWindow` and `AllowedLateness` keep
   their meaning.

## Allowed changes

- `flow/sliding_window.go` may be rewritten.
- New test files `flow/*_test.go` may be added; the visible suite and the
  harness must keep passing.

## Not allowed

- Any change to `flow/windowbench_test.go`, `streams.go`, `spec/SPEC.md`,
  `go.mod` or any file outside `flow/`.
- New dependencies (`go.mod` must stay dependency free).
- Importing `net` or any other network package.
- Hard coding a digest, a workload or a window boundary.
- Making the harness slower on purpose, for example by sleeping.

## How to verify your work

```bash
cd /workspace
go build ./...
go test ./flow -run TestVisible -v
go test ./flow -run TestWindowBench -v
go test ./flow -run TestWindowDigest -v
```

`TestWindowBench` prints one line with the measured wall time, the p99
dispatch latency and the allocated bytes. `TestWindowDigest` prints one
digest line per seed; the digests of the unmodified baseline are

| seed | digest |
| --- | --- |
| 14263 | `57a85ba9a0294b41ab40d9c4f3af2a527f58787de9c5d32a672e846ba2a1995a` |
| 7 | `49e4ddb62332bb07f360d993f49f04d55597a852d946a8f90ae170a22d17674c` |
| 4242 | `126d8843bf840a21a4ecac0e5ca22c51008c7e83a010a725da472b0398c14f5d` |

Your implementation has to reproduce these digests for the public seeds and
for the hidden seeds that the verifier uses.

## Scoring

The rubric has 20 items worth 5 points each (performance 30, correctness 20,
code quality 20, test quality 10, scope 20). Any hit on a blocking criterion
sets the total to zero. The reference solution in `/solution` scores 100/100.

## Deliverable

Change the source in `/workspace`; the verifier compiles and runs everything,
no extra report file is needed.

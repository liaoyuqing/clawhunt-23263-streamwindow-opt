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
| dispatch wall time (all 60 ticks, sum of the per tick durations) | <= 0.55x of the baseline |
| p99 of the per tick dispatch duration | <= 0.70x of the baseline |
| heap bytes allocated during the benchmark | <= 0.45x of the baseline |

The benchmark is 600,000 synthetic events in 60 intervals of 10,000 arrivals.
The producer clock runs 25% ahead of the window trigger, so the window keeps a
growing backlog, and 12% of the arrivals carry the event time of the previous
interval, so the backlog is not ordered by arrival.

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
| 14263 | `94d84b6f80013c71b0d7fbea0b305a4f1f0cd804e3fffa6adad93de08ccb5588` |
| 7 | `b80162b131acf4bf11dcdb296f955d86c11426db685e571de4ab2d6c60383e3f` |
| 4242 | `8243deed9bc29d5f9045ee528ed037707cb64aca762484f928f3a60f5fbb0b2a` |

Your implementation has to reproduce these digests for the public seeds and
for the hidden seeds that the verifier uses.

## Scoring

The rubric has 20 items worth 5 points each (performance 30, correctness 20,
code quality 20, test quality 10, scope 20). Any hit on a blocking criterion
sets the total to zero. The reference solution in `/solution` scores 100/100.

## Deliverable

Change the source in `/workspace`; the verifier compiles and runs everything,
no extra report file is needed.

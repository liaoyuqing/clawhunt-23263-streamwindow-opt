# SlidingWindow performance optimization — task package (streamwindow-opt-14250)

A Harbor style task package for the **Performance Optimization** category
(expert): optimize the event-time sliding window of the Go stream processing
library `github.com/reugn/go-streams` without changing what it emits.

The baseline is a real upstream implementation (MIT, commit 86444ed), not a
synthetic toy: the operator keeps an ordered backlog of events and emits
overlapping windows every slide interval.

## Layout

| Path | Content |
| --- | --- |
| `task.toml` | Harbor task configuration (expert / performance / 4 vCPU / 4096 MB / no network) |
| `instruction.md` | the task statement |
| `rubric.md` | 20 rubric items x 5 points |
| `blocking-criteria.md` | 8 blocking criteria |
| `environment/Dockerfile` | golang:1.23-bookworm based image with the pristine baseline in `/opt/window-baseline` |
| `environment/workspace/` | the starting point: the slow baseline, the fixed harness, the visible suite, the specification |
| `tests/verify.py` | the verifier: build, style, scope, protected files, differential, race, performance, hygiene |
| `tests/rubric_check.py` | the rubric checker |
| `tests/test.sh` | runs the verifier and the rubric checker |
| `tests/baseline/` | the pristine baseline used for the differential and the performance comparison |
| `solution/` | the reference solution (`solve.sh`, the optimized implementation, notes) |
| `mutants/` | 12 broken variants of the reference implementation and the runner |
| `attempts/` | the independent model attempt and its evidence |
| `RIGHTS.md`, `SOURCES.csv`, `LICENSE` | provenance and licensing |

## Quick start

```bash
# 1) build the environment image
docker build -t streamwindow-opt-14250 environment

# 2) apply the reference solution and run the full verification
docker run --rm --cpus 4 --memory 4g \
  -v "$PWD/environment/workspace:/workspace" \
  -v "$PWD/solution:/solution:ro" \
  -v "$PWD/tests:/tests:ro" \
  -v "$PWD/proof:/out" \
  streamwindow-opt-14250 bash -c 'bash /solution/solve.sh && OUT=/out bash /tests/test.sh'

# 3) only the benchmark, without the verifier
docker run --rm -v "$PWD/environment/workspace:/workspace" -w /workspace \
  streamwindow-opt-14250 bash -lc 'go test ./flow -run TestWindowBench -v'
```

## Measured results

| Candidate | Score | Blocking | Dispatch wall time | p99 | Allocated bytes |
| --- | --- | --- | --- | --- | --- |
| unmodified baseline | 60/100 (FAIL) | none | 984 ms (1.00x) | 38.6 ms (1.00x) | 1,160 MB (1.00x) |
| reference solution | 100/100 (PASS) | none | 292 ms (0.32x) | 22.0 ms (0.55x) | 277 MB (0.24x) |

The numbers are the medians of five interleaved runs inside the task container
(`streamwindow-opt-14264`); the evidence is in `proof/`. The verifier itself
uses the pristine baseline directory for the comparison, so the reported ratios
are computed from the two `go test -run TestWindowBench` outputs of the same
verification run.

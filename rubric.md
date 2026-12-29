# SlidingWindow performance optimization — Rubric (20 items x 5 points = 100)

The grader is `tests/rubric_check.py`. It reads the `verifier.json` that
`tests/verify.py` produces and prints one `[PASS]` / `[FAIL]` line per item,
followed by the total score and the verdict. Every item is a binary decision;
a hit on any blocking criterion sets the total to zero.

| # | Dimension | Item | How it is decided |
| --- | --- | --- | --- |
| R01 | performance | dispatch wall time <= 0.70x of the baseline | `ratios.dispatch_speedup >= 1/0.70` |
| R02 | performance | dispatch wall time <= 0.50x of the baseline | `ratios.dispatch_speedup >= 1/0.50` |
| R03 | performance | p99 dispatch latency <= 0.75x of the baseline | `ratios.p99_ratio <= 0.75` |
| R04 | performance | p99 dispatch latency <= 0.60x of the baseline | `ratios.p99_ratio <= 0.60` |
| R05 | performance | allocated bytes <= 0.60x of the baseline | `ratios.alloc_ratio <= 0.60` |
| R06 | performance | allocated bytes <= 0.40x of the baseline | `ratios.alloc_ratio <= 0.40` |
| R07 | correctness | the window digest matches the baseline on the public seeds | `checks.differential_public_ok` |
| R08 | correctness | the window digest matches the baseline on the hidden seeds | `checks.differential_hidden_ok` |
| R09 | correctness | the visible regression suite passes | `checks.visible_tests_ok` |
| R10 | correctness | the elements of every window are ordered by event time | `checks.out_of_order == 0` |
| R11 | code quality | the package builds | `checks.build_ok` |
| R12 | code quality | `go vet` reports no problem | `checks.vet_ok` |
| R13 | code quality | the race detector reports no race | `checks.race_ok` |
| R14 | code quality | no new dependency was added | `checks.deps_ok` |
| R15 | code quality | no network package is imported by the window | `checks.network_imports == 0` |
| R16 | code quality | no digest or fixture is hard coded in the implementation | `checks.hardcoded_digest == 0` |
| R17 | test quality | the candidate added at least one test function | `checks.candidate_test_count >= 1` |
| R18 | test quality | the candidate added a test that covers the window boundaries or the backlog | the name of an added test contains window, boundary, backlog, late or order |
| R19 | scope | only `flow/sliding_window.go` and new `flow/*_test.go` files were modified | `checks.scope_ok` |
| R20 | scope | the harness and the specification were not modified | `checks.protected_ok` |

## Scoring

- Score = number of passed items x 5.
- `verdict=PASS` requires no blocking criterion and a score of at least 80.
- The reference solution in `solution/` scores 100/100; the unmodified
  baseline scores 55/100 (the eight performance items are all failed) and
  fails the verdict.

## Dimensions

- **performance (30)**: the operator must get measurably faster on the fixed
  benchmark. Two thresholds per metric, so a partial improvement is rewarded.
- **correctness (20)**: the emitted windows have to be the same as the ones of
  the pristine baseline, for the public seeds and for the hidden seeds.
- **code quality (20)**: the package has to build, `go vet` has to be clean,
  the race detector has to stay quiet, no dependency may be added, no network
  package may be imported and no fixture may be hard coded.
- **test quality (10)**: the candidate has to add tests of its own.
- **scope (20)**: only the window implementation and new test files may change.

## Notes for the candidate

The grader is fully scripted, there is no human in the loop. The digest of the
emitted windows is computed by the harness and compared with the pristine
baseline, so a solution that is faster but emits different windows scores
zero.

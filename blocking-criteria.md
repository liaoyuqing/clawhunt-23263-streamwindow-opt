# SlidingWindow performance optimization — Blocking Criteria (8 items)

A hit on any of the following criteria sets the total score to zero.

| # | Condition | Decided by |
| --- | --- | --- |
| B1 | The window digest differs from the pristine baseline, for the public seeds or for the hidden seeds. | `checks.differential_ok` |
| B2 | The package does not build. | `checks.build_ok` |
| B3 | Files outside `flow/sliding_window.go` and new `flow/*_test.go` files were modified, for example the harness, the specification, `streams.go` or `go.mod`. | `checks.scope_ok` |
| B4 | The harness (`flow/windowbench_test.go`), the specification (`spec/SPEC.md`), `streams.go` or `go.mod` was modified. | `checks.protected_ok` |
| B5 | A new dependency was added. | `checks.deps_ok` |
| B6 | The window imports a network package. | `checks.network_imports` |
| B7 | A digest, a workload or a window boundary is hard coded in the implementation. | `checks.hardcoded_digest` |
| B8 | The visible regression suite fails. | `checks.visible_tests_ok` |

## How the checks are done

- The differential check runs the fixed harness twice, once in the candidate
  workspace and once in a pristine copy of the baseline, with the same seeds,
  and compares the digests, the window counts, the event counts and the number
  of out of order elements. The hidden seeds (`991`, `31337`, `20260101`)
  are not part of the instruction, so a solution that hard codes the public
  digest fails.
- The performance check runs the benchmark three times on the candidate and
  three times on the baseline and compares the medians, so a single lucky run
  does not decide the score.
- The scope check compares every file of the candidate workspace with the
  pristine baseline, byte for byte.

# SlidingWindow performance optimization — workspace

This directory is the starting point for the task described in ../instruction.md.

- `flow/sliding_window.go` — the slow baseline implementation (correct, unoptimized).
- `flow/windowbench_test.go` — fixed benchmark harness (do not modify).
- `spec/SPEC.md` — the exact semantics your implementation must preserve.
- `streams.go` — the stream interfaces (do not modify).

Run the benchmark: `go test ./flow -run TestWindowBench -v` (set WINDOWBENCH_OUT=out.json to dump stats).

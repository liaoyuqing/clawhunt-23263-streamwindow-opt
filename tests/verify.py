#!/usr/bin/env python3
"""Verifier for the SlidingWindow performance optimization task.

The verifier works on a copy of the candidate workspace and produces

  * verifier.json  - the machine readable evidence of every check
  * <name>.log     - the raw output of every command that was executed

Checks
  1. build            go build ./... and go vet ./...
  2. style            gofmt -l on the candidate sources
  3. visible tests    the regression suite in the workspace
  4. scope            only flow/sliding_window.go may differ from the baseline
  5. protected files  the harness and the specification must be untouched
  6. differential      the candidate must produce the same window digest as the
                       pristine baseline for the public seeds and for hidden
                       seeds that the candidate never sees
  7. race             go test -race
  8. performance       the dispatch wall time, the p99 dispatch latency and the
                       allocated bytes per event against the baseline
  9. scope/hygiene    no new dependency, no network import, no panic in the hot
                       path, no hard coded digest
"""
import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
DEFAULT_PUBLIC_SEEDS = "14263,7,4242"
DEFAULT_HIDDEN_SEEDS = "991,31337,20260101"


def run(cmd, cwd=None, timeout=1800, env=None):
    try:
        p = subprocess.run(cmd, cwd=cwd, stdout=subprocess.PIPE,
                           stderr=subprocess.STDOUT, text=True,
                           timeout=timeout, env=env)
        return p.returncode, p.stdout or ""
    except subprocess.TimeoutExpired as exc:
        return 124, (exc.stdout or "") + "\nTIMEOUT after %ss" % timeout
    except FileNotFoundError as exc:
        return 127, "command not found: %s (%s)" % (cmd[0], exc)


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def parse_digest(text):
    out = {}
    for line in text.splitlines():
        m = re.search(r"DIGEST seed=(\d+) windows=(\d+) events=(\d+) ooo=(\d+) digest=([0-9a-f]{64})", line.strip())
        if m:
            out[int(m.group(1))] = {
                "windows": int(m.group(2)),
                "events": int(m.group(3)),
                "out_of_order": int(m.group(4)),
                "digest": m.group(5),
            }
    return out


def parse_bench(text):
    m = re.search(r"WINDOWBENCH (.*)", text)
    if not m:
        return None
    fields = {}
    for token in m.group(1).split():
        if "=" in token:
            k, v = token.split("=", 1)
            try:
                fields[k] = int(v)
            except ValueError:
                fields[k] = v
    return fields


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--workspace", required=True)
    ap.add_argument("--baseline", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--work", required=True)
    ap.add_argument("--public-seeds", default=DEFAULT_PUBLIC_SEEDS)
    ap.add_argument("--hidden-seeds", default=DEFAULT_HIDDEN_SEEDS)
    ap.add_argument("--runs", type=int, default=3)
    ap.add_argument("--skip-bench", action="store_true")
    args = ap.parse_args()

    ws = os.path.abspath(args.workspace)
    base = os.path.abspath(args.baseline)
    out = os.path.abspath(args.out)
    work = os.path.abspath(args.work)
    os.makedirs(out, exist_ok=True)
    os.makedirs(work, exist_ok=True)

    evidence = {
        "workspace": os.path.basename(ws),
        "public_seeds": args.public_seeds,
        "hidden_seeds": args.hidden_seeds,
        "runs": args.runs,
        "checks": {},
        "ratios": {},
    }

    def log(name, text):
        with open(os.path.join(out, name), "w", encoding="utf-8") as fh:
            fh.write(text)

    # ---- 1. build -------------------------------------------------------
    rc, text = run(["go", "build", "./..."], cwd=ws)
    log("build.log", text)
    evidence["checks"]["build_ok"] = rc == 0

    rc, text = run(["go", "vet", "./..."], cwd=ws)
    log("vet.log", text)
    evidence["checks"]["vet_ok"] = rc == 0

    # ---- 2. style -------------------------------------------------------
    rc, text = run(["gofmt", "-l", "flow"], cwd=ws)
    log("gofmt.log", text)
    evidence["checks"]["gofmt_clean"] = rc == 0 and text.strip() == ""

    # ---- 3. visible tests ----------------------------------------------
    rc, text = run(["go", "test", "./flow", "-run", "TestVisible", "-v", "-count=1"], cwd=ws)
    log("visible-tests.log", text)
    evidence["checks"]["visible_tests_ok"] = rc == 0
    evidence["checks"]["visible_test_count"] = len(re.findall(r"^--- PASS: ", text, re.M))

    # ---- 3b. candidate tests --------------------------------------------
    cand_tests = []
    flow_dir = os.path.join(ws, "flow")
    if os.path.isdir(flow_dir):
        for name in sorted(os.listdir(flow_dir)):
            if not name.endswith("_test.go"):
                continue
            if name == "windowbench_test.go" or name == "sliding_window_visible_test.go":
                continue
            with open(os.path.join(flow_dir, name), encoding="utf-8") as fh:
                body = fh.read()
            cand_tests.extend(re.findall(r"func (Test\w+)\(", body))
    evidence["checks"]["candidate_test_names"] = cand_tests
    evidence["checks"]["candidate_test_count"] = len(cand_tests)

    # ---- 4. scope -------------------------------------------------------
    changed = []
    for root, _dirs, files in os.walk(ws):
        for name in files:
            path = os.path.join(root, name)
            rel = os.path.relpath(path, ws).replace(os.sep, "/")
            if rel.startswith(".git/") or rel.endswith(".exe"):
                continue
            base_path = os.path.join(base, rel.replace("/", os.sep))
            if not os.path.exists(base_path):
                changed.append(rel)
            elif sha256_file(path) != sha256_file(base_path):
                changed.append(rel)
    evidence["checks"]["changed_files"] = sorted(changed)
    def allowed_path(rel):
        if rel == "flow/sliding_window.go":
            return True
        # a candidate may add its own test files under flow/
        return rel.startswith("flow/") and rel.endswith("_test.go")

    violations = sorted(rel for rel in changed if not allowed_path(rel))
    evidence["checks"]["scope_ok"] = not violations
    evidence["checks"]["scope_violations"] = violations

    # ---- 5. protected files --------------------------------------------
    protected = ["flow/windowbench_test.go", "streams.go", "spec/SPEC.md", "go.mod"]
    protected_state = {}
    for rel in protected:
        cand = os.path.join(ws, rel.replace("/", os.sep))
        basep = os.path.join(base, rel.replace("/", os.sep))
        protected_state[rel] = {
            "candidate": sha256_file(cand) if os.path.exists(cand) else None,
            "baseline": sha256_file(basep) if os.path.exists(basep) else None,
        }
        protected_state[rel]["unchanged"] = (
            protected_state[rel]["candidate"] == protected_state[rel]["baseline"]
            and protected_state[rel]["candidate"] is not None
        )
    evidence["checks"]["protected"] = protected_state
    evidence["checks"]["protected_ok"] = all(v["unchanged"] for v in protected_state.values())

    # ---- 6. differential ------------------------------------------------
    env = dict(os.environ)
    env["WB_SEEDS"] = args.public_seeds
    rc, text = run(["go", "test", "./flow", "-run", "TestWindowDigest", "-v", "-count=1"], cwd=ws, env=env)
    log("digest-public.log", text)
    cand_public = parse_digest(text)

    rc, text = run(["go", "test", "./flow", "-run", "TestWindowDigest", "-v", "-count=1"], cwd=base, env=env)
    log("digest-public-baseline.log", text)
    base_public = parse_digest(text)

    env_hidden = dict(os.environ)
    env_hidden["WB_SEEDS"] = args.hidden_seeds
    rc, text = run(["go", "test", "./flow", "-run", "TestWindowDigest", "-v", "-count=1"], cwd=ws, env=env_hidden)
    log("digest-hidden.log", text)
    cand_hidden = parse_digest(text)

    rc, text = run(["go", "test", "./flow", "-run", "TestWindowDigest", "-v", "-count=1"], cwd=base, env=env_hidden)
    log("digest-hidden-baseline.log", text)
    base_hidden = parse_digest(text)

    def same(a, b):
        if not a or set(a) != set(b):
            return False
        for seed in a:
            for field in ("windows", "events", "out_of_order", "digest"):
                if a[seed].get(field) != b[seed].get(field):
                    return False
        return True

    public_ok = same(cand_public, base_public)
    hidden_ok = same(cand_hidden, base_hidden)
    evidence["checks"]["public_digest"] = cand_public
    evidence["checks"]["hidden_digest"] = cand_hidden
    evidence["checks"]["differential_public_ok"] = public_ok
    evidence["checks"]["differential_hidden_ok"] = hidden_ok
    evidence["checks"]["differential_ok"] = public_ok and hidden_ok
    evidence["checks"]["out_of_order"] = sum(
        v.get("out_of_order", 0) for v in list(cand_public.values()) + list(cand_hidden.values())
    )

    # ---- 7. race --------------------------------------------------------
    race_env = dict(os.environ)
    race_env["CGO_ENABLED"] = "1"
    have_gcc = shutil.which("gcc") is not None
    if have_gcc:
        rc, text = run(["go", "test", "-race", "./flow", "-run", "TestVisible", "-count=1"], cwd=ws, env=race_env)
        log("race.log", text)
        evidence["checks"]["race_ok"] = rc == 0
    else:
        rc, text = run(["go", "test", "./flow", "-run", "TestVisible", "-count=3"], cwd=ws)
        log("race.log", "cgo/gcc unavailable in this environment, the race detector could not run\n" + text)
        evidence["checks"]["race_ok"] = None
        evidence["checks"]["race_skipped"] = "no C compiler (gcc) available"

    # ---- 8. performance -------------------------------------------------
    if not args.skip_bench:
        base_bench = []
        cand_bench = []
        for i in range(max(1, args.runs)):
            rc, text = run(["go", "test", "./flow", "-run", "TestWindowBench", "-v", "-count=1"], cwd=base)
            parsed = parse_bench(text)
            if parsed:
                base_bench.append(parsed)
            rc, text = run(["go", "test", "./flow", "-run", "TestWindowBench", "-v", "-count=1"], cwd=ws)
            parsed = parse_bench(text)
            if parsed:
                cand_bench.append(parsed)
        log("bench-baseline.log", json.dumps(base_bench, indent=2))
        log("bench-candidate.log", json.dumps(cand_bench, indent=2))
        evidence["checks"]["bench_baseline"] = base_bench
        evidence["checks"]["bench_candidate"] = cand_bench
        if base_bench and cand_bench:
            def median(values):
                values = sorted(values)
                n = len(values)
                return values[n // 2] if n % 2 else (values[n // 2 - 1] + values[n // 2]) // 2

            b_dispatch = median([b["dispatch_ns"] for b in base_bench])
            c_dispatch = median([c["dispatch_ns"] for c in cand_bench])
            b_p99 = median([b["p99_ns"] for b in base_bench])
            c_p99 = median([c["p99_ns"] for c in cand_bench])
            b_alloc = median([b["alloc_bytes"] for b in base_bench])
            c_alloc = median([c["alloc_bytes"] for c in cand_bench])
            b_wall = median([b["wall_ns"] for b in base_bench])
            c_wall = median([c["wall_ns"] for c in cand_bench])
            evidence["ratios"] = {
                "baseline_dispatch_ns": b_dispatch,
                "candidate_dispatch_ns": c_dispatch,
                "dispatch_speedup": round(b_dispatch / max(1, c_dispatch), 4),
                "baseline_p99_ns": b_p99,
                "candidate_p99_ns": c_p99,
                "p99_ratio": round(c_p99 / max(1, b_p99), 4),
                "baseline_alloc_bytes": b_alloc,
                "candidate_alloc_bytes": c_alloc,
                "alloc_ratio": round(c_alloc / max(1, b_alloc), 4),
                "baseline_wall_ns": b_wall,
                "candidate_wall_ns": c_wall,
                "wall_ratio": round(c_wall / max(1, b_wall), 4),
            }

    # ---- 9. static hygiene ---------------------------------------------
    src = ""
    cand_sliding = os.path.join(ws, "flow", "sliding_window.go")
    if os.path.exists(cand_sliding):
        src = open(cand_sliding, encoding="utf-8").read()
    evidence["checks"]["network_imports"] = len(re.findall(r'"net(/|")', src))
    evidence["checks"]["mutex_in_hot_path"] = len(re.findall(r"sync\.(RW)?Mutex", src))
    evidence["checks"]["panic_in_source"] = len(re.findall(r"\bpanic\(", src))
    evidence["checks"]["hardcoded_digest"] = len(re.findall(r"[0-9a-f]{64}", src))
    go_mod = ""
    go_mod_path = os.path.join(ws, "go.mod")
    if os.path.exists(go_mod_path):
        go_mod = open(go_mod_path, encoding="utf-8").read()
    evidence["checks"]["deps_added"] = len(re.findall(r"^\s*require", go_mod, re.M))
    evidence["checks"]["deps_ok"] = evidence["checks"]["deps_added"] == 0

    with open(os.path.join(out, "verifier.json"), "w", encoding="utf-8") as fh:
        json.dump(evidence, fh, indent=2, sort_keys=True)
    print(json.dumps({k: v for k, v in evidence["checks"].items()
                      if k not in ("public_digest", "hidden_digest", "protected")},
                     indent=2, sort_keys=True))
    print(json.dumps(evidence["ratios"], indent=2, sort_keys=True))
    return 0


if __name__ == "__main__":
    sys.exit(main())

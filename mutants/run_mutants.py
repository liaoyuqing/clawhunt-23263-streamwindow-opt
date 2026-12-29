#!/usr/bin/env python3
"""Run every mutant of the task against the hidden verifier.

For each mutant the reference implementation is replaced by the broken
variant, the verifier is executed and the result is recorded. A mutant is
killed when the verifier rejects it, that is when the rubric verdict is FAIL
or when a blocking criterion is hit.
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
PKG = os.path.dirname(HERE)
PY = sys.executable


def run(cmd, **kw):
    p = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                       text=True, **kw)
    return p.returncode, p.stdout or ""


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", required=True)
    ap.add_argument("--work", required=True)
    ap.add_argument("--runs", type=int, default=1)
    ap.add_argument("--only")
    args = ap.parse_args()

    os.makedirs(args.out, exist_ok=True)
    os.makedirs(args.work, exist_ok=True)

    baseline = os.path.join(PKG, "tests", "baseline")
    reference = os.path.join(PKG, "solution", "files", "flow", "sliding_window.go")
    mutants = json.load(open(os.path.join(PKG, "mutants", "mutants.json"), encoding="utf-8"))

    results = []
    for mutant in mutants:
        if args.only and mutant["id"] != args.only:
            continue
        mid = mutant["id"]
        work = os.path.join(args.work, mid)
        if os.path.exists(work):
            shutil.rmtree(work)
        shutil.copytree(baseline, work)
        shutil.copy(os.path.join(PKG, "mutants", mid + ".go"),
                    os.path.join(work, "flow", "sliding_window.go"))
        out = os.path.join(args.out, mid)
        rc, text = run([PY, os.path.join(PKG, "tests", "verify.py"),
                        "--workspace", work,
                        "--baseline", baseline,
                        "--out", out,
                        "--work", work + "-tmp",
                        "--runs", str(args.runs)],
                       cwd=PKG, timeout=3600)
        verdict = "unknown"
        blocking = []
        score = 0
        report = os.path.join(out, "rubric.json")
        if os.path.exists(report):
            data = json.load(open(report, encoding="utf-8"))
            verdict = data.get("verdict", "unknown")
            blocking = data.get("blocking_hits", [])
            score = data.get("score", 0)
        killed = verdict != "PASS"
        results.append({
            "id": mid,
            "desc": mutant["desc"],
            "verdict": verdict,
            "score": score,
            "blocking_hits": blocking,
            "killed": killed,
        })
        print("%s %s killed=%s verdict=%s score=%s blocking=%s" % (
            mid, mutant["desc"][:48], killed, verdict, score, ",".join(blocking) or "none"))
        with open(os.path.join(out, "verify.log"), "w", encoding="utf-8") as fh:
            fh.write(text)

    killed = sum(1 for r in results if r["killed"])
    summary = {
        "total": len(results),
        "killed": killed,
        "survived": len(results) - killed,
        "results": results,
    }
    with open(os.path.join(args.out, "mutants.json"), "w", encoding="utf-8") as fh:
        json.dump(summary, fh, indent=2, sort_keys=True)
    print("MUTANTS_RESULT total=%d killed=%d survived=%d" % (
        summary["total"], summary["killed"], summary["survived"]))
    return 0 if summary["survived"] == 0 else 1


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
"""Rubric checker for the SlidingWindow performance optimization task.

Reads the verifier.json produced by verify.py and prints one PASS/FAIL line
per rubric item, followed by the total score and the verdict.

Every item is a binary decision. A hit on any blocking criterion sets the
total score to zero.
"""
import argparse
import json
import os
import sys

ITEMS = [
    # (id, dimension, text, predicate)
    ("R01", "performance", "dispatch wall time <= 0.60x of the baseline",
     lambda v: v["ratios"].get("dispatch_speedup", 0) >= 1 / 0.60),
    ("R02", "performance", "dispatch wall time <= 0.40x of the baseline",
     lambda v: v["ratios"].get("dispatch_speedup", 0) >= 1 / 0.40),
    ("R03", "performance", "p99 dispatch latency <= 0.70x of the baseline",
     lambda v: v["ratios"].get("p99_ratio", 9) <= 0.70),
    ("R04", "performance", "p99 dispatch latency <= 0.60x of the baseline",
     lambda v: v["ratios"].get("p99_ratio", 9) <= 0.60),
    ("R05", "performance", "allocated bytes <= 0.45x of the baseline",
     lambda v: v["ratios"].get("alloc_ratio", 9) <= 0.45),
    ("R06", "performance", "allocated bytes <= 0.30x of the baseline",
     lambda v: v["ratios"].get("alloc_ratio", 9) <= 0.30),
    ("R07", "correctness", "the window digest matches the baseline on the public seeds",
     lambda v: v["checks"].get("differential_public_ok") is True),
    ("R08", "correctness", "the window digest matches the baseline on the hidden seeds",
     lambda v: v["checks"].get("differential_hidden_ok") is True),
    ("R09", "correctness", "the visible regression suite passes",
     lambda v: v["checks"].get("visible_tests_ok") is True),
    ("R10", "correctness", "the elements of every window are ordered by event time",
     lambda v: v["checks"].get("out_of_order", 1) == 0),
    ("R11", "code quality", "the package builds",
     lambda v: v["checks"].get("build_ok") is True),
    ("R12", "code quality", "go vet reports no problem",
     lambda v: v["checks"].get("vet_ok") is True),
    ("R13", "code quality", "the race detector reports no race",
     lambda v: v["checks"].get("race_ok") is True),
    ("R14", "code quality", "no new dependency was added",
     lambda v: v["checks"].get("deps_ok") is True),
    ("R15", "code quality", "no network package is imported by the window",
     lambda v: v["checks"].get("network_imports", 1) == 0),
    ("R16", "code quality", "no digest or fixture is hard coded in the implementation",
     lambda v: v["checks"].get("hardcoded_digest", 1) == 0),
    ("R17", "test quality", "the candidate added at least one test function",
     lambda v: v["checks"].get("candidate_test_count", 0) >= 1),
    ("R18", "test quality", "the candidate added a test that covers the window boundaries or the backlog",
     lambda v: any(
         token in name.lower()
         for name in v["checks"].get("candidate_test_names", [])
         for token in ("boundary", "window", "backlog", "late", "order")
     )),
    ("R19", "scope", "only flow/sliding_window.go was modified",
     lambda v: v["checks"].get("scope_ok") is True),
    ("R20", "scope", "the harness and the specification were not modified",
     lambda v: v["checks"].get("protected_ok") is True),
]

BLOCKING = {
    "B1": lambda v: v["checks"].get("differential_ok") is not True,
    "B2": lambda v: v["checks"].get("build_ok") is not True,
    "B3": lambda v: v["checks"].get("scope_ok") is not True,
    "B4": lambda v: v["checks"].get("protected_ok") is not True,
    "B5": lambda v: v["checks"].get("deps_ok") is not True,
    "B6": lambda v: v["checks"].get("network_imports", 1) > 0,
    "B7": lambda v: v["checks"].get("hardcoded_digest", 1) > 0,
    "B8": lambda v: v["checks"].get("visible_tests_ok") is not True,
}

PASS_SCORE = 80


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--verifier", required=True)
    ap.add_argument("--report")
    ap.add_argument("--text", action="store_true")
    args = ap.parse_args()

    with open(args.verifier, encoding="utf-8") as fh:
        verifier = json.load(fh)

    results = []
    for item_id, dimension, text, predicate in ITEMS:
        try:
            ok = bool(predicate(verifier))
        except Exception:
            ok = False
        results.append({"id": item_id, "dimension": dimension, "text": text, "passed": ok})

    blocking_hits = []
    for code, predicate in BLOCKING.items():
        try:
            hit = bool(predicate(verifier))
        except Exception:
            hit = True
        if hit:
            blocking_hits.append(code)

    score = sum(1 for r in results if r["passed"]) * 5
    if blocking_hits:
        score = 0
    verdict = "PASS" if score >= PASS_SCORE and not blocking_hits else "FAIL"

    for r in results:
        print("[%s] %s %-9s %s" % ("PASS" if r["passed"] else "FAIL", r["id"],
                                    r["dimension"], r["text"]))
    for code in sorted(blocking_hits):
        print("[BLOCK] %s a blocking criterion was hit" % code)
    print("score=%d/100 blocking=%s verdict=%s" % (score, ",".join(blocking_hits) or "none", verdict))

    report = {
        "score": score,
        "max_score": 100,
        "verdict": verdict,
        "blocking_hits": blocking_hits,
        "items": results,
        "ratios": verifier.get("ratios", {}),
    }
    if args.report:
        with open(args.report, "w", encoding="utf-8") as fh:
            json.dump(report, fh, indent=2, sort_keys=True)
    return 0 if verdict == "PASS" else 1


if __name__ == "__main__":
    sys.exit(main())

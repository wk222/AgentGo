#!/usr/bin/env python3
"""Render a compact summary of an agentgo-eval result JSON for the GitHub step summary."""
import json
import sys

def main(path: str) -> None:
    r = json.load(open(path))
    keep = {}
    for k in ("overall_passed", "passing_rate", "average_score", "cases"):
        if k in r and not isinstance(r[k], (list, dict)):
            keep[k] = r[k]
    cases = r.get("cases")
    if isinstance(cases, list):
        keep["cases_passed"] = sum(1 for c in cases if c.get("passed"))
        keep["cases_total"] = len(cases)
        failed = [c.get("case_id", "?") for c in cases if not c.get("passed")]
        if failed:
            keep["failed_cases"] = failed
    if not keep:
        keep = {k: (v if not isinstance(v, (list, dict)) else "...")
                for k, v in list(r.items())[:12]}
    print(json.dumps(keep, indent=2, ensure_ascii=False))

if __name__ == "__main__":
    main(sys.argv[1] if len(sys.argv) > 1 else "result.json")

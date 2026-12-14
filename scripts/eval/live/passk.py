"""Offline estimate: how much would "run it k times and keep the best" add over one run?

Reads every runs/<round>/<prompt>__<model>_accept.json whose summary entry exited 0 (a run killed by the gateway
is not a sample of the model). Samples are grouped by (task, model); the unbiased pass@k estimator
1 - C(n-c, k) / C(n, k) is used per group.
"""
import glob
import json
import os
import re
import sys
from collections import defaultdict
from math import comb

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import riglib  # noqa: E402

ROOT = os.path.join(riglib.live_dir(), "runs")
groups = defaultdict(list)
skipped = 0
for acc in glob.glob(os.path.join(ROOT, "r*", "*_accept.json")):
    rnd = os.path.dirname(acc)
    base = os.path.basename(acc)[: -len("_accept.json")]
    try:
        summ = json.load(open(os.path.join(rnd, "summary.json"), encoding="utf-8"))
    except OSError:
        continue
    ent = summ.get(base)
    if not ent or ent.get("exit") != 0:
        skipped += 1
        continue
    a = json.load(open(acc, encoding="utf-8"))
    task = re.match(r"c\d+", a.get("task", base)).group(0)
    groups[(task, ent["model"], riglib.parse_tag(base)[2])].append(bool(a.get("accepted")))


def passk(n, c, k):
    if n - c < k:
        return 1.0
    return 1.0 - comb(n - c, k) / comb(n, k)


print(f"skipped (infra-killed or no summary): {skipped}")
print(f"{'task':5} {'model':22} {'n':>3} {'pass':>4} {'pass@1':>7} {'pass@2':>7} {'pass@3':>7}")
tot = defaultdict(float)
cnt = 0
for (task, model, arm), v in sorted(groups.items()):
    n, c = len(v), sum(v)
    p = [passk(n, c, k) if n >= k else float("nan") for k in (1, 2, 3)]
    print(f"{task:5} {model + ('/' + arm if arm else ''):22} {n:3d} {c:4d} {p[0]:7.2f} {p[1]:7.2f} {p[2]:7.2f}")
    if n >= 3:
        cnt += 1
        for i, k in enumerate((1, 2, 3)):
            tot[k] += p[i]
if cnt:
    print(f"mean over {cnt} (task,model) groups with n>=3: " + " ".join(f"pass@{k}={tot[k]/cnt:.3f}" for k in (1, 2, 3)))

# -*- coding: utf-8 -*-
"""The go.mod rule of .git/hooks/private_guard.py, exercised on its own.

Why a test for a hook: the guard lives in .git/hooks, which git does not track,
so a bug in it is silent — it either lets a broken go.mod through or blocks every
commit and gets deleted in frustration. The rule it enforces is small and worth
pinning: a `replace` naming a local absolute path compiles only on the machine
that has that directory.

Nothing here reads or writes the repository's go.mod.

usage: python scripts/guard_gomod_rule_test.py
"""
import importlib.util
import io
import contextlib
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
GUARD = os.path.join(ROOT, ".git", "hooks", "private_guard.py")

# (line, should_block, label)
CASES = [
    ("replace x => C:/Users/a/b", True, "Windows absolute path"),
    ("replace x => C:\\Users\\a\\b", True, "Windows absolute path, backslashes"),
    ("replace x => /home/a/b", True, "POSIX absolute path"),
    ("replace x => ../outside", True, "escapes the repository"),
    ("replace x => ./third_party/a", False, "relative inside the repository"),
    ("replace x => example.com/m v1.0.0", False, "published module version"),
    ("replace x => v1.2.3", False, "plain version"),
    ("replace go.opentelemetry.io/x => go.opentelemetry.io/x v0.59.0", False,
     "self-referencing version pin"),
    ("replace x => C:/path // note", True, "absolute path with a trailing comment"),
]


def load_guard():
    """Import the hook module without running its main()."""
    if not os.path.exists(GUARD):
        print("the hook is not installed at %s" % GUARD)
        return None
    sys.argv = ["private_guard.py", "--staged"]
    spec = importlib.util.spec_from_file_location("guard", GUARD)
    module = importlib.util.module_from_spec(spec)
    # main() runs at import time; let it exit quietly on an empty staged set.
    with contextlib.redirect_stdout(io.StringIO()):
        try:
            spec.loader.exec_module(module)
        except SystemExit:
            pass
    return module


def main() -> int:
    guard = load_guard()
    if guard is None:
        return 2
    if not hasattr(guard, "scan_go_mod"):
        print("FAIL: the hook has no scan_go_mod; the go.mod rule is gone")
        return 1

    bad = 0
    for line, want, label in CASES:
        problems = []
        guard.scan_go_mod("go.mod", line + "\n", problems)
        got = bool(problems)
        if got != want:
            bad += 1
            print("FAIL  %-40s want blocked=%s got %s" % (label, want, got))
            if problems:
                print("      %s" % problems[0])
        else:
            print("ok    %-40s blocked=%s" % (label, got))

    print()
    if bad:
        print("%d case(s) failed" % bad)
        return 1
    print("all %d cases pass" % len(CASES))
    return 0


if __name__ == "__main__":
    sys.exit(main())

# AgentGo — project facts for agents

## Product direction (decided 2026-12-29)

**Mate (`products/mate/frontend`) is the primary product UI.** All new UI work
happens there. The stock desktop UI (the application shell assembled in
`frontend/src` — App.vue, pages, panels) is **archived and unmaintained**: do not
add features to it, do not "fix" its drift, do not delete it either.

**Boundary that matters**: `frontend/src/{shared,features,stores}` are NOT
archived — they are the engine bridge layer mate itself builds on (its vite
aliases resolve there). Maintain them as first-class; the archive applies only
to the stock shell's own components.

## Desktop binary story

The desktop shell IS mate: `products/mate/cmd/mate` embeds the mate frontend
and runs the engine in mate's own data folder. Release build:
`powershell -File scripts/release-mate-windows.ps1 -Version <ver>` (add
`-SkipTests` only for pipeline smoke tests). `cmd/agentgo` is the archived
stock shell — do not extend it.

## Verification commands

- Go: `go build ./...` / `go test ./internal/<pkg>` (`-race -count=2` catches
  shared-state test contamination — the evidence pool is process-wide by design)
- mate frontend: `cd products/mate/frontend && npm run typecheck` (tsc) and
  `npm run test` (node --test over pure model logic)
- private guard (lives in .git/hooks, never committed):
  `python .git/hooks/private_guard.py --staged` must pass before every commit —
  it is the single enforcement point keeping private vocabulary out of this
  public tree; `git add -A` WILL sweep up untracked private files without it

## Public-repo discipline

This tree is public. Private deployment vocabulary (product code names, place
names, internal tool names) must never enter it — the guard blocks the known
set; treat any new private term as a guard update plus a commit, not a
workaround.

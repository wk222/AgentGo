<p align="center">
  <img src="assets/logo.png" alt="AgentGo Logo" height="100" style="border-radius: 8px;"/>
</p>

<h1 align="center">AgentGo</h1>

<p align="center">
  <strong>Let Agent Go!</strong>
  <br />
  <strong>Local-first runtime for teams of agents that do real operational work —</strong>
  <br />
  <strong>where truthfulness is enforced by tools, not by prompts.</strong>
</p>

<p align="center">
  <a href="https://github.com/wk222/AgentGo">
    <img src="https://img.shields.io/badge/Wails-v3-red?logo=go&style=flat-square" alt="Wails v3"/>
  </a>
  <a href="https://github.com/wk222/AgentGo">
    <img src="https://img.shields.io/github/go-mod/go-version/wk222/AgentGo?style=flat-square&logo=go" alt="Go Version"/>
  </a>
  <a href="https://github.com/wk222/AgentGo">
    <img src="https://img.shields.io/badge/License-Apache_2.0-blue?style=flat-square" alt="License"/>
  </a>
  <a href="https://github.com/wk222/AgentGo/stargazers">
    <img src="https://img.shields.io/github/stars/wk222/AgentGo?style=flat-square&logo=github" alt="GitHub stars"/>
  </a>
</p>

<p align="center">
  <a href="README.md">English</a> | <a href="README_zh-CN.md">中文说明</a>
</p>

---

## Overview

AgentGo is a local-first agent runtime built on **Go**, **ByteDance's Eino ADK**, and **Wails v3**. It runs teams of agents that do real operational work — watch data sources, publish scheduled reports to messaging channels, answer a group chat, coordinate with each other over days and weeks — not just one-shot chat turns.

Everything runs on your own machine: conversations, memory, tools, ledgers, and audit records live in local SQLite stores; models are reached through your own API endpoint. The same runtime ships as a **desktop app** (Wails v3), a **browser edition** (single binary, including a Windows 7-era build), and a **terminal client** (`agentgo-cli`, full-screen TUI or one-shot `run "task"`). The primary product UI is **Mate** (`products/mate`); the original stock desktop shell is archived — the shared engine bridge under `frontend/src` remains actively maintained because Mate builds on it.

The bet the project makes: **an agent fleet you cannot trust is worthless, and trust cannot come from instructions the model may ignore**. So the load-bearing guarantees are structural — enforced in the tool layer where the model has no write access.

## Truth is enforced by tools, not prompts

Five mechanisms, each one a hard boundary a prompt could never provide:

* **Content-addressed receipts** (`internal/contentvault`): outbound artifacts (images, files, rendered tables) are pinned by SHA-256 and referenced as `cref:<minter>:<hash>`. The minter segment is stamped by the runtime, not the model — an agent cannot mint a receipt in someone else's name, cannot alter one byte behind a receipt, and a consumer can demand receipts from the minters it trusts.
* **Numeric evidence pool** (`internal/evidence`): every substantive number in an outbound message must trace to a recent tool return or user input — fail-closed at the send boundary. Rounding matches what was written, Chinese scale units (万/亿) scale correctly, one-step derivations (a completion rate from two evidenced numbers) recompute as grounding, and stale data cannot publish unless a deployment explicitly opts into degraded sends — in which case the program itself prepends the "data not current" label with the as-of cutoff.
* **Event inbox** (`internal/eventinbox`): external triggers are appended to a durable inbox before any processing — sequence cursors only move forward, nothing is lost across crashes, and event payloads are explicitly framed as *data, not instructions* at the trust boundary.
* **Team ledger** (`internal/teamledger`): coordination state (what was sent, which issues are open, what improved) is written by tools — a channel send lands in the ledger automatically with its receipt as provenance — because "I already sent it" is exactly the kind of claim a model hallucinates. Memory is knowledge; the ledger is state.
* **Deterministic scheduled execution** (`internal/scheduler`, task templates): a recurring task's shape is frozen at planning time and fires without re-planning — the agent cannot drift into a different task at 3am. Jobs persist in SQLite, fire exactly once even with two processes on one data dir, and catch up once after downtime.

None of this asks the model to be careful. It makes carelessness undeliverable.

## Teams, not just chat

* **Members with a roster**: a team is a set of members — agents, apps, even single tools — each with its own role, model, and permissions. They coordinate in a shared lounge, hand work to each other, and their outbound surface is governed uniformly.
* **Channels**: outbound publishing to webhook-compatible messaging channels, with dry-run preflight, per-channel policy, evidence checking on every send, and the ledger recording what actually left.
* **Extensions**: deployments extend the runtime through a capability-token plugin boundary — an extension declares what it provides (a lounge surface, data tools, channel integrations), the core discovers it by token, and private extensions never touch the public tree.
* **Proactive operation**: agents wake on schedules, inbox events, and watch conditions — a team member can monitor a data source around the clock and escalate only when something actually changes.

## The classic surface

* **Visual workflows** — a Flowgram canvas compiling to Eino DAGs: loops, branches, parallelism, checkpoints, human-in-the-loop gates; agents can author new typed nodes with contract tests that run before saving.
* **Inner Apps** — prompt-to-UI mini applications with sandbox verification and self-healing, invocable as tools by other agents.
* **Layered memory** — typed layers (episodic, journal, reflection, insight, fact) with provenance-keeping distillation, a Truth Queue for conflicts, and injection preview before the model is called. Memory orients the model; it is never execution evidence.
* **Real Office documents** — create, read, analyze, edit actual `.docx` / `.xlsx` / `.pptx`; deliverables are files, not chat text.
* **Experts & skills** — 18 built-in experts, workspace/user skill folders, opt-in import of other agents' skill dirs, MCP servers (stdio, streamable HTTP, SSE) with `${ENV}` token references.
* **Governed tool runtime** — one middleware surface for policy, budgets, concurrency, and audit; every tool call lands in a queryable audit trail, because "what did the agent actually do" must be answered from records.
* **Session harnesses** — Minimal / Standard / Ultimate / Creative / Reverse presets bundling mode, tool scope, and prompting contract.

## Core concepts

| Concept | Role |
| --- | --- |
| **Team / Member** | A rostered agent, app, or tool with its own role and permissions, coordinating in the shared lounge. |
| **Receipt (`cref:`)** | Content-addressed, minter-stamped reference to an artifact — the only currency outbound surfaces accept for attachments. |
| **Evidence pool** | Process-wide harvest of numbers from tool returns; the send boundary refuses any number it cannot ground. |
| **Ledger** | Tool-written coordination state per project — what was sent, what is open, what improved. |
| **Task template** | A frozen plan shape the scheduler fires deterministically — no re-planning drift. |
| **Audit trail** | The durable record of invocations, approvals, and policy decisions — the evidence of what executed. |
| **Harness** | A named preset bundling session mode, tool scope, and prompting contract. |
| **Skill / Expert** | Reusable instruction bundles / role presets the agent binds to conversations. |
| **Inner App** | Generated mini application, UI or headless, invocable as a tool. |

## Architectural layers

```text
L4 Consumer (Wails IPC, desktop windows, Web/SSE gateway, CLI/TUI)
  └─ L3 Product Modes (teams, lounge, chat sessions, matrix orchestration)
      └─ L2 Asset Domains (tools, skills, workflows, apps, channels, extensions)
          └─ L1 Core Systems (governance, memory, truth infrastructure, CapabilityBus)
              └─ L0 Runtime Foundation (SQLite, workspace sandboxing, logging)
```

## Repository map

```text
cmd/agentgo/           Stock desktop entrypoint (archived, unmaintained)
cmd/agentgo-web/       Browser edition, single binary (also the Windows 7 build)
cmd/agentgo-cli/       Terminal client: TUI, plain line mode, one-shot run
frontend/src/          Engine bridge (shared/features/stores — active); the stock UI shell is archived
products/mate/         The product: desktop shell (cmd/mate), web edition (cmd/mate-web), UI, product.json
internal/agent/        Session orchestration, modes, Eino/ADK integration
internal/bridge/       Application service, IPC, team roster and lounge
internal/contentvault/ Content-addressed receipt vault
internal/evidence/     Numeric evidence pool and publication checks
internal/eventinbox/   Durable external-event inbox with cursors
internal/teamledger/   Tool-written coordination ledger
internal/scheduler/    Deterministic task scheduling
internal/trigger/      Event triggers and watch conditions
internal/extension/    Capability-token extension boundary
internal/workflow/     Workflow model, executors, checkpoints
internal/tools/        Built-in and dynamic governed tools
internal/memory/       Layered memory engine
internal/governance/   Policy pipeline, approvals, audit
internal/officedoc/    Office document tools
```

## License

See [LICENSE](LICENSE). Parts of the document chunker derive from WeKnora (MIT); attributions in [licenses](licenses/weknora/NOTICE.md).

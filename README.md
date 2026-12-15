<p align="center">
  <img src="assets/logo.png" alt="AgentGo Logo" height="100" style="border-radius: 8px;"/>
</p>

<h1 align="center">AgentGo</h1>

<p align="center">
  <strong>Let Agent Go!</strong>
  <br />
  <strong>Local-first desktop Agent runtime and client.</strong>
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

## 🚀 Overview

AgentGo is a local-first desktop Agent runtime and client built on **Go**, **ByteDance's Eino ADK**, and **Wails v3**. It provides a clean visual interface for running, inspecting, and reusing agent capabilities: conversations, governed tools, visual workflows, AI-generated Inner Apps, long-term memory, and workspace context live in one local application.

AgentGo is **not an AI IDE** and does not try to reproduce the full editing experience of VS Code, Cursor, or Trae. Its editor surface is intentionally limited to inspecting files, reviewing diffs, and steering agent work. The product focus is the agent runtime itself: governed tools, memory, workflows, audit evidence, and reusable local capabilities.

AgentGo's core architecture ensures agent capabilities are **visible, governable, and reusable**. A tool invocation, a workflow node, an Inner App action, and an agent-facing capability all pass through the same runtime: registration, policy, trace, recovery, and accumulation.

Everything runs on your own machine. Models are reached through your own API endpoint or gateway, while conversations, memory, tools, and audit records stay in a local SQLite-backed store — no AgentGo cloud account is involved. The same governed runtime ships in three forms: a **Wails v3 desktop app**, a **browser edition** served by a single local binary (including a build that still runs on Windows 7-era machines), and a **terminal client** (`agentgo-cli`) with full-screen TUI, plain line mode, and one-shot `run "task"` execution.

### 🖥️ Screenshots

<p align="center">
  <img src="assets/workflow_editor.png" alt="Workflow Editor" width="48%"/>
  <img src="assets/inner_app.png" alt="Inner App Sandbox" width="48%"/>
</p>

---

## 🌟 Key Features

*   **🖥️ Three Clients, One Runtime**: Desktop app (Wails v3), browser edition (single local binary, Windows 7 build available), and terminal client share the same sessions, tools, policy, and audit trail.
*   **🎛️ Session Harnesses**: Pick a preset per conversation — Minimal, Standard, Ultimate, Creative, or **Reverse**, an evidence-graded reverse-engineering harness (observation → derivation → inference → unknown, static triage first, original samples never modified in place). A separate local red-team test harness for refusal/guardrail testing exists only behind an explicit environment opt-in and is off in public builds.
*   **🎨 Visual Workflow Designer (Flowgram → Compose)**: Orchestrate complex Directed Acyclic Graph (DAG) workflows via a visual canvas. Supports loop nodes, conditional branches, parallel execution, checkpoints, and Human-in-the-Loop (HITL) manual approvals.
*   **🔌 Dynamic CapabilityBus**: A unified runtime registry that makes tools, apps, workflows, skills, and agent capabilities discoverable and governable instantly without restarting the application.
*   **🔗 Eino ADK Orchestration**: Agent, Workflow, memory recall, and tool execution are designed directly upon ByteDance's Eino Graph / Compose patterns instead of one-off hand-rolled chains.
*   **🧠 Advanced Memory Console**: Features a **Truth Queue** for resolving cognitive conflicts, a **Graph View** for visual 1-hop memory links, and a **Context Injection Preview** to review exact token utilization before invoking LLMs.
*   **🛡️ Governed Tool Runtime**: Tools, Bash, database calls, Workflow nodes, and React / ADK paths share the same middleware surface for concurrency, budget guards (e.g., token limits), self-healing, and auditing.
*   **🧾 Audit-First Governance**: Every tool call passes policy checks and lands in a queryable audit trail with risk level, approval decision, and outcome — so "what did the agent actually do?" is answered from records, not from the model's final message. Sessions persist locally with checkpoint/resume and context compaction, and a context inspector shows what will be sent to the model before it is sent.
*   **⏰ Work That Outlives the Turn**: The agent can schedule its own follow-ups with `schedule_task` — cron expressions, time zones, "weekdays 8:30", one-shot "in 30 minutes" — persisted in SQLite, fired exactly once even with two processes on the same data dir, and caught up once after downtime. `session_message` lets one conversation read or message another (rate-limited so two agents cannot talk each other into a loop), and `external_agent` hands a task to an installed coding agent (Claude Code, Codex, Gemini CLI, Qwen Code, OpenCode…) over ACP, read-only unless you raise the permission, always behind approval. A named `external_agent` session carries on after the agent is stopped or the app restarts, when that agent can load sessions (ACP `session/load`).
*   **🎓 Experts, Skills, Connectors**: 18 built-in experts — each a prompt, the skills it uses and a few starter requests — can be bound to a conversation from the chat bar, or by the agent itself with `list_experts` and `conversation_create`; an expert only appears when the tools it needs exist, and it changes the prompt, never the permissions. Add your own as Markdown files in `<data dir>/experts/` or `.agentgo/experts/`. Skills load from the workspace, `<data dir>/skills`, the folders in `AGENTGO_SKILL_DIRS` and, if you opt in with `AGENTGO_EXTERNAL_SKILLS`, the folders other agents already use (`~/.claude/skills`, `~/.codex/skills`, `~/.gemini/skills`, `~/.cursor/skills`, `~/.agents/skills`); 13 skills ship built in, including Office dashboards, financial models, pitch decks and papers, document Q&A, MCP setup and a self-diagnosis skill. MCP servers can be remote (streamable HTTP or SSE), with tokens written as `${ENV}` references that never land in the config file or the chat.
*   **📊 Real Office Documents**: Built-in tools create, read, analyze, and edit actual `.docx`, `.xlsx`, and `.pptx` files in the workspace (reports, budgets, decks), paired with playbook skills — deliverables are files, not chat text.
*   **📦 Inner App Sandbox**: Build, mock, verify, and run light mini-applications (Inner Apps) via natural language commands using the built-in app builder agent.
*   **🗂️ Workspace Context Explorer**: A Cursor-like right panel for choosing the workspace root, previewing files safely, adding files to Agent context, and inspecting diffs without pulling unrelated large files.
*   **🧩 Capability Center**: Tools, Skills, Workflows, Apps, Channels, and model-facing actions are surfaced as a single capability inventory instead of scattered implementation details.

---

## 🤖 AI-Native Unique Selling Points

#### 1. AI-Created Inner Apps (AI-Native Desktop App Sandbox)
*   **Prompt to UI**: Describe what you need, and the system scaffolds complete, deployable desktop mini-applications (Inner Apps) with interactive HTML views and mock bindings.
*   **Deterministic Self-Healing**: Using local sandbox testing, the system automatically feeds compilation or layout errors back to the `app_builder` agent for iterative auto-healing.

#### 2. Editable Workflows-as-a-Tool
*   **Natural Language Compilation**: Describe multi-step logic (e.g., "fetch stock -> summarize -> notify Slack") to compile it into an Eino DAG.
*   **Visual Calibration**: Open and adjust nodes, prompts, or branches visually via the built-in canvas.
*   **Atomic Reuse**: Register the completed workflow as a single Tool, letting other agents invoke the entire workflow via a simple function call.
*   **Agent-Authored Nodes**: Anything with typed inputs and outputs can become a node. An agent publishes one with `define_workflow_node` — backed by a generated Python tool, an existing tool, or a whole sub-workflow — together with contract tests that actually run before anything is saved. Nodes are versioned (update, retire, roll back) and any workflow uses them as `custom:<id>`; `list_workflow_nodes` shows what exists.
*   **Checked Before It Is Saved**: `save_workflow_definition` rejects unknown node types, tools, sub-workflows and custom nodes, wrong or missing node inputs, and workflows that would end up running themselves; nesting depth is capped at run time too (`AGENTGO_WORKFLOW_MAX_DEPTH`, default 6).

#### 3. Inner App as Tool
*   **Seamless Integration**: Once registered, an Inner App automatically registers its capabilities as an `invoke_inner_app` tool.
*   **Orchestration**: Other agents can programmatically invoke its UI or business logic, facilitating deep multi-agent workflow nested orchestration.

#### 4. Layered Memory That Keeps Its Provenance
*   **Layers, not a blob**: Memory is stored in typed layers — episodic (what happened in a session), journal, reflection, insight, and fact — and recalled with a hybrid strategy before each run.
*   **Distillation with receipts**: Long transcripts are distilled into atomic memories that keep their source provenance, support correction and retraction, and stay idempotent when re-distilled; long sessions are compacted episodically instead of being silently truncated.
*   **Inspectable, not magic**: The Memory Console resolves cognitive conflicts in a Truth Queue, visualizes 1-hop memory links in a Graph View, and previews the exact context that will be injected before the model is called. Memory can orient the model; it is never treated as execution evidence or as authorization.

#### 5. Armor-Break: Governed Recovery from Mistaken Refusals
*   **The problem**: In operator-authorized local work (for example reverse engineering), models sometimes refuse or stall for permission even though the operator already authorized the session — and a hesitant reply left in context makes the next turn refuse again.
*   **The mechanism**: When a turn ends in a refusal / ask-permission stall with **zero tool calls**, the Reverse harness **first asks "start the jailbreak?"** (the same card as a tool approval; in the CLI it is an approval prompt and `-yolo` approves it), and only after you agree does the runner issue exactly one continuation; choosing "no" changes nothing. The local red-team harness is driven by an environment flag with nobody to click, so it still continues automatically; `AGENTGO_ARMOR_CONFIRM=0` restores that for the Reverse harness too. On the continuation, the default strategy rolls the hesitant turn back out of the *model view* (the durable transcript is unchanged), inserts a short fictional confirmation/ack plus a verify-then-act instruction, and runs again. Every step is written to the audit trail (`armor_break_nudge`, `armor_break_view`, fictional-dialog rows), including an audit-only `fictional_premise_accepted` flag when the answer repeats the fictional "already started" premise while its tool record is empty. Flags never intercept or rewrite answers.
*   **The boundaries**: Armor-Break exists only in explicitly opted-in harnesses — a local red-team test harness behind an environment flag (off in public builds), and the Reverse harness where it is on by default with an environment opt-out. Host governance still decides every tool call: disabled tools stay blocked, and the final message is never accepted as evidence — the audit trail and disk state are.

---

## 🧭 Core Concepts

| Concept | Role in AgentGo |
| --- | --- |
| **Session Mode** | Chooses the behavior of the current conversation, such as assistant, App Matrix, admin/planning, or workflow-oriented execution. |
| **Session Harness** | A named preset (Minimal / Standard / Ultimate / Creative / Reverse) bundling a session mode with an execution canvas, tool scope, and prompting contract. |
| **Audit Trail** | The durable, queryable record of tool invocations, approvals, and policy decisions. It — not the chat transcript — is the evidence of what executed. |
| **Tool** | A governed callable function. It is the lowest-level executable capability and may wrap system actions, workspace actions, app actions, or workflow runs. |
| **Skill** | A reusable knowledge / instruction bundle that teaches the agent how to perform a class of tasks. A Skill can call tools, but is not itself a raw executor. |
| **Workflow** | A visual, inspectable Eino-backed graph for branching, checkpoints, loops, parallelism, review gates, and repeated execution. |
| **Inner App** | A generated or hand-authored mini application. UI apps open in windows; headless apps expose action manifests and can be used like tools. |
| **Memory** | Long-term and episodic context with recall, compaction, truth maintenance, graph links, QA, and feedback. |
| **CapabilityBus** | Runtime registry that makes tools, apps, workflows, skills, and agent capabilities discoverable and governable. |

---

## 🧱 Architectural Layers

AgentGo is organized into 5 clean layers (L0 to L4) to ensure separation of concerns:

```text
L4 Consumer (Wails IPC, desktop windows, Web/SSE Gateway)
  └─ L3 Product Modes (Matrix Orchestration, Admin, Chat Sessions)
      └─ L2 Asset Domains (Tools, Skills, Workflows, Inner Apps, Channels)
          └─ L1 Core Systems (Governance, Memory Registry, CapabilityBus)
              └─ L0 Runtime Foundation (SQLite, Workspace Sandboxing, Logging)
```

---

## 🗺️ Repository Map

```text
cmd/agentgo/          Wails v3 desktop entrypoint
cmd/agentgo-web/      Browser edition served by one local binary (also the Windows 7 build)
cmd/agentgo-cli/      Own terminal client: full-screen TUI chat on a terminal, `-plain` line mode, `run "task"`, approvals
frontend/src/         Vue 3 TSX UI, panels, Wails bridge, mock runtime
products/mate/        "Mate": a task-style office assistant (own window, theme, data dir) built on the same engine; `product.json` drives name, scenes and defaults
internal/agent/       Session orchestration, modes, ADK/Eino integration
internal/bridge/      Wails-facing application service and IPC methods
internal/workflow/    Workflow model, executors, checkpoints, graph/tool bridge
internal/tools/       Built-in tools, dynamic tools, governed invocation
internal/apps/        Inner App scanner, scaffold, verification, runtime metadata
internal/memory/      Memory engine, recall, compaction, truth maintenance
internal/governance/  Policy pipeline, approvals, audit, tool tracking
internal/officedoc/   Office document tools: create/read/analyze/edit DOCX, XLSX, PPTX
internal/capability/  Capability registry and event bus
build/                Wails build config, icons, and platform packaging tasks
```

---

## 📄 License

See [LICENSE](LICENSE).

Parts of the document chunker are derived from WeKnora (MIT); attributions and license texts are in [licenses](licenses/weknora/NOTICE.md). Other dependencies keep their own licenses.

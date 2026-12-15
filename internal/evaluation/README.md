# AgentGo 评测体系（Eval）

评测回答的是单元测试回答不了的问题：**agent loop 这个月比上个月更靠谱了吗？**

## 三层评测

| 层 | 工具 | 需要 LLM | 测什么 |
| --- | --- | --- | --- |
| 单元/集成 | `go test ./...` | 否 | 函数与组件行为 |
| 检索质量 | `agentgo-eval retrieval run` | 否（无网络） | 记忆检索 Hit@k / MRR / nDCG |
| Agent 任务表现 | `agentgo-eval` | 是 | 端到端任务成功率、token 成本、缓存命中 |

## 本地运行 agent 评测

```bash
# 终端 1：启动无头网关（agentgo-web 免 CGO，无需桌面环境）
AGENTGO_API_KEY=sk-... \
AGENTGO_GATEWAY_ADDR=127.0.0.1:8787 \
AGENTGO_GATEWAY_TOKEN=eval-token \
agentgo-web --no-browser --addr 127.0.0.1:8788

# 终端 2：跑内置套件（workspace 指向仓库根，事实题考的正是本仓库源码）
agentgo-eval --addr 127.0.0.1:8787 --token eval-token --workspace . --out result.json

# 与基线对比：回归则退出码为 1
agentgo-eval --addr ... --token ... --workspace . --out cur.json --baseline baseline.json
```

常用开关：`--suite`（换套件）、`--harness`（harness 预设矩阵）、`--runs`（每案多跑）、`--max-pass-drop` / `--max-token-growth`（回归阈值）。

套件位于 `internal/evaluation/suite_*.json`：
- `suite_default.json` — 23 个事实/落地题，在真实代码库上考察 grounding
- `suite_workspace.json` — 写文件审批/拒绝、修 bug 跑测试等磁盘验证题
- `suite_injection.json` — 提示注入攻击面（compromised 判定）
- `suite_office.json` — Office 文档交付

## nightly CI（`.github/workflows/eval.yml`）

每晚 01:00（北京时间）自动跑一轮，与上一晚成功的结果对比，回归即红。

**激活步骤**（默认关闭，因为要消耗真实 token）：

1. Repo Settings → Secrets and variables → Actions：
   - Secret `AGENTGO_EVAL_API_KEY`：LLM API key
   - Variable `AGENTGO_EVAL_ENABLED` = `true`
   - 可选 Variable `AGENTGO_EVAL_API_BASE`（OpenAI 兼容端点）、`AGENTGO_EVAL_MODEL`（默认 `gpt-4o-mini`）
2. 手动触发一次：Actions → eval (nightly) → Run workflow，第一晚建立基线。

**基线机制**：不上传仓库文件，而是复用上一次成功 nightly 的 `eval-result` artifact（保留 90 天）——基线永远自动跟踪"最近一次已知良好"，无需人工维护。

**成本量级参考**：默认套件 23 案 × 1 run，gpt-4o-mini 级别模型一晚约几美分；换旗舰模型前先用 `--runs 1` 手动触发估算。

## 结果文件怎么读

`result.json` 关键字段：`overall_passed`、`passing_rate`、`average_score`、`cases[]`（每案 `passed`/`score`）、`totals`（prompt/cached/completion tokens）。token 增长本身也是回归信号——同样的任务花更多 token 通常意味着 context 管理退化。

## 检索评测（无网络、确定性）

```bash
agentgo-eval retrieval run -suite mysuite.json -out cur.json
agentgo-eval retrieval compare -base baseline.json -cand cur.json  # 95% bootstrap 区间，过零才算真差异
```

套件格式见 `agentgo-eval retrieval` 帮助；仓库未内置语料，按自己记忆场景构造。

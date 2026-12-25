# AgentGo 架构说明

> 面向维护者：本文说明 AgentGo 的分层、边界与跨端契约。
> 分层与硬规则由 `internal/arch` 的守卫测试强制执行；本文与测试不一致时以测试为准，并回来改文档。

---

## 1. 一个运行时，三种外壳

后端只有一套运行时（`internal/bridge` 的 `AppService` + `Runtime`），三种外壳共用它：

| 外壳 | 入口 | 传输 |
| :--- | :--- | :--- |
| 桌面端 | `cmd/agentgo`（Wails v3） | Wails 绑定 + 窗口事件 |
| 浏览器版 | `cmd/agentgo-web`（`-tags web`） | `internal/webshell`：HTTP + SSE 复刻 Wails 运行时 |
| 终端 | `cmd/agentgo-cli`、`internal/tui` | 直接调用 `bridge.AppService` |

外壳只做协议适配：事件经 `internal/bridge/events.go` 的 `EventSink` 分发，桌面窗口与浏览器标签页收到的是同一份 `engine:event`、`a2ui:render`、`approval:*` 等载荷。

---

## 2. 分层模型（L0–L6）

层定义在 `internal/arch/layers.go`（`PackageLayer`）。规则只有一条：**依赖只能向下，不能向上**。

| 层 | 定位 | 代表包 |
| :--- | :--- | :--- |
| L0 Foundation | 运行时脊柱：存储、会话、工作区、配置 | `db` `sessions` `workspace` `projects` `config` `applog` `plugin` `processutil` |
| L1 Systems | 跨领域系统能力 | `governance` `memory` `capability` `gateway` `sandbox` `checkpoint` `engine` `audio` `im` |
| L2 Assets | 可替换的资产：工具、技能、工作流、应用 | `tools` `skills` `workflow` `apps` `experts` `taskhub` `declaredtool` `extpack` |
| L3 Modes | 智能体编排 | `agent`（ADK、模式与画布、上下文装配） |
| L4 Kernel | 各入口共享的内核服务 | `core`（transcript、run tracker、运行日志） |
| L5 Consumer | 协议适配与运行时装配 | `bridge` `acp` `cli` `tui` `webshell` `mcpagent` |
| L6 CMD | 可执行入口 | `cmd/*` |

守卫测试：

- `TestNoUpwardInternalImports`：低层导入高层即失败。
- `TestEveryInternalPackageRegistered`：`internal/` 下新增包必须登记进 `arch.PackageLayer`。
- `TestArchPackageOnlyStdlib`：`internal/arch` 自身只依赖标准库。

---

## 3. 硬规则（失败即红灯）

| 规则 | 守卫测试 | 含义 |
| :--- | :--- | :--- |
| 只有装配层与入口能导入 `bridge` | `TestHardRules`（`arch.BridgeImporters`） | 列出的目录之外导入 `internal/bridge` 即失败 |
| 入口只能导入清单内的包 | `TestCMDOnlyImportsBridge`（`arch.CMDAllowedImports`） | 新增一个导入是一次决策，不是习惯 |
| 资产包不得导入 `agent` | `TestHardRules` | `apps` / `workflow` / `tools` 不能反向依赖编排 |
| 具体插件只能由装配层点名 | `TestConcretePluginsAreOnlyReachedThroughTheAssembly` | `codetools`、`officedoc`、`docchunk`、`rekit` 等必须可替换 |
| 宿主与契约包只依赖标准库 | `TestHostAndContractPackagesImportOnlyTheStdlib` | `plugin`、`engine`、`shellcmd` 是契约 |
| 插件构造不依赖 `AppService` | `TestPluginConstructorsDoNotDependOnAppService` | 插件拿服务，不拿外壳 |
| `AGENTGO_*` 只在 `internal/config` 出现 | `TestAgentgoEnvIsOnlyNamedInConfig` | 配置面只有一个读点 |
| 启动子进程必须隐藏控制台 | `TestEveryProcessSpawnHidesItsConsoleWindow` | 桌面端不得闪黑框 |
| 不得导入 vendored 的 agent 代码 | `TestNoVendoredAgentCodeIsImported` | `third_party/` 只作参考，不参与构建 |

---

## 4. 本轮合并后的关键契约

### 4.1 会话历史：单一来源 + 宿主行镜像

- **模型侧历史只有一个来源**：`chat_context_events`（`internal/sessions/context_events.go`），由
  `internal/agent/runtime_session_store.go` 的 `runtimeSessionStore` 以 `adk.SessionStore` 契约读写。
  `chat_messages` 只是 UI 的 transcript（`runtime_session_store.go` 原文注释：*Chat messages remain a UI
  transcript only*）。首次运行把 transcript 整体导入为一条 `messages_replaced` 事件（`bootstrap`）。
- **scope 固定**：scope 在 `newRuntimeSessionStore` 构造时一次算出
  `sessions.ContextScope(workspaceRoot)`（`eino-v1:<sha256(绝对路径)前 16 字节>`），写入与读取都用它。
  运行期间不再随当前工作区漂移；同一会话的历史不会分裂到两个 scope。
- **宿主行镜像**：回滚提示、看门狗报告、后台任务通知这类"人看得见、模型也该看见"的行，经
  `Runner.AppendConversationLine` 写进同一份日志（`internal/agent/conversation_mirror.go`），
  不另建旁路历史。
- **忙时排队**：一轮正在跑（`runControl.IsRunning`）时直接追加会插在 assistant 工具调用与结果之间，
  供应方会拒绝。因此忙时入队，等这一轮收尾再按序落盘。
- **暂停排队**：本轮以审批暂停结束（`finishTurnMirror` 看到 `PendingApproval`）时标记 `suspended`，
  续跑结束前同样不追加；用户拒绝审批或丢弃提问（`EndPausedTurn`）后立即放行。
- **失败与幂等**：落盘失败的行留在队首，下一轮用同一 `event id` 重试，命中 `ErrContextEventExists` 视为成功。
- **可观测**：`MirrorFailures` 计入 IDE 状态的 `transcript_mirror_failures`，`QueuedConversationLines`
  给出仍在排队的行数。

### 4.2 同会话 single-flight

- `internal/bridge/session_lifecycle.go` 的 `turnGate` 用 `session id -> run id` 表达"一个会话同时只有一轮"。
  id 统一经 `cleanRunSessionID` 去掉 `agentic:` 前缀。
- **早退**：`RunEngine` 在起 goroutine 之前就判断，返回
  `{success:false, busy:true, holder_run_id, error}`，调用方立刻知道，不会拿到一个永远没有输出的 run id。
- **汇聚点**：`runEngineTurn` 里 `beginTurn` 失败即 `refuseBusyTurn`——桌面 IPC、gateway、ACP、IM 都在此收口。
  拒绝只发**一个** `done`（payload 带 `reason:"busy"`、`error`、`holder_run_id`），不写 transcript、不落运行日志。
- **兜底**：续跑（resume leg）不占 gate，改由 `sessionBusy` 从 `AgentRunner` 与 `engineRouter` 两侧查询。
- 不同会话互不影响；同一会话上一轮结束后即可接下一轮。

### 4.3 删除会话：取消与清理语义

`DeleteSession` / `DeleteSessionsBatch` / `DeleteOtherSessions` / `DeleteSessionsByTitle` 走同一套语义：

- **两个事实分别返回**：`cancelled` 表示停止信号已投递，`stopped` 表示运行确实已经退出。
  `stopSession` 在 `sessionStopWait`（2s）内轮询 `sessionBusy`；超时则 `stopped=false`——仍然删行，
  但不会谎称"已经没有输出"。
- **批量**：`stopSessions` 先给所有会话发信号，再统一等一次，避免按会话逐个付超时。
- **顺序**：先停 → `forgetSession` → 删行。
- **`forgetSession` 清理会话在行之外留下的东西**：等待决策的暂停（`pending`）、待批审批
  （`ExpirePendingForSession`）、可续跑的 checkpoint、后台任务（`CancelBySession`）、
  镜像队列与暂停标记（`runner.ForgetSession`）。
- **迟到输出必须被丢弃**：`runtimeSessionStore.ForgetSession` 打墓碑，之后的事件写入变空操作
  （`AppendEvents` / `appendConversationLine`）；`runEngineTurn` 结束前还用 `sessionGone` 复查会话行，
  已删则整轮结果不提交（不写 transcript、不写 `done`、不写记忆）。
- **返回形态**：单条 `{success, id, cancelled, stopped}`；批量另加 `deleted`，并用
  `deletesAllStopped` 把逐会话结果归并成一个布尔。

### 4.4 分页 API

| 方法 | 参数 | 语义 |
| :--- | :--- | :--- |
| `ListSessionsPage` | `offset, limit` | 会话按更新时间倒序分页；返回 `sessions/total/offset/limit/has_more` |
| `GetSessionMessagesPage` | `sessionID, offset, limit` | transcript 分页；`offset` 从**最新**一条往回数，页内仍按时间正序 |

- `normalizePage` 把负 `offset` 归零、`limit<=0` 取默认值（会话 100，消息 200）。
- `total` 是全量条数，`has_more=offset+len(rows) < total`，客户端不必再探一次。
- 不分页的老入口保留：`ListSessions`（最多 100）、`GetSessionMessages`（最多 200，返回 `count`）。
  分页方法已进入 IPC 清单，前端接入时以清单为准。

### 4.5 事件回放与 `stream:resync`

- **两套序号，不能混用**：实时 `engine:event.seq` 是进程级投递序号（`AppService.desktopEventSeq`）；
  回放的 `seq` 是 `chat_run_events` 里按会话持久化的序号。回放游标只能来自回放结果。
- **持久运行日志**：`internal/sessions/run_events.go` 的 `chat_run_events` 只记录耐久事实
  （`status/tool_call/tool_result/file_change/approval_request/error/done`），流式 delta 不落盘。
  `done` 是唯一提交点：它写入时，最终消息已经在 transcript 里。
- **补齐**：`GetRunEvents(sessionID, afterSeq, limit)` 返回 `events` 与 `run`（`LastRunState`），
  单次上限 `maxRunEventList=1000`。
- **web 外壳**：`internal/webshell/hub.go` 给每帧编号（SSE `id:`），断线用 `Last-Event-ID` 补发；
  历史窗口 `hubHistory=4096`，单标签页缓冲 `subscriberBuffer=8192`，跟不上就断开重连。
  缺口比历史更老时先发 `stream:resync`（不带 `id`，payload 含 `after_seq`/`oldest_seq`/`reason:"history_gap"`）。
- **前端**：`frontend/src/shared/runtime-client.ts` 发现实时 seq 跳号就缓冲并按会话调 `GetRunEvents` 补齐，
  按"事实标识"去重后放行；回放的 `done` 只把会话标记为需重读（`event.replayed`），以库里的 transcript 为准。
  `frontend/src/stores/useChat.ts` 收到 `stream:resync` 时重读消息，并用运行日志判断这一轮是否已收尾。

### 4.6 IPC manifest 作为契约

- `frontend/src/shared/ipc/ipc-manifest.json` 由 Go 反射生成：`methods`（参数形状、返回形状、动态 map 的
  key 上界）、`events`、`jsonParams`、`enums`。**唯一事实来源是 `AppService` 的真实签名。**
- `TestIPCManifestIsUpToDate` 在清单过期时失败；重新生成用
  `go test ./internal/bridge -run TestIPCManifestIsUpToDate -update-ipc`。

- 前端 `frontend/scripts/ipc-callsites.test.cjs` 用这份清单逐个核对每个 `wailsCall*` / `extensionCall`
  调用点的方法名、实参个数与类型——`wailsCallRaw` 是松类型入口，只有静态对拍能在构建期抓住线上形状不符。
- 手写契约 `frontend/src/shared/ipc/contract.ts` 与 Go 签名由 `internal/bridge/ipc_contract_test.go` 对拍，
  且禁止 variadic（Wails 绑定把 `...T` 当 `[]T` 解析，无法表达"可选参数"）。
- 结论：改 IPC 签名 = 改契约，必须同步重新生成清单并让前端测试通过。

### 4.7 团队成员：智能体、应用与工具

团队名册里的成员有三种，都存在子智能体库（`SubagentRegistry`）里，由 `kind` 区分。

**字段语义**

| 字段 | 智能体成员 | 应用成员 | 工具成员 |
|---|---|---|---|
| `kind` | 空 | `app` |
| `app` | 空 | 已注册的进程应用名 |
| `action` | 空 | 该应用在 `agentgo-app.json` 里声明的一个动作 | 空 |
| `tool` | 空 | 空 | 宿主注册表里的一个工具名（含扩展注册的，如 `data_fetch`） |
| `args` | 空 | 默认请求字段（JSON 对象），派活的 task 里的同名字段覆盖它 | 默认工具参数，覆盖规则相同 |
| `system_prompt` | 成员的做事方式 | 仅作说明文字，不参与运行 | 同应用成员 |

**数据流（应用成员）**

1. 团队助理 `invoke_subagent` 派活，task 必须是一个 JSON 对象；不是就直接报错回给助理，不调用应用。
2. 子运行里的"模型"是脚本化的（不访问语言模型）：第一步发出一次真实的 `invoke_app_capability` 工具调用，
   第二步把工具结果原样作为成员的交回内容。判断"调用已回来"按消息顺序，不看最后一条（宿主会在工具结果后追加上下文消息）。
3. 因为走的是真实工具调用，治理中间件照常生效：会改东西的动作停下来等用户批准，批准后不经模型续跑。
4. 应用成员没有自己的对话，不生成成员专家文件，名册里带「【应用 · task 只写 JSON 请求】」标记，页面上不可点开。

**工具成员**走同一条脚本化路径，只是第一步调用的是 `tool` 指向的工具本身，task 就是它的参数。
工具以自己的身份被调用，所以它内部的登记原样发生：某个扩展的 `data_fetch` 与 `data_query` 共用同一个取数函数，
取到的数字进同一个证据池，`data_report` 照样据此核对通报里的数字；证据规则只在这一处定义，成员入口不另开通道。
工具成员可由人在团队页添加，也可由团队助理用 `team_profile` 的 `add_tool_member` 添加（与 `add_app_member` 共用同一个落库函数）。
扩展包的 `subagents` 条目同样可以声明 `kind`（`app`/`tool`）、`app`、`action`、`tool`、`args`，此时不需要 `system_prompt`，
装包时按同一规范化落库。

**`add_app_member` 治理规则**（`team_profile` 的动作）

- 只改名册，不执行应用：应用必须已存在，动作必须在它声明的 `exports` 里，否则拒绝。
- 写入后从库里回读确认；同名且是应用成员则更新，同名但是智能体成员则拒绝，不会静默改种类。
- `add_tool_member` 同理：工具必须已注册；`invoke_subagent`、`run_task_graph`、`team_profile` 不能做成员
  （它们会再派活或改名册）；成员以工具自己的身份调用，会改东西的工具仍照常询问用户。
- 本身不要求用户批准；建应用（`scaffold_process_app`）、启动（`start_process_app`）、会改东西的动作调用，
  仍按各自的治理规则询问。

---

## 5. 验证

```bash
go build -tags web ./cmd/agentgo-web
go build -tags web ./cmd/agentgo-cli
go test ./internal/arch/... ./internal/governance/...   # 快速子集
go test -timeout 30m ./...                              # 全量
cd frontend && npm ci && npm run typecheck && npm test && npm run build
```

桌面端需要 CGO、GTK/WebKit、`wails3` 与 `task`；纯 Go 路径与前端构建不需要。

---

## 6. 相关文档

- [docs/kernel-plugin-consensus.md](docs/kernel-plugin-consensus.md)：内核与插件的边界共识、协议 v1。
- `plan.md`：阶段性施工计划与模块边界。
- `README_zh-CN.md` / `README.md`：产品定位与上手。

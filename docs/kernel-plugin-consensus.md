# 内核与插件共识（kernel / plugin consensus）

> 这份文档记录 AgentGo 内核与插件之间的边界共识，以及由此导出的协议。
> 代码按节引用它：`internal/engine/content.go` 与 `internal/engine/types.go` 引 §4，
> `internal/audio/audio.go` 引 §3，`internal/bridge` 的三处守卫测试引 §9。
> 改边界先改这里，再改代码；本文与代码不一致时，以本文解释"为什么"，以代码解释"是什么"。

---

## 1. 适用范围

适用于"内核 + 可替换能力"这条分界：什么必须在核内、什么必须是插件、两者之间的线上形状（协议 v1）、
以及插件的生命周期与装配规则。不涉及产品形态、UI 布局与模型供应商选择。

## 2. 边界原则

1. **内核只保留插件之间无法协商的东西**：一次运行的生命周期、取消与中断的先后、持久化与治理裁决、
   事件与协议的形状。凡是"可以换一种实现"的能力，都是插件。
2. **协议在内核，实现不在内核**：`internal/engine`（运行契约）与 `internal/plugin`（宿主契约）
   只依赖标准库；任何具体实现都不得被它们导入。
3. **插件由装配层点名**：`internal/bridge` 是唯一装配点。资产包与内核包都不得直接导入具体插件，
   由 `TestConcretePluginsAreOnlyReachedThroughTheAssembly` 守卫——否则"可替换"只是说法。
4. **贡献皆可回收**：插件通过 `Context.Contribute` / `Context.Effect` 注册的一切，都在停止或重载时释放；
   没有"注册了但收不回"的入口。

## 3. 音频：VAD / ASR / TTS 是插件

`internal/audio` 只定义帧、事件与取消契约，**不做任何信号处理**：VAD、ASR、TTS 都是插件。
核内留下的是插件之间无法自行协调的那一件事——用户开口时谁停。

打断（barge-in）的固定顺序：

```
麦克风帧 → ASR 插件（partial 文本） → 内核发现"正在播报时用户开口"
        → AudioControl.Interrupt → engine.Router.Interrupt：取消本轮 ctx，且恰好发出一个 engine.EventInterrupted
        → TTS 插件因 ctx 取消而停止，通道不再渲染
        → 最终 ASR 文本成为下一轮的输入
```

约束：

- `engine.EventInterrupted` 不是终止事件：本轮仍然只以**唯一一个** `done` 收尾。
- `internal/audio` 保持仅标准库，不得导入 `internal/bridge`。
- 大块音频按帧或按引用传递，绝不内联进 `engine.ContentBlock`（见 §4）。

## 4. 协议 v1（ContentBlock 与 EventType）

### 4.1 ContentBlock

消息内容的交换单位是 `engine.ContentBlock{type, text, media, data}`：

| `type` | 语义 |
| :--- | :--- |
| `text` | 纯文本 |
| `image` / `audio` / `file` | 媒体，必须带 `media.uri` 或 `media.hash` |
| `card` | 宿主渲染的结构化数据（`data.kind` 指明卡片 schema），**不是插件 UI 代码** |
| `tool_call` / `tool_result` / `thinking` | 工具与推理内容 |

规则：

1. **只增不改不删**：`BlockType` 与 `EventType` 的取值只能新增；消费方遇到不认识的类型/事件必须忽略并原样透传。
2. **大载荷走引用**：`text`/`data` 超过 `MaxInlineBlockBytes`（256 KiB）即校验失败；媒体用 `MediaRef` 指向
   文件或 blob，禁止内联 base64 与 `data:` URI。
3. **`blocks` 权威**：`RunRequest.Blocks` 存在时以它为准，`NormalizeRequest` 会补齐 `input`/`images`；
   没有 `blocks` 时由 `input`/`images` 反向构造。新代码写 `blocks`，旧引擎读 `input`。
4. 新增模态必须先加 `BlockType`/`EventType`，再改消费方；内核不因不认识而报错。

### 4.2 Event 流

一次运行的事件类型：`status` `token` `reasoning` `tool_call` `tool_result` `file_change`
`approval_request` `error` `done`，以及 v1 新增的 `audio_chunk` `card` `interrupted`
`input_transcript` `notice`。

- **`done` 每轮恰好一个**，且是唯一终止事件；续跑、打断、进度提示都不额外发终止事件。
- `interrupted` 表示用户打断或取消，之后仍有一个 `done`。
- `notice` 用于"用户该看见但既不是回答也不是失败"的事（例如模型调用重试中）。

## 5. 传输与已删除的旧通道

现在只有**一条**进度流：`engine:event`（载荷是 `engine.Event`）。发送与停止的入口：

| 用途 | 入口 |
| :--- | :--- |
| 异步发起一轮 | `RunEngine(engineID, sessionID, input, images)` → `run_id` |
| 同步发起一轮（无头/MCP） | `RunEngineSync(...) → engine.RunResult` |
| 停止 | `CancelEngineRun(runID)` / `CancelEngineSession(sessionID)` |
| 中途引导 | `SteerSession(sessionID, instruction)`，结果以 `chat:steered` 告知 |
| 旧同步入口（仍在清单里） | `SendMessage` / `SendMessageWithSession` → `SendMessageResult`，内部同样走 `runEngineTurn` |
| 审批决策 | `ResolveApproval`（等待续跑）/ `ResolveApprovalAsync`（只等决策，续跑在后台） |
| 续跑 | 由审批流内部驱动，产出同一份 `engine:event` |

**已删除、不得再被引用为现状**：

- `chat:chunk` 与 `chat:done`：旧的分块/结束事件。增量文本现在走 `engine:event` 的 `token`，
  终止统一为 `engine.EventDone`；本轮耗时在 `done.payload.elapsed_ms`，续跑在 `done.payload.resume=true`。
- `SendMessageStream`：旧的流式发送入口。流式能力不是独立方法，而是 `RunEngine` 或 `RunEngineSync`
  配一个 `engine.EventSink`。

仍在用的事件名以 `frontend/src/shared/ipc/ipc-manifest.json` 的 `events` 为准
（`a2ui:render`、`approval:pending`、`chat:error`、`chat:paused`、`chat:steered`、`stream:resync` 等）；
清单里没有的名字即不是契约。

## 6. 插件宿主契约

`plugin.Plugin{Name, Provides, Inject, Optional, Apply, Protected}` 是全部契约：

- **依赖即顺序**：宿主按 `Provides`/`Inject` 排序启动；`Inject` 缺失 → `Skipped`（带 `Missing` 列表），
  `Optional` 缺失不阻塞但仍参与级联。
- **只能用声明过的服务**：`Context.Provide` 要求该服务在 `Provides` 里，`Context.Service` 要求它在
  `Inject`/`Optional` 里，否则直接报错。
- **`Protected` 不可停用**：受保护插件不能被停止、重载或禁用（`ErrProtected`），也不被级联带走。
- **清单只选配，不加载代码**：`<数据目录>/plugins.json`（`plugin.Manifest`）只决定"这批插件里启用哪些、
  各自什么设置"；文件版本号用于未来迁移，未知键忽略，损坏的文件是错误而不是空清单。
- **事件中间件**：`Handler(payload, next)` 按优先级串行，调用 `next` 继续、不调即短路；
  重复调用 `next` 返回 `ErrNextTwice`。

## 7. 装配

`internal/bridge` 的 `runtime_boot.go` 插件树就是"这个发行版由什么组成"的唯一答案：
它按 `Provides`/`Inject` 声明服务名，插件只拿到自己声明的服务。给插件加一个能力 = 改这里，
而不是让插件反向导入内核包。

## 8. 决策记录

- **A. 协议以引擎契约为界**：`engine` 包不导入 `bridge`，也不认识治理、记忆、工作区的具体类型；
  需要跨界的字段用 `any`/`map` 透传，由 `bridge` 负责装填。
- **B. `Protected` 是显式白名单**：受保护插件集合写死在 `internal/bridge/runtime_boot_test.go` 的
  `coreRuntimePlugins` 里，新增一项必须先改这张表并写明理由——"运行时离不开什么"是一次决策，不是默认值。
- **C. 具体插件只在装配层被点名**：见 §2 第 3 条，由 arch 守卫测试强制。
- **D. 插件构造不依赖外壳**：`Apply` 收到的是 `*plugin.Context` 与服务，不是 `AppService`；
  这条也由 arch 守卫测试强制，避免插件与桌面外壳焊死。
- **E. 迁移以守卫测试代替约定**：任何"必须保持一致"的表（工具可见性、风险级别、受保护集合）
  都用测试固化，而不是写在文档里靠人记。

## 9. 落地顺序与教训

**phase 0（已完成）：工具目录单一事实源。**
工具的名字、可见性、风险级别、是否改文件曾分散在 `tools.staticToolNames`、
`agent.SessionMode.StaticToolAllowlist`、`governance.defaultRiskTable` 与能力总线默认值四张表里，
它们能对上只是因为有人记得四处都改。现在每处一致性都由 `internal/bridge/tool_catalog_guard_test.go`
的守卫测试盯着——在一处加工具、忘了另一处，红灯出现在提交前。

**phase 1：协议 v1（§4）。** 先加 `BlockType`/`EventType` 与校验，再逐端切换；旧字段保留为派生视图。

**phase 2：音频边界（§3）。** 内核只落取消与打断契约，VAD/ASR/TTS 以插件接入。

**phase 3：删除旧通道（§5）。** `chat:chunk`/`chat:done`/`SendMessageStream` 已删除；
新增进度一律走 `engine:event`，不要因为"某端方便"再开第二条流。

教训：

1. **风险表曾经各自为政**：同一次工具调用在不同表里可以有不同风险级别，而没人能说出哪张是权威的。
   这是 phase 0 的直接起因。
2. **名字表齐了不等于模型看得到**：首轮工具清单曾经缺 `execute_bash`，四张表却彼此一致——
   所以 `internal/bridge/first_turn_tools_test.go` 直接断言模型真实拿到的列表，而不是断言表。
3. **协议靠"兼容期"活不长**：双写/双发只会让两端都停在旧形状；一次删干净，让编译器和清单测试报错。

## 10. 变更规则

1. 新增能力：先判断是"插件"还是"核内契约"（§2），再动代码。
2. 改协议：只增不改（§4），并同步 `ipc-manifest.json` 与前端清单测试（见 `ARCHITECTURE.md` §4.6）。
3. 改本节任何一条边界：在本文件留下决策记录（§8），而不是只留在提交信息里。
4. 删除旧通道：先删调用方，再删实现，最后删文档里的"仍在用"表述（§5 是范例）。

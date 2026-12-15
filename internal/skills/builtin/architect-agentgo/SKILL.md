# architect-agentgo

AgentGo 是 Go 的单进程运行时 + 三个消费者（Wails 桌面、浏览器版、TUI）。
决定代码位置的唯一依据是**这段代码服务于谁**，不是"放在这里跑得通"。

## 判断顺序

```
这段代码是给用户看的东西（渲染、布局、交互）？
  └─ 是 → frontend/src/          （Vue 组件，不碰 Node/Go）

它是不是"某个前端要调用的一个动作"（读写会话、切工作区、审批）？
  └─ 是 → internal/bridge/       （IPC 面，唯一入口）

它是不是"一次对话该怎么跑"（提示词、中间件、模式、上下文压缩）？
  └─ 是 → internal/agent/

它是不是"某个具体能力"（读文件、跑命令、开浏览器、做文档）？
  └─ 是 → internal/tools/  (工具实现)
          internal/officedoc/ internal/browsercontrol/ …（按领域分）

它是不是"这次调用能不能做"（风险、审批、参数放行）？
  └─ 是 → internal/governance/

它是不是"跨多次对话保留的东西"（记忆、定时任务、会话历史）？
  └─ 是 → internal/memory/ internal/scheduler/ internal/sessions/

它是不是"基础设施"（SQLite、路径、进程、日志）？
  └─ 是 → internal/db/ internal/workspace/ internal/shellcmd/ internal/applog/
```

**跨层调用禁止**：`tools` 不能 import `bridge`；`governance` 不依赖任何具体工具包
（它只看工具声明的 traits）；`memory` 不 import `agent`。

## 五个包的真实职责（最容易放错的）

| 包 | 它管什么 | 它不管什么 |
| --- | --- | --- |
| `bridge` | 13k 行的 IPC 面：会话、工作区、审批、记忆、诊断、授权。**所有外部调用从这里进** | 不写业务逻辑，只做参数校验和转调 |
| `agent` | 一次运行的编排：系统提示词、ADK 构建、中间件链、模式（profile × canvas）、上下文压缩、装甲/影子 | 不实现工具，不直接读写数据库 |
| `tools` | 工具实现 + 注册 + 声明（`Declare(Spec{...})`：是否静态可见、是否改文件、风险级） | 不决定能不能调（那是 governance） |
| `governance` | 四层：档位(strict/balanced/open) → 操作面(surface) → 本轮安全网(turn net) → 灰度/自证。审批队列、审计、参数规则 | 不 import 具体工具包，靠 traits 判定 |
| `coderuntime` | 文件工具的唯一实现（view/write/edit/multiedit + journal + dry_run） | `codetools` 只做适配，别在两处实现同一件事 |

## 要加一个能力时，按这个顺序改

1. **工具实现** `internal/tools/<name>.go`（或领域包）
2. **声明**：`Declare(Spec{Name, Source, Static, Mutating, Risk})`
   - `Static: true` 只在"模型不知道就不会去搜"时用（`schedule_task`、`computer_use` 是这样）
   - `Mutating: true` 必须同时想清楚"它写的是不是工作区文件"——写别处的（如 `notify_preferences` 写自己的配置）不能被本轮安全网放过
3. **风险级**：内置工具写进 `governance/control_policy.go` 的 `builtinToolFacts`（一行同时给出风险级和它属于哪一类：hostExecution / toolMutation / workspaceMutation / delegation / alwaysApprove，风险表与这些列表都从它派生）；插件工具由 `Declare` 声明
4. **操作面**：确认 `governance/surface.go` 的 `SurfaceOf` 会把它分到正确的面；分类错会影响整个面的审批策略
5. **模式可见性** `internal/agent/mode_policy.go` 的 `StaticToolAllowlist` / `AllowsDynamicTool`；最终“直接可见 / 可搜索 / 隐藏”由 `agent/tool_visibility.go` 的 `toolAccess` 统一判定。不要在 code mode、unknown-tool fallback 或首轮 schema 里另写一份白名单。
6. **IPC（如果前端要用）** `internal/bridge/` + `frontend/src/shared/ipc/contract.ts` + mock
7. **测试**：见 `testing-agentgo`

## 三条不能破的边界

**1. 治理的底线不能被配置绕过。**
操作面（surface）只能改变"要不要问"，不能把 `BlockedTools` 里的工具变成可运行；
`alwaysApproveTools` 是第二道底线，`hostShell: open` 也不能让命令不问。
加任何新开关前先读 `governance/surface.go` 顶部那段注释。

**2. 文件工具只有一份实现。**
`coderuntime/fs_*.go` 是唯一实现，`codetools` 是适配层。
要加 `dry_run`、原子写、秘密守卫这类行为，改 `coderuntime`，不要在两处各写一遍。

**3. 三个前端共用一个引擎。**
桌面、浏览器版、TUI 都走 `internal/bridge`。
新增 IPC 必须同时更新：`frontend/src/shared/ipc/contract.ts`、
`frontend/src/shared/ipc/mock/call.ts`（浏览器预览用假后端）、
以及需要时的 `cmd/agentgo-cli`。
**共享文案放在 `frontend/src/shared/`**，两个前端各写一份会漂移（审批卡文案就是这样统一的）。

## 平台差异怎么写

用 build tag 分文件，不要在一个函数里堆 `runtime.GOOS` 判断：

```
shell_pty.go                 共用逻辑
shell_pty_tree_windows.go    //go:build windows
shell_pty_tree_other.go      //go:build !windows
```

已有先例：`sandbox/os_linux.go` / `os_darwin.go` / `os_windows.go`、
`memory/milvus_store.go` + `milvus_stub.go`（后者是 846 字节的 stub，
默认构建不含 Milvus 客户端）。

**不允许静默降级**：能力在本平台做不到就返回明确错误，不要悄悄换一条弱路径。
`sandbox/os_windows.go` 的注释写明了这条：无法禁网时必须显式接受
`AGENTGO_SANDBOX_OS_NET=1` 才跑。

## 加开关

全部在 `internal/config/flags.go`，格式：

```go
TurnCheckpoints = newBool("AGENTGO_CHECKPOINTS", true, GroupSandbox, "一句话说清它管什么、什么时候该动它")
```

- 环境变量是**唯一**的开关形式，不要新造配置文件字段
- 默认值要选"不改变现有行为"的那一侧
- 开关名必须先在 `flags.go` 里真实存在，技能正文里才能提到它——
  `TestBuiltinSkillsNameOnlyWhatTheProgramHas` 会检查这一点
- 写完在 `agentgo-doctor` 技能的开关表里补一行，否则用户查不到

## 加内置技能

1. 建 `internal/skills/builtin/<name>/SKILL.md`，`//go:embed builtin/*/SKILL.md` 会自动收录
2. 如果这个技能描述的工具受开关控制，在 `internal/skills/builtin.go` 的
   `builtinGates` 里加前缀 → 开关，否则工具关了技能还在会误导
3. **同步产品的清单**：`products/mate/product.json` 的 `skills.hide` / `skills.labels`
   会被 `products/mate/mate_test.go` 校验，漏了会测试失败
4. 技能正文里出现的带反引号的名字必须是真工具名或真参数，
   `TestBuiltinSkillsPointOnlyToSkillsThatExist` 会检查

## 自查（改完先问自己这四个）

- 这段代码 import 了不该 import 的包吗？（`tools`→`bridge` 是错的）
- 新加的行为有没有同时落到三个前端能感知的地方？（需要的话）
- 平台差异用 build tag 了吗？做不到时给的是明确错误还是静默降级？
- 有没有在两个包各实现一遍同一件事？

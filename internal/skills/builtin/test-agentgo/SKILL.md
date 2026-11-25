# test-agentgo

改 AgentGo 的代码前后先读本技能：该写什么测试、跑哪些命令、什么算"验证过了"。核心是一条硬规则——说"已修复"之前必须有一次真实的命令输出作依据，并且要能判断测试是不是假通过。

## 最硬的一条

**说"已修复""已完成"之前，必须有一次真实的命令输出作依据。**

不是"看起来对"、不是"逻辑上应该有"，是跑过的输出。这一条有实际代价：
`capabilities` 子命令因为漏进子命令白名单，被当成任务发给了模型，
功能"能用"（模型答了一段话），命令本身从没执行过——
只有实跑一次才看得出来。

**同样：测试通过也可能是假通过。** 判断测试是否可信，看它断言的是不是
真正要保证的东西。实例：一个检查"进程是否已结束"的测试用
`tasklist` 匹配英文 `No tasks are running`，在中文 Windows 上永远匹配不上，
于是任何进程都被判为"还活着"——测试通过了，但测的是错误的东西。

## 命令

按改动范围选，从小到大：

```bash
# 1. 只改了某个包（最快，日常用这个）
go build ./internal/<pkg>/ && go test ./internal/<pkg>/ -count=1

# 2. 改了会被多方依赖的包（governance / coderuntime / tools / agent）
go test ./internal/governance/ ./internal/coderuntime/ ./internal/tools/ -count=1

# 3. 改了 IPC 面
go test ./internal/bridge/ -count=1

# 4. 提交前：全量（CI 用的就是这些）
go build ./... 
go build -tags web ./cmd/agentgo-web
go test -timeout 30m ./...

# 5. 改了前端
cd frontend && npx tsc --noEmit && npm test
```

**注意 `go build ./...` 是必须的**，只测单个包会漏掉"另一个包因为我改了
签名而编不过"——这类错误 `go test ./internal/xxx/` 看不出来。

跑长测试放后台并写日志，不要反复轮询（见用户规则）。

## 这个仓库的测试习惯

| 做法 | 例子 |
| --- | --- |
| **表驱动 + 每条写清"为什么这个用例存在"** | `control_policy_test.go` 里每条都说明防的是哪种回归 |
| **测试名即结论** | `TestReadingManyFilesIsNotALoop`、`TestASurfaceCannotUnblockATool` |
| **断言真实的坏方向** | 不只测"正常情况能过"，要测"误判时会发生什么" |
| **用真实现，不 mock 核心** | `governance` 测试用真的 `ApprovalQueue(:memory:)`，不假造 |
| **注释写清踩过的坑** | 很多测试注释里记着"实测于 X，当时的错误现象是 Y" |

最后一条尤其重要：这个仓库里很多行为是**实测出来的**而不是设计出来的
（ConPTY 关闭会连带宿主进程、伪控制台输出管道永不 EOF、
中文 Windows 的 tasklist 输出本地化）。写测试时把这类事实记在注释里，
下一个人（或下一轮的我）才不会再踩。

## 必须带测试的改动

| 改了什么 | 为什么必须测 |
| --- | --- |
| 治理 / 审批 / 权限 | 错了就是静默放开，没有任何报错 |
| 文件工具（含 `dry_run`） | 必须断言"没有写盘"，逐字节比，不能只看返回消息 |
| 平台相关代码（build tag） | 另一平台编不过 CI 才发现，测试要能在本平台证明行为 |
| 新增 IPC | 契约要能编译，mock 要能跑（浏览器预览走 mock） |
| 状态机 / 生命周期 | 停止、超时、退出这类路径最容易留残留 |

## 判断一个测试是不是假通过

三个问题，有一个答不上来就重写：

1. **它在测我想要的行为吗？** 还是只测了"函数没报错"？
2. **如果实现错了，它会失败吗？** 把被测代码改坏一行，测试应该红。
3. **它的前置条件在别的机器上也成立吗？** 环境依赖（语言、本地化、
   路径大小写、有没有某个可执行程序）会让测试在别处恒真或恒假。

**判据 2 要真的做一次**，不是心里过一遍。`TestEveryCommandInTheUsageIsDispatched`
就是这么验的：把 `friction` 从子命令白名单删掉，测试报
`"friction" is listed in the usage but was sent to the model as a task`，再改回来。
没跑过这一步的测试，你只知道它现在是绿的，不知道它会不会红。

### Windows 上不要把 `go test` 接进 PowerShell 管道

`go test ... | Select-Object -Last 20` 会得到假的 `FAIL`：

```
FAIL	agentgo/internal/bridge	19.973s
```

原因是 `Select-Object -Last` 提前关掉管道，go 进程写 stdout 时吃到 broken
pipe，整个包判失败——但每个测试都 PASS，`-json` 输出里也找不到任何
`"Action":"fail"`。**同样的命令重定向到文件就 `ok`。**

一律这样跑，再读文件：

```powershell
go test ./internal/bridge/ -count=1 > E:\gosdk\tmp\out.txt 2>&1
"exit=$LASTEXITCODE"
Select-String -Path E:\gosdk\tmp\out.txt -Pattern '^(ok|FAIL|---)'
```

反过来，`go test` 的输出被截断时也可能丢掉真正的失败行。看到 `FAIL` 却
找不到失败测试名，先怀疑管道，再怀疑代码。

## 治理改动的额外检查

改 `governance/` 时，除了跑测试，还要确认这四条：

```bash
# 1. block 仍是底线：操作面不能解禁
go test ./internal/governance/ -run 'Surface' -v

# 2. 本轮安全网只在有快照时生效
go test ./internal/governance/ -run 'TurnNet' -v

# 3. 循环检测按调用签名而非工具名
go test ./internal/governance/ -run 'Loop|Signature' -v

# 4. 策略自证：声明与实际没有"该拦没拦"
go test ./internal/governance/ -run 'Attestation' -v
```

这四组任何一组红了，说明改动破坏了安全边界，不要继续往下做。

## 提交前

```bash
git status --short          # 确认没有误提交的东西
go build ./...              # 必须过
go vet ./internal/<改动包>/  # 建议
```

**不要提交的东西**（这个仓库有自动守卫，但仍要知道为什么）：

- `go.mod` 里的本机绝对路径（`C:/Users/...`、`D:/...`）——别人克隆后编不过
- 私有产品的代码与名字（`*_private*.go` 等）——`.git/hooks/private_guard.py`
  会拦，这是有意的：公开仓库不该含私有产品代码
- `eino-ext/`、`node_modules`、构建产物

## 报告结果时说清三件事

改动完成后给用户的信息里要有：

1. **跑了什么**：具体命令，不是"测试通过"
2. **结果是什么**：数字（`153/153`）或关键输出，不是"都过了"
3. **没验证的部分**：哪些是推断、哪些平台没测、哪些要用户手动确认

第 3 条最重要。把"没验证"说成"已验证"，比不做验证更糟。

# go-agentgo

写或改 AgentGo 的 Go 代码时先读本技能：错误信息用中文还是英文、注释写什么、命名的习惯，以及这个仓库里反复出现过的几类错误。写代码前扫一眼最后一节，能省一次返工。

## 错误信息用哪种语言：看读者是谁

这是这个仓库最容易被改乱的一条，因为它**不是全中文也不是全英文**，
而是按读者分层：

| 位置 | 语言 | 读者 | 例子 |
| --- | --- | --- | --- |
| `governance` 的拒绝理由（`ToolControlDecision.Reason`） | **中文** | 用户，显示在审批卡和设置页 | `"访问工作区以外的路径: G:\\out"` |
| `tools` / `coderuntime` 的工具错误（返回给模型的 `ToolResult`） | **英文** | 模型 | `"Refusing to change x.go: it has not been viewed in this session. Run view on it first."` |
| 日志（`applog`、`log.Printf`） | 英文 | 维护者 | `[codetools] 14 tools bound to ...` |
| 前端 UI 文案 | 中文 | 用户 | `"等待您的批准才能继续"` |
| 提交信息 | 英文 | 维护者 | 见 git log |

判断方法：**这句话最终会被谁读到**。被用户看到的中文，被模型看到的英文。

给模型的错误要写成"原因 + 下一步"两句：

```go
// 好
return errResult("Refusing to change " + path + ": it has not been viewed in this session. " +
    "Run view on it first so the change is made against what is really there.")

// 差（模型只知道失败了，会原样重试）
return errResult("file not viewed")
```

## 注释：写"为什么"，不写"做了什么"

这个仓库的注释密度偏高，而且写的是**决策理由**和**踩过的坑**，不是复述代码。

```go
// 好：说明为什么这样写，以及不这样写会怎样
// The terminal is NOT closed here: closing a ConPTY while its program is attached
// delivers a console-control event that took the whole host down under `go test`.
// The wait goroutine closes it once the program is gone.

// 差：复述代码
// Close the pty.
```

有三类事实必须写进注释：

1. **实测得出的行为**（"measured on Windows 11 26100: ..."）
2. **看起来可以简化、但简化会出错的地方**（"do NOT do X here, because Y"）
3. **跨文件的约定**（"must match frontend/src/shared/approvalPhrase.ts"）

## 命名的习惯

| 对象 | 约定 |
| --- | --- |
| 包内私有类型 | 小写短名，`fsTools`、`shellHub`、`patternStore` |
| 导出类型 | 完整词，`ControlPolicy`、`PolicyAttestation`、`WorkspaceBusyHolders` |
| 选项结构 | `XxxOptions` + 函数式 `WithXxx` 或字段 |
| 测试辅助 | `xxxFixture`、`newXxxRig`、`boot(t)` |
| 布尔字段 | 肯定式：`covered` 而非 `notCovered`；`enabled` 而非 `disabled` |

**测试函数名就是结论**，不要 `TestFunc1`：

```go
TestReadingManyFilesIsNotALoop
TestASurfaceCannotUnblockATool
TestStopEndsAPTYSession
```

## 结构偏好

**1. 早返回，不嵌套。**

```go
// 好
if a == "" {
    return needFilePath(), nil
}
path := t.resolve(a.FilePath)

// 差
if a != "" {
    path := t.resolve(a.FilePath)
    // 缩进三层
}
```

**2. 错误用 `(result, error)` 还是 `ToolResult` 取决于读者。**
工具给模型看的问题（参数不对、文件不存在）用 `ToolResult{IsError: true}`，
让模型能读到并纠正；程序内部故障（数据库挂了）用 `error`，会中断这次运行。

**3. nil 安全的方法挂在类型上。**
`func (m *RunMeter) Snapshot() RunUsage` 里先判 `if m == nil { return RunUsage{} }`，
测试里可以传 nil 而不 panic。这个仓库到处是这种写法，跟着写。

**4. 并发：先想清楚谁持有锁。**

```go
s.mu.Lock()
defer s.mu.Unlock()
```

`shellSession` 的 `mu` 保护缓冲区与状态，**不保护**进程操作——
杀进程、等进程都不能在锁内做（会死锁）。加锁前问一句：这段代码会阻塞吗？

## 这个仓库里反复出现过的错误

写代码前扫一眼，能省一次返工：

| 错误 | 症状 | 正确做法 |
| --- | --- | --- |
| **改了签名，忘了其他地方** | 单包测试过，`go build ./...` 才报错 | 改导出函数后立刻 `go build ./...` |
| **`fmt.Errorf` 用了非格式化字符串** | `go vet` 报 | `errors.New` 或带参数 |
| **测试辅助用 `t` 但没传** | 编译错误 | 辅助函数第一个参数是 `*testing.T` |
| **本地化依赖** | 中文 Windows 上匹配英文提示失败 | 解析结构化输出（CSV/JSON），不匹配人类文案 |
| **进程只杀了直接子进程** | 残留进程还活着 | Windows `taskkill /T`，Unix 进程组 |
| **`cmd.Wait()` 调了两次** | 第二次返回 "already waited" | 只在一个地方 Wait，其他地方等 channel |
| **平台代码没有 build tag** | 另一平台编不过 | `//go:build windows` / `!windows` 分文件 |

## 新增文件前先看

- 这个包里已经有做同一件事的文件吗？（`coderuntime` 里文件工具只有一份）
- 超过 ~900 行就该拆（仓库里最大的 `bridge/runtime.go` 也是拆过的）
- 需要平台差异吗？需要就一开始就分文件，不要先写 `if runtime.GOOS ==` 再重构

## 提交信息

英文，一句话说清"改了什么、为什么"，正文分段说明取舍。
**不要写"fix bug"这种没有信息量的标题**；把踩到的具体现象写进去，
下一个人搜同一现象时能找到。

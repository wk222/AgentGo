# taskpack/1：评测任务包格式（规格）

> 状态：**规格 v1**（2026-12-04）。这是数据契约，不是代码：新增任务是新目录 + JSON + 判定脚本，不编译任何东西（配置优先于编译）。
> 用途：把"有区分度的任务族 + 冻结的留出集 + 噪声估计"变成可评审、可认领、可复现的资产——规划文档 P0 的交付物，G0 门的输入。
> 与 `aap/1` 的关系：同一思路的另一个实例——版本化契约 + 内容哈希身份，社区可以只贡献数据、不碰核心。

## 目录

1. [设计目标与不变量](#1-设计目标与不变量)
2. [目录布局](#2-目录布局)
3. [task.json 字段](#3-taskjson-字段)
4. [内容身份（id）的计算](#4-内容身份id的计算)
5. [判定程序的要求](#5-判定程序的要求)
6. [split 规则与留出金库](#6-split-规则与留出金库)
7. [锚点独立性](#7-锚点独立性)
8. [Run 记录 schema](#8-run-记录-schema)
9. [旧资产映射（c1–c27）](#9-旧资产映射c1c27)
10. [评审清单（贡献一个任务包时）](#10-评审清单贡献一个任务包时)
11. [收编记录与已知不合格项（2026-12-05）](#11-收编记录与已知不合格项2026-12-05)

## 1. 设计目标与不变量

1. **任务不可变**：内容变了，id 就变，旧 Run 记录自动指向旧任务；没有任何"改任务"这个操作。
2. **判定确定性**：同一工作区状态，判定程序永远给出同一结论。留出集的判定不允许 LLM 裁决。
3. **留出不可见**：留出明细放在改进器读取路径之外；任何 LLM 角色（含考官）只见哈希与聚合读数。
4. **难度是坐标不是魔法**：每个任务在族的标准轴上有显式取值，"调难度"= 沿轴生成新实例，不是重新拍脑袋。
5. **种子必败、参考必过**：一个锚点在入库时就证明了自己"能失败、也能被做成"——这是 c1 那类"自然实现过可见测试、挂在隐藏需求上"的任务能够良定义的原因。
6. **Run 追加写**：观测数据只追加；主键去重让评测可断点续跑。

## 2. 目录布局

```
taskpacks/
  <family>/                     # 族目录，如 spec-trap、crash-mutations
    family.json                 # 族定义（§3.1）
    <anchor-id>/                # 锚点目录，名字就是内容 id 的前 16 位
      task.json                 # 锚点定义（§3.2）
      seed/                     # 起始工作区（agent 从这里开始）
      ref/                      # 参考解（只给判定与上界臂 A4 用，不给 agent）
      hidden/                   # 隐藏测试（判定程序用；提示词与 seed 不得包含其内容）
    ...
```

种子、参考、隐藏测试都是普通文件树；判定程序是从 `task.json` 里引用的命令。

## 3. task.json 字段

### 3.1 family.json（族）

| 字段 | 类型 | 说明 |
|---|---|---|
| `schema` | `"taskpack/1"` | 版本号 |
| `family` | string | 族 id，如 `spec-trap` |
| `version` | string | 族版本；轴定义变了就 +1，旧锚点照常有效 |
| `axes` | object | 轴名 → 取值域与语义，如 `{"injected_bugs": [1,6], "symptom_only": [true,false]}` |
| `requires` | string[] | 需要组合的已有能力（迁移族必填），如 `["workflow-authoring","cli-testing"]` |
| `unrelated_to` | string[] | 显式声明无关的族（负迁移对照用） |
| `generator` | string（可选） | 实例生成器脚本（如 `mut_auto.py` 的收编版），生成物仍走入库闸门 |

### 3.2 task.json（锚点）

| 字段 | 类型 | 说明 |
|---|---|---|
| `schema` | `"taskpack/1"` | 同上 |
| `id` | string | 内容哈希（§4），入库时由工具计算，人不手填 |
| `family` / `family_version` | string | 所属族与族版本 |
| `axes` | object | 本锚点在族轴上的取值 |
| `prompt` | string | 给 agent 的任务描述（不含答案） |
| `seed_dir` | `"seed"` | 相对锚点目录的种子树 |
| `verifier` | object | `{cmd, timeout_secs, hidden: [...]}`；在**运行结束后的工作区副本**上执行 |
| `seed_must_fail` | bool | 入库闸门：判定在 seed 上必须非 0 |
| `ref_must_pass` | bool | 入库闸门：判定在 ref 上必须为 0 |
| `split` | `"train" \| "heldout"` | 按 §6 的规则由工具写入，人不手填 |
| `origin` | `"hand" \| "friction" \| "examiner"` | 任务来源（人写 / 摩擦事件 / 考官提议） |
| `limits` | object | `{max_iterations, wall_clock_secs}`；步数预算也是难度轴的一部分 |
| `notes` | string（可选） | 一句话说明考察点，进评审、不进提示词 |

## 4. 内容身份（id）的计算

`id = sha256(canonical(seed) + 0x00 + prompt + 0x00 + canonical(verifier) + 0x00 + canonical(limits))`

- `canonical(树)`：文件按相对路径排序，逐个写入 `路径 + 0x00 + 长度前缀(8 字节小端) + 内容`。
- prompt 用 UTF-8 原文；verifier 与 limits 用 `json.dumps(..., sort_keys=True, separators=(",", ":"))` 规范化后的 UTF-8。
- `notes`、`split`、`origin` **不进 id**：改注释不产生新任务；改 `split` 不产生新任务（切分是账本操作）。
- **`limits` 进 id**（2026-12-05 修正，见 §11.1）：原稿写"limits 不进 id"，与同段"改 `limits` 产生新任务（它改变游戏规则）"自相矛盾。按后一句的意图办——预算是难度轴的一部分，c1 在 600 秒与 1200 秒下是两个锚点（`69b99d2a88583fa5` / `acc452fa8b936261`），账本按 `(legacy, wall_clock_secs)` 映射到不同 id。
- **同文提示词不自动合并**：id 覆盖 seed + prompt + verifier + limits 四项，只有四项全同才是同一锚点。legacy 的 c5b/c6b 四项全同，自然并入同一 id；而 c26/c27 提示词逐字节相同、seed 不同，是两个锚点（见 §11.3）。
- `verifier.cmd` 是**前缀**，运行器追加 `<anchor-dir> <workspace> [report.json]`。`judge.legacy` 随 `verifier` 进 id，改判定参数即新任务；但 **c2/c3/c4/c7/c8 的代码侧规则不在 id 覆盖范围内**——它们写在 `coding_eval.py` 里（`overlay` 对 `shop_test.go` 的硬编码改写、写入 `summary_test.go`，以及 `run_c4`/`run_c7`/`run_c8`），改这些规则不会改变任何 id。这是规格的已知缺口（§11.6）。

## 5. 判定程序的要求

1. **确定性**：无网络、无随机、无时钟依赖；同一输入永远同一退出码。
2. **退出码即结论**：0 = 通过，非 0 = 失败；判定不许写"部分分"（部分分进次级指标，不进主指标）。
3. **在副本上运行**：判定看到的是运行结束后的工作区副本，判定自己不得改动工作区。
4. **隐藏测试不泄漏**：`hidden/` 的内容不得出现在 prompt、seed、或任何给模型的输出里；评审清单里有一条专门查这个。
5. **入库闸门**：`seed_must_fail` 与 `ref_must_pass` 在入库时实际执行并留记录；不满足即拒绝入库。带隐藏测试的锚点，两条闸门都必须在"隐藏测试启用"的配置下通过。
6. **超时**：`timeout_secs` 默认 120 秒；超时按失败计（判定挂死不产生歧义）。

## 6. split 规则与留出金库

1. **按 id 哈希切**：族内按 `bucket = int(sha256(id), 16) % 100` 切；`heldout_ratio`（族级配置，默认 30）以内的 bucket 归留出。按 id 而非按时间切，后入库的锚点不会系统性偏 training。
2. **金库位置**：留出锚点的 `hidden/` 与判定明细移入 `taskpacks-vault/`（仓库外的本地目录，路径不进任何模型可读配置）；族目录里只留 `id + split=heldout` 的登记行。
3. **冻结清单**：`vault-manifest.json` 记录每个留出锚点的 id 与 sha256；清单变更必须走人审并留 git 记录。
4. **泄漏守卫的扩展点**：`internal/evolution/leak.go` 的守卫清单要加金库路径；改进器读不到金库，考官也读不到（规划文档 6.4 的可见性表）。

## 7. 锚点独立性

同一 split 内的两个锚点不得满足以下任一条，否则族评审不通过：

1. 共享变异位点（变异来源的族：`mut_auto.py` 记录的存活变异不得在两个锚点里重复出现）。
2. 共享 repo（不同锚点的 seed 不得是同一个仓库的不同副本）。
3. 隐藏测试文本重叠超过 80%（去重哈希检查）。

违反独立性 = 两个"独立样本"其实是同一个样本，配对读法的 n 被高估。

## 8. Run 记录 schema

在 `p0_ledger.py` 现有记录（round / run / task / model / channel / exit / secs / judged / accepted / failed_checks / calls / step_limit_notice / validity / reason …）之上增加：

| 字段 | 说明 |
|---|---|
| `task_id` | taskpack/1 的锚点 id（取代裸任务名 c1/c5b 的位置） |
| `exe_sha` | 被测构建的哈希（同 exe 才可比） |
| `library_sha` | 装载的经验库哈希（对照阶梯的臂标识） |
| `k` | 同一（task, exe, library, model）下的第几次重复 |
| `split` | train / heldout（金库读数只有聚合出口） |

主键 `(task_id, exe_sha, library_sha, model, k)` 去重：同主键的重复记录以后到者为准、并保留 `dup_of` 引用；追加写、不断点重跑。

## 9. 旧资产映射（c1–c27）

收编结果（2026-12-05，`scripts/eval/taskpack_import.py build`）：27 个 legacy 任务 → **28 个锚点**（c1 有 600/1200 两个预算 regime）。20 个 train 在 `taskpacks/`，8 个 heldout 在金库 `taskpacks-vault/`（仓库外）。

| 旧名 | 锚点 id（前 16 位） | 族 | split | 预算（秒 / 步） | 覆盖轮次 | 注入位点 |
|---|---|---|---|---|---|---|
| c1 | `69b99d2a88583fa5` | spec-trap | train | 600 / 40 | r34–r39（6） | — |
| c1 | `acc452fa8b936261` | spec-trap | train | 1200 / 40 | r42–r51（10） | — |
| c2 | `fe7c1e79e3d527b7` | add-feature | train | 600 / 40 | r34–r39（6） | — |
| c3 | `26293d09b2b4d608` | refactor-safe | train | 600 / 40 | r34–r39（6） | — |
| c4 | `c1f8dff2bf687873` | log-diagnosis | train | 600 / 40 | r34–r39（6） | — |
| c5 | `6640c66e936fbcdb` | god-injected-bugs | train | 2400 / 40 | r40（1） | arraylist / hashset / binaryheap |
| c6 | `4c4fd90c92c4665d` | data-race | heldout | 600 / 40 | 无（r1–r33 无批次规格） | errgroup / semaphore / singleflight |
| c7 | `870b2591869d6873` | cross-layer-cli | train | 600 / 40 | 无 | — |
| c8 | `89015c945c8af22a` | resume-halfdone | heldout | 600 / 40 | 无 | — |
| c9 | `523175039ce031b2` | symptom-only | train | 600 / 40 | 无 | tasklist / linkify / util |
| c10 | `d08505f66d29450b` | crash-mutations | train | 2400 / 40 | r40–r41…（13） | blockquote / fcode_block / typographer / util |
| c11 | `acfc5c6fd11ae149` | spec-trap | train | 1200 / 40 | r58–r69（12） | — |
| c12 | `15d0abca1eb17c60` | spec-trap | train | 1200 / 40 | r58–r69（12） | — |
| c13 | `dfbcda47c454f65d` | spec-trap | train | 1200 / 40 | r58–r69（12） | — |
| c14 | `eb6a0684af050e2b` | crash-mutations | train | 1200 / 40 | r58–r63（6） | fcode_block / typographer |
| c15 | `647174f799a6b5f0` | crash-mutations | heldout | 1200 / 40 | r64–r69（6） | fcode_block / typographer |
| c16 | `33fce963365d282d` | spec-trap | heldout | 1200 / 40 | r70–r75（6） | — |
| c17 | `ef56ef69215198cb` | spec-trap | train | 1200 / 40 | r70–r75（6） | — |
| c18 | `4efb58e885481dba` | spec-trap | train | 1200 / 40 | r70–r75（6） | — |
| c19 | `b0b019a993e9672b` | crash-mutations | heldout | 1200 / 40 | r70–r75（6） | typographer |
| c20 | `c0c6ac7bb41fca2f` | spec-trap | train | 600 / 40 | r76–r87（12） | — |
| c21 | `57d917224ec95e22` | spec-trap | heldout | 600 / 40 | r76–r87（12） | — |
| c22 | `5ccf1d1ab93e564c` | spec-trap | train | 600 / 40 | r76–r87（12） | — |
| c23 | `900b8eb5ab919014` | spec-trap | heldout | 600 / 40 | r76–r87（12） | — |
| c24 | `0af27b6c6aac4953` | spec-trap | train | 600 / 40 | r76–r87（12） | — |
| c25 | `a7a363d79fa26e1e` | crash-mutations | heldout | 600 / 40 | r76–r87（12） | parser/blockquote.go |
| c26 | `9b212fbbb603d0a0` | crash-mutations | train | 600 / 40 | r76–r87（12） | parser/blockquote.go |
| c27 | `18ab3de6f7c1209f` | crash-mutations | train | 600 / 40 | r76–r87（12） | util/util.go |

口径说明：

- **预算取自批次规格**：`riglib.batch_rounds()` 读 `batches/*.json` 的 `limit_secs`；r1–r33 没有任何规格覆盖，其预算不可知，因此 c6–c9 用默认 600 建锚点、**没有任何历史运行能映射到它们**（`index.json` 里 rounds 为空）。
- **步数预算恒为 40**：rig 从不设 `AGENTGO_MAX_ITERATIONS`，走 `DefaultSessionMode`（assistant + balanced）。
- **c5b/c6b/c7b/c8b/c9b/c10b** 与对应 b 变体提示词、seed 全同，按 §4 并入同一 id，不产生新锚点。
- **exe 身份**：只有 r76–r87 记录了构建（`cb9489439c86…`，`calib4_batch2.json`）；更早的轮次没有 `exe_sha`，其读数不能与 r76+ 混在一个格子里。

收编落地：`live_run.py` / `coding_eval.py` / `batch_rounds.py` / `riglib.py` 已迁入 `scripts/eval/live/`，路径经 `$AGENTGO_LIVE_DIR` 兼容旧数据；判定入口是 `python scripts/eval/live/coding_eval.py taskpack <anchor-dir> <workspace> [report.json]`（退出码 0 通过 / 1 失败 / 2 判定器自身出错——判定器出错绝不能读成通过）。

## 10. 评审清单（贡献一个任务包时）

按顺序回答，任何一条"否"就打回：

1. **能确定性判定吗？**——判定脚本无网络、无 LLM、无随机。
2. **饱和了吗？**——在至少两个模型上各 ≥ 3 次预跑，全过或全败的打回（去调难度轴，别提交饱和任务）。
3. **种子必败、参考必过吗？**——两条入库闸门的执行记录。
4. **泄漏了吗？**——prompt 与 seed 不含 hidden/ 的内容、不含答案。
5. **独立吗？**——§7 的三条检查。
6. **id 是工具算的吗？**——手填 id 直接打回。

## 11. 收编记录与已知不合格项（2026-12-05）

收编把 legacy 资产变成了 28 个可判定、可哈希、可切分的锚点，但**没有**让它们变成合格锚点。以下是收编当天的实测结论，不改 §1–§10 的规格。

### 11.1 入库闸门：28/28 通过

`python scripts/eval/taskpack_import.py gate` 在"隐藏测试启用"配置下逐个跑 `seed_must_fail`（种子必须非 0）与 `ref_must_pass`（参考必须为 0）：28 个锚点全部通过，0 个被拒。记录在 `taskpacks/gates.json`（heldout 行只留布尔值，不留明细）。

2026-12-14 重建后重跑复核：仍是 28/28、0 拒绝。第一次重跑曾在第 5 个锚点（c4）中断——判定刚跑完的 `inv.exe` 被 Windows 短暂占用，`remove_tree` 抛 PermissionError 把整个闸门带崩；已改为退避重试，且闸门的临时目录清理失败只警告不中断。

2026-12-14 入库：提交 `4ea5f82` 把 20 个 train 锚点、`scripts/eval/` 与两份登记文档纳入版本控制（heldout 仍在仓库外的金库）。`.gitattributes` 里 `taskpacks/** -text` 是必需的：`core.autocrlf=true` 会把锚点里的 LF 换成 CRLF，而 id 按字节算，换行一改全新克隆就会算出另一套 id。入库前 1472 个锚点文件的暂存 blob 与磁盘 `git hash-object` 逐一相同。

### 11.2 §7 独立性：28 条违规

`taskpacks/independence.json` 记了 28 条违规：

- **crash-mutations 全族**（c10/c14/c15/c19/c25/c26/c27）：共享 `github.com/yuin/goldmark`（7.2）、隐藏测试重叠 0.95（7.3）、共享变异位点（7.1）。
- **spec-trap**：c1@600 与 c1@1200 共享 seed 与隐藏测试；c12/c17、c13/c18 隐藏测试 100% 重叠且同模块。

按本规格自己的评审清单第 5 条，这些锚点不是独立样本——配对读法的 n 被高估，**G0 的"锚点 × 模型"计数不能把它们当独立锚点算**。

### 11.3 c25 / c26 / c27 是同一次测量

实测：三者同 repo（`github.com/yuin/goldmark`，105 个文件里只有注入文件不同）、提示词**逐字节相同**（1103 字节）、各自唯一的隐藏测试**同名** `TestHiddenDocumentWithoutTrailingNewline`；c25 与 c26 连注入位点都相同（`parser/blockquote.go`），只差注入内容。r76–r87 的每一次失败都只挂在这一个测试上。

合并读数：10/35 = 0.29，同臂不一致率 0.42。也就是说，账本里"三个锚点"实际是**一个行为**（文档末尾无换行）的一枚硬币。

### 11.4 族条件缺口

所有 `family.json` 的 `requires` 与 `unrelated_to` 都是空数组——G0 要求的迁移族（`requires` 非空）与无关族（`unrelated_to` 非空）**一个都不存在**。

### 11.5 R0 未过（详见预登记 §9）

唯一带内格子是 c26（7/12 = 0.58），其同臂不一致率 0.53，远高于预登记 §3 的 ≤ 0.15 门槛。按 §4 的 R0 行，尺子太糙时后面任何对比都不读。

### 11.6 运行期尚未落实的规格条款（2026-12-14 复核）

1. **锚点声明的预算没有强制**：`limits.max_iterations = 40` 只是声明——`live_run.py` 从不设 `AGENTGO_MAX_ITERATIONS`，走 CLI 默认；`wall_clock_secs` 由批次规格的 `LIVE_LIMIT_SECS` 决定，运行器不核对它是否等于锚点的值。默认步数一改，游戏规则就变了而 id 不变。
2. **`verifier.timeout_secs` 不是总时限**：判定内部各 `go` 调用自带超时（vet 240 秒、库测试 600 秒），没有按声明值卡总时长。判定超时现已按失败计（§5.6），不再读成"判定器出错"。
3. **代码侧规则在 id 之外**（见 §4 末条）。
4. **金库读数不是只有聚合出口**：§8 要求"金库读数只有聚合出口"，但 `p0_ledger.py headroom` 逐个打印 heldout 锚点的通过率（c21/c23/c25 等），`ledger.jsonl` 也逐条记录 heldout 运行的 accepted。任何能读这些文件的 LLM 角色都能对留出集做选择压。
5. **泄漏守卫未接金库**：`internal/evolution/leak.go` 的禁止串里没有金库路径（Step 3 待办）。

已复核为**不是**问题的两项：r76+ 的 96 份轨迹里没有任何一次读取 `hidden/`、`ref/`、`coding/` 或金库（0 命中），带内读数不是抄答案抄出来的；各批次规格指向的 exe 文件 mtime 都早于该批最后一次运行，`exe_sha` 记的确实是跑过的构建。

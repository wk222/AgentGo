// IPC 返回值的领域类型。字段与 Go 侧 json tag 对齐；
// Go 里返回 map[string]any 的方法统一用 Reply（success/error 必有语义，其余字段为 unknown，需要时再显式声明）。

import type { FlowgramDocument } from '../../features/workflow/model/flowgramAdapter'

/** 后端回复里约定俗成的字段（全部可选）。 */
export interface ReplyBase {
  success?: boolean
  error?: string
  message?: string
  content?: string
  html?: string
  output?: string
  summary?: string
  app_name?: string
}

/** Go 侧 map[string]any 的通用回复：已知字段有类型，其余字段是 unknown（禁止隐式 any）。 */
export type Reply<T extends object = {}> = ReplyBase & T & Record<string, unknown>

export interface WorkspaceInfo {
  success?: boolean
  root: string
  name: string
  git_root?: string
  branch?: string
  dirty_count?: number
  is_git?: boolean
  writable?: boolean
  warning?: string
  preview_limit_bytes?: number
  watch_mode?: string
}

export type WorkspaceInfoReply = WorkspaceInfo & { error?: string }
export type LLMConfigReply = Reply<{
  api_base?: string; model?: string; fallback_model?: string
  api_key_set?: boolean; api_key_hint?: string
  has_azure_luna?: boolean; has_deepseek?: boolean; azure_api_base?: string; azure_model?: string
}>
export type FeatureFlagsReply = Reply<{ mode_profile?: string; execution_canvas?: string }>
export type FlowgramReply = Reply<{ flowgram?: FlowgramDocument }>
export type ApplyTruthReply = Reply<{ record?: { id?: string }; resolution?: { applied_record_id?: string } }>
export type ResolveApplyTruthReply = Reply<{ record?: { id?: string }; resolution?: TruthResolution }>

export interface WorkspaceEntry {
  name: string
  path: string
  is_dir: boolean
  size: number
  mod_time: string
  git_status?: string
}

export interface MemoryRecord {
  id: string
  content: string
  scope: string
  modality: string
  metadata?: Record<string, unknown>
  status: string
  importance: number
  last_recall_at: number
  recall_count: number
  supersedes_id?: string
  is_canonical: boolean
  source_trust: number
  contradicted_by?: string
  created_at: number
  updated_at: number
}

export interface MemoryContradiction {
  existing_id: string
  explanation: string
}

/** One node of the summary tree the model navigates (Go: memory.TreeNodeView). */
export interface MemoryTreeNode {
  id: string
  label: string
  summary: string
  count: number
  level: number
  /** true = the abstract was written by the model; false = an excerpt of the children */
  complete: boolean
  record_id?: string
  child_count: number
  children?: MemoryTreeNode[]
  record?: {
    modality: string
    scope: string
    kind: string
    canonical: boolean
    importance: number
    created_at: number
    content: string
  }
}

/** Published tree of one memory scope (Go: memory.TreeOverview). */
export interface MemoryTreeOverview {
  scope: string
  ready: boolean
  stale: boolean
  reason?: 'empty' | 'not_built' | 'stale'
  refreshing: boolean
  records: number
  covered: number
  nodes: number
  branches: number
  summarized: number
  levels: number
  fanout: number
  node_tokens: number
  root?: MemoryTreeNode
}

export interface TruthResolution {
  resolution: string
  explanation: string
  merged_content?: string
  applied_record_id?: string
}

/** Token accounting of a set of model calls (Go: bridge.usageTotals). cache_hit_rate = cached / prompt, 0..1. */
export interface UsageTotals {
  calls: number
  prompt_tokens: number
  cached_tokens: number
  completion_tokens: number
  reasoning_tokens: number
  total_tokens: number
  cache_hit_rate: number
  cost_usd?: number
  cost_cny?: number
}
export interface UsageByModel extends UsageTotals { model: string; provider?: string; endpoint?: string }
export interface UsageByDay extends UsageTotals { date: string }
/** Model usage of the last N days, oldest day first (Go: bridge.GetUsageSummary). */
export interface UsageSummary {
  days: number
  from: string
  to: string
  totals: UsageTotals
  by_model: UsageByModel[]
  by_day: UsageByDay[]
}

/** Which build is running (Go: bridge.GetAppInfo). `host` is 'web' (browser build) or 'desktop'. */
export interface AppInfo {
  version: string
  go_version: string
  os: string
  os_version?: string
  arch: string
  tags?: string
  host: 'web' | 'desktop' | string
  data_dir?: string
  /** 上一次运行异常退出时才有（Go: applog.CrashInfo）：下次启动报告一次。 */
  previous_crash?: { file: string; time: string; size: number; headline: string }
}

/** A finished diagnostics bundle (Go: bridge.ExportDiagnostics). `url` downloads it, `path` is where it lies. */
export interface DiagnosticsExport {
  name: string
  path: string
  size: number
  url: string
  files: string[]
}

/**
 * Go: bridge.GetDiagnostics。不用打诊断包就能在界面上直接看到的几项：数据目录、
 * 数据库、日志在哪，以及会话数量。排查"东西存哪了"的时候比下载一个 zip 快。
 */
export interface DiagnosticsSnapshot {
  log_file?: string
  data_dir?: string
  db_path?: string
  session_count?: number
  session_ids?: string[]
  sessions_error?: string
}

/**
 * Go: bridge.GenerateCompletion。内联补全（Fill In The Middle）的返回：
 * items[0].insertText 是要插到光标处的内容；空数组表示没有建议。
 */
export interface CompletionReply {
  items?: Array<{ insertText?: string }>
}

/**
 * Go: governance.PatternRule。工作区级"这类命令可以"的规则。
 * prefix 是命令开头；workspace 是规则所属工作区；created_at 是字符串时间。
 */
export interface PatternRuleItem {
  tool: string
  prefix: string
  workspace?: string
  created_at?: string
}

/**
 * Go: bridge.ListPathGrants。工作区外已批准的目录，按工作区分组前先平铺。
 */
export interface PathGrantsReply {
  success?: boolean
  error?: string
  grants?: Array<{ workspace: string; path: string }>
  count?: number
  note?: string
}

/** Go: bridge.RevokePathGrant / RevokeAllPathGrants。收回一条或一个工作区的全部目录授权。 */
export type PathGrantRevokeReply = Reply<{ revoked?: number }>

/** Go: bridge.ExportAgentPack。导出成功给出文件路径与包内条目。 */
export type AgentPackExportReply = Reply<{ path?: string; items?: PackItemReply[] }>

/** Go: bridge.InspectAgentPack。只预览，不安装。 */
export type AgentPackInspectReply = Reply<{ manifest?: AgentPackManifestReply }>

/** Go: bridge.ImportAgentPack。need_confirm 为真表示要先让人确认（包里带可执行代码）。 */
export type AgentPackImportReply = Reply<{ result?: AgentPackImportResultReply }>

/** Go: agentpack.ManifestItem。 */
export interface PackItemReply {
  type: string
  name: string
  description?: string
  path?: string
  executable?: boolean
  notes?: string
}

/** Go: agentpack.Manifest。 */
export interface AgentPackManifestReply {
  format_version?: number
  producer?: string
  title?: string
  created_at?: number
  items?: PackItemReply[]
}

/** Go: agentpack.ImportResult。 */
export interface AgentPackImportResultReply {
  installed?: PackItemReply[]
  skipped?: Array<PackItemReply & { reason?: string }>
  need_confirm?: boolean
  has_executable?: boolean
  message?: string
}

/** Go: bridge.ListKanbanBoards。tasks 是该板的任务数。 */
export interface KanbanBoardReply {
  id: string
  title: string
  tasks?: number
}

/** Go: bridge.ListKanbanTasks。status 只有 todo / doing / done。 */
export interface KanbanTaskReply {
  id: string
  board_id?: string
  title: string
  status: string
  sort?: number
}

/** 用户钩子的事件（Go: userhooks.Events）：工具调用前后、收到消息时、一轮结束后。 */
export type HookEvent = 'PreToolUse' | 'PostToolUse' | 'UserPromptSubmit' | 'Stop'

/** hooks.json 里配置的一个钩子（Go: userhooks.HookInfo）。 */
export interface HookInfo {
  event: HookEvent | string
  matcher?: string
  command: string
  timeout_s: number
  /** 脚本自己出错或超时时：continue 放行并警告，block 拦截。 */
  on_failure: 'continue' | 'block' | string
}

/** 一次钩子运行的记录（Go: userhooks.Run），内存里最近 200 条，新的在前。 */
export interface HookRun {
  seq: number
  at: string
  event: HookEvent | string
  tool?: string
  hook: string
  duration_ms: number
  exit_code: number
  result: 'ok' | 'blocked' | 'failed' | 'timeout' | 'canceled' | string
  reason?: string
}

/** hooks.json 里不能用的一项和原因（Go: userhooks.Problem）；其余的钩子照常生效。 */
export interface HookProblem {
  where: string
  message: string
}

/** 设置页「钩子」卡片的数据（Go: bridge.GetHooksStatus / ReloadHooks，即 userhooks.Status）。 */
export interface HooksStatus {
  enabled: boolean
  disabled_reason?: string
  path: string
  exists: boolean
  loaded_at?: string
  sha256?: string
  counts: Record<string, number>
  total: number
  hooks: HookInfo[]
  problems: HookProblem[]
  /** 文件读不了或不是合法 JSON；上一份有效配置继续生效。 */
  error?: string
  recent: HookRun[]
}

/** 调用追踪的一步（Go: agent.CallTraceEvent）。call_id 为空的是整次运行级的步骤（压缩、用量）。 */
export interface CallTraceEvent {
  seq: number
  session_id: string
  run_id: string
  call_id?: string
  tool?: string
  stage: 'model_args' | 'args_repaired' | 'policy' | 'result' | 'compaction' | 'usage'
  at: number
  duration_ms?: number
  data?: Record<string, unknown>
}

/** 对话里交付的一个文件（Go: artifact.Record）。status=removed 表示用户已把它从交付物里移除。 */
export interface ArtifactRecord {
  id: string
  path: string
  name: string
  title?: string
  size: number
  sha256: string
  version: number
  status: 'new' | 'new_version' | 'unchanged' | 'removed'
  snapshot: string
  url: string
  at: string
  attached: boolean
  note?: string
}

/** 聊天软件渠道的一项配置字段（Go: im.FieldInfo）。 */
export interface IMField { key: string; label: string; secret: boolean; hint?: string }

/** 界面可配置的聊天平台（Go: im.PlatformInfo）。qr_login 表示要扫码登录（微信）。 */
export interface IMPlatform { id: string; label: string; fields: IMField[] | null; qr_login: boolean; help?: string }

/** channels.yml 里的一个渠道（Go: im.ChannelView）。密钥只有「是否已填」，没有值。 */
export interface IMChannel {
  platform: string
  enabled: boolean
  running: boolean
  allow_all: boolean
  allow_from: string[]
  fields: Record<string, string>
  secrets_set: Record<string, boolean>
  logged_in: boolean
  problems?: string[]
}

/** 设置页「聊天软件」卡片的数据（Go: bridge.GetIMStatus，即 im.AdminStatus）。 */
export interface IMStatus {
  config_path: string
  disabled: boolean
  disabled_reason?: string
  platforms: IMPlatform[]
  channels: IMChannel[]
  error?: string
}

/** 保存一个渠道（Go: im.SaveRequest）。密钥留空 = 保持原值。 */
export interface IMSaveRequest {
  platform: string
  enabled: boolean
  allow_all: boolean
  allow_from: string[]
  fields: Record<string, string>
}

/** 微信扫码登录的进度（Go: im.LoginState）。 */
export interface IMLoginState {
  status: 'idle' | 'waiting' | 'scanned' | 'expired' | 'done' | 'error'
  qr_data_url?: string
  message?: string
  user_id?: string
}

/** 「连接器」（MCP 服务）的一行（Go: bridge.MCPConnectorView）。密钥只回名字或「是否已填」，不回值。 */
export interface MCPConnector {
  name: string
  /** local = 本机上的一个程序；remote = 一个网址。 */
  kind: 'local' | 'remote'
  /** user = 在这里添加的（可改可删）；other = 来自工作区文件或智能体自己加的（只读）。 */
  source: 'user' | 'other'
  enabled: boolean
  connected: boolean
  description: string
  /** 本机程序名（不含参数）。 */
  command: string
  /** 本机程序的参数，只在自己添加的连接器上有（编辑要用）。 */
  args: string[]
  /** 本机程序用到的环境变量名（值不回）。 */
  env_keys: string[]
  /** 网址，不含账号、问号后的内容和锚点。 */
  address: string
  /** 已保存的或实际连上的通信方式：'' / http / sse / stdio。 */
  transport: string
  /** 网址型连接器已保存了访问口令。 */
  token_set: boolean
  /** 连上后对方提供的工具名。 */
  tools: string[]
  /** 这次运行里最近一次连接失败的原因（英文原文，由界面翻译）。 */
  error: string
}

/** Go: bridge.MCPConnectorList。problem 非空 = 配置文件读不了（此时不会覆盖它）。 */
export interface MCPConnectorList {
  config_path: string
  problem: string
  connectors: MCPConnector[]
}

/** 添加/修改连接器的表单（Go: bridge.MCPConnectorRequest）。密钥留空 = 保持原值。 */
export interface MCPConnectorRequest {
  /** 添加：名字已被占用就拒绝。 */
  create: boolean
  name: string
  kind: 'local' | 'remote'
  description: string
  command: string
  args: string[]
  /** 想要的环境变量全集；值为空 = 保持已保存的值，没列出的变量会被删掉。 */
  env: Record<string, string>
  /** 留空 = 沿用已保存的地址。 */
  url: string
  /** '' 自动 / http / sse。 */
  transport: string
  /** 以 Authorization: Bearer 发送；留空 = 保持原口令。 */
  token: string
  clear_token: boolean
  /** 保存后马上连接，之后每次启动也自动连接。 */
  enabled: boolean
}

/** Go: bridge.TestMCPConnector：只试连一次，不保存也不挂载。 */
export interface MCPTestResult {
  ok: boolean
  error: string
  transport: string
  tools: string[]
}

/** A conversation written as a Markdown file (Go: bridge.ExportSession). `filename` is what the saved file should be called. */
export interface SessionExport {
  name: string
  filename: string
  path: string
  size: number
  url: string
  messages: number
}

/** One conversation that mentions the searched words (Go: sessions.SearchHit): the newest matching message, cut around the match. */
export interface SessionSearchHit {
  session_id: string
  title: string
  message_id: string
  role: string
  snippet: string
  /** How many messages in the conversation contain the words. */
  matches: number
  created_at: number
}

/** 操作确认方式（Go: governance.ControlMode）：strict 最谨慎，open 改文件不再逐次询问。 */
export type ControlMode = 'strict' | 'balanced' | 'open'

/** Go: governance.PolicyAttestation：配置档位的“声明”与策略“实际生效”两侧的差集。 */
export interface PolicyAttestation {
  mode: string
  /** 档位声明的需要审批的工具。 */
  intent_approval: string[]
  /** 策略实际会拦下审批的工具。 */
  actual_approval: string[]
  intent_blocked: string[]
  actual_blocked: string[]
  /** 声明要拦、实际没拦 —— 真正危险的方向。 */
  missing_approval?: string[]
  /** 实际拦了、档位没声明 —— 通常来自风险表，属正常。 */
  extra_approval?: string[]
  missing_block?: string[]
  extra_block?: string[]
  /** 没有任何“该有却没有”的差异。 */
  consistent: boolean
  notes?: string[]
}

/** Go: bridge.GetGovernancePolicy / SetGovernanceControlMode 的共同回答。 */
export interface GovernancePolicyReply {
  success?: boolean
  error?: string
  control_mode?: ControlMode | string
  modes?: string[]
  policy?: Record<string, unknown>
  attestation?: PolicyAttestation
  /** Go: governance.ControlPolicy.Surfaces —— 按操作面的档位覆盖；缺省表示跟随 control_mode。 */
  surfaces?: Record<string, string>
  /** Go: governance.AllSurfaces —— 操作面的封闭清单。 */
  surface_names?: string[]
  /** Go: governance.SurfaceExamples —— 每个操作面覆盖的典型工具，供界面说明用。 */
  surface_examples?: Record<string, string[]>
}

/** 一条治理审计记录（Go: governance.AuditEntry，经 bridge.ListGovernanceAudit / QueryGovernanceAudit 返回）。 */
export interface GovernanceAuditEntry {
  id: string
  /** Unix 秒。 */
  timestamp: number
  channel: string
  session_id: string
  /** tool_invoke / approval_create / approval_approve / approval_reject / policy_deny … */
  action: string
  tool_name?: string
  /** 工具参数的 JSON 文本。 */
  arguments?: string
  /** success / denied / rejected / interrupted / flagged / `error: …`。 */
  result?: string
  risk_level?: string
  explanation?: string
  user_id?: string
  policy_snapshot?: Record<string, string> | null
}

/** Go: bridge.ListGovernanceAudit。entries 新的在前；truncated 为真表示更早的记录因条数上限没有返回。 */
export type GovernanceAuditReply = Reply<{ entries?: GovernanceAuditEntry[]; truncated?: boolean }>

/** Go: bridge.GetApprovalFriction。一次审批摩擦统计；数字都在 report 里，外面几个是给直接显示用的。 */
export type FrictionReply = {
  success?: boolean
  error?: string
  report?: {
    sessions?: number
    prompts?: number
    answered_prompts?: number
    approved?: number
    rejected?: number
    remembered?: number
    denied?: number
    waited_ms?: number
    shadow_would_skip?: number
    by_tool?: Array<{
      tool: string
      asked: number
      approved: number
      rejected: number
      never_answered: number
      waited_ms: number
      median_wait_ms: number
      max_wait_ms: number
    }>
    by_surface?: Array<{ surface: string; asked: number; skipped: number }>
    notes?: string[]
  }
  text?: string
  prompts?: number
  sessions?: number
  prompts_per_session?: number
  answered?: number
  waited_ms?: number
  median_wait_ms?: number
}

/** Go: bridge.GetBrowserSettings / SetBrowserSettings。浏览器工具用哪个浏览器、允许打开哪些内网主机。 */
export type BrowserSettingsReply = Reply<{
  /** 已保存的浏览器程序路径；空表示自动找 Chrome / Edge。 */
  path?: string
  /** 允许打开的内网主机，规范化后逗号分隔。 */
  private_hosts?: string
  /** 管理员用环境变量固定放行的主机（只读）。 */
  fixed_hosts?: string
  /** 网页显示在哪：panel = 任务页右栏的“浏览器”页签（浏览器没有自己的窗口）；window = 浏览器自己的窗口。 */
  window?: 'panel' | 'window'
  /** 自动检测到的浏览器（路径为空时用它）。 */
  detected?: { path: string; found: boolean }
  /** 现在实际会用的浏览器：填了路径用路径，否则用自动检测的。 */
  effective?: { path: string; found: boolean }
  enabled?: boolean
  /** 浏览器工具是否已经在运行。 */
  ready?: boolean
  state?: string
  detail?: string
  /** 保存失败时，是哪一项有问题：path 或 private_hosts。 */
  field?: 'path' | 'private_hosts'
}>

/** Go: bridge.GetBrowserFrame。任务页“浏览器”页签用它看 AI 正在操作的网页；页面没变时不带 image。 */
export type BrowserFrameReply = Reply<{
  /** 这个版本是否带浏览器工具。 */
  available?: boolean
  /** 浏览器现在是否开着。 */
  running?: boolean
  url?: string
  title?: string
  /** 画面的标识；下次请求带上它，页面没变就不再传图。 */
  key?: string
  unchanged?: boolean
  /** data:image/jpeg;base64,… */
  image?: string
}>

export interface ConfigEntry {
  name: string
  kind: string
  default: string
  group: string
  doc: string
  secret?: boolean
  value: string
  set: boolean
}

export interface APITestResult {
  ok: boolean
  message: string
  models?: string[]
  http_code?: number
}

/** Mirrors agent.ContextBudgetReport (internal/agent/context_inspector*.go). */
export interface ContextReport {
  total_tokens: number
  budget_limit: number
  model_context_window?: number
  reserved_output_tokens?: number
  window_percent?: number
  segments: { source: string; token_count: number; byte_count?: number; percentage: number }[]
  top_items?: { source: string; label: string; token_count: number }[]
  turns?: { index: number; title: string; messages: number; token_count: number }[]
  advice?: string[]
}

export interface SessionSummary {
  id: string
  title?: string
  updated_at?: string
  message_count?: number
  /** 只有分叉出来的对话才有：来自哪条对话；原对话被删后 parent_gone 为 true，parent_title 是分叉时记下的标题。 */
  parent_id?: string
  parent_title?: string
  parent_gone?: boolean
  /** 这条对话以哪位专家的身份工作（Go: sessions.Session.ExpertID）；没有专家时不出现。 */
  expert_id?: string
  /** 这条对话属于哪个项目（Go: sessions.Session.ProjectID / ProjectRoot）；没有归属时不出现。 */
  project_id?: string
  project_root?: string
  /** 项目的显示名；项目已被删除时没有，只有路径快照。 */
  project_name?: string
}

/**
 * Go: bridge.ListSessionsPage。offset 从最新的一条会话起跳，侧栏因此不必先读全部；
 * total 是会话总数，has_more 表示这一页后面还有。
 */
export interface SessionPageReply {
  success?: boolean
  error?: string
  sessions?: SessionSummary[]
  total?: number
  offset?: number
  limit?: number
  has_more?: boolean
}

/**
 * Go: bridge.GetSessionMessagesPage。offset 从最新的一条消息起跳，页内仍是旧到新；
 * total 是整条对话的消息数，has_more 表示更早的消息还有。
 */
export interface SessionMessagesPageReply {
  session_id?: string
  messages?: Array<Record<string, unknown>>
  count?: number
  total?: number
  offset?: number
  limit?: number
  has_more?: boolean
  error?: string
}

/** 一个项目：AgentGo 记住的一个工作文件夹（Go: bridge.ProjectInfo）。root 是规范化后的路径，name 只是显示名。 */
export interface ProjectInfo {
  id: string
  root: string
  name: string
  created_at?: number
  last_opened_at?: number
}

/** ListProjects 的返回（Go: bridge.ProjectListReply）：全部项目，最近打开的在前。 */
export interface ProjectListReply {
  /** 当前工作区所在的项目；还没有登记项目时为空。 */
  active_id?: string
  projects: ProjectInfo[]
}

/** 专家推荐的一项技能；available=false 表示当前环境没有它（专家照常可用，只是不会引导模型去加载）。 */
export interface ExpertSkillRef {
  id: string
  available: boolean
}

/** 一位专家（Go: bridge.AppService.ListExperts）。rules 只有 GetExpert 才带。 */
export interface ExpertInfo {
  id: string
  name: string
  summary: string
  /** office / code / research / automation / agentgo / writing，或用户自己写的分类。 */
  category: string
  source: 'official' | 'user' | 'workspace'
  order: number
  skills: ExpertSkillRef[]
  /** 示例提示：点一下填进输入框。 */
  starters: string[]
  /** 它盖掉了哪个来源的同名专家。 */
  overrides?: 'official' | 'user'
  path?: string
  rules?: string
}

/** ListExperts 的回答：user_dir / workspace_dir 是放自己专家文件的位置，warnings 是读不了的文件及原因。 */
export interface ExpertListReply {
  experts?: ExpertInfo[]
  warnings?: string[]
  user_dir?: string
  workspace_dir?: string
}

/** GetSessionExpert / SetSessionExpert 的回答。missing = 绑定的专家文件已不在：这条对话照常运行，只是没有专家。 */
export interface SessionExpertReply {
  session_id?: string
  expert_id?: string
  expert?: ExpertInfo | null
  missing?: boolean
}

/** NewSessionWithExpert 的回答：和 NewSession 同形，多一个 expert。 */
export interface NewSessionWithExpertReply {
  id?: string
  session?: SessionSummary
  expert?: ExpertInfo
}

/** 分叉的回答（Go: bridge.ForkSession）。busy = 原对话正在运行或停在审批上：不是故障，请用户先处理。 */
export interface ForkSessionReply {
  id?: string
  session?: SessionSummary
  busy?: boolean
  parent_id?: string
  parent_title?: string
  messages?: number
  events?: number
  tasks?: number
  warnings?: string[]
}

/** 一行「运行中」：会话、没有会话的引擎运行、后台任务，或停着等用户的东西（Go: bridge.RunningWorkItem）。 */
export interface RunningWorkItem {
  kind: 'session' | 'run' | 'task' | 'waiting'
  /** 列表内唯一。 */
  id: string
  /** 对应的对话（任务在哪个对话里干活也算）。 */
  session_id?: string
  /** 这个对话还在列表里，能打开；内部会话、已删除的是 false。 */
  known: boolean
  /** 会话：它的标题；任务：它被要求做什么（一行）。 */
  title?: string
  /** 任务：它所在对话的标题。 */
  session_title?: string
  state: 'running' | 'queued' | 'awaiting_approval' | 'awaiting_answer'
  /** 开始/开始等待的时间（unix 秒），未知为空。 */
  since?: number
  /** 等待中：它想执行的工具。 */
  tool?: string
  /** 等待中：这个对话里停着几项。 */
  count?: number
  /** 没有对话的等待：workflow | matrix。 */
  source?: string
  task_id?: string
  task_kind?: string
  run_id?: string
  engine?: string
  /** 这项工作所属的项目；未绑定项目时为空。 */
  project_id?: string
  project_root?: string
  /** 项目的显示名；项目已被删除时没有，只有路径快照。 */
  project_name?: string
  stoppable: boolean
}

/** GetRunningWork 的返回（Go: bridge.RunningWork）。 */
export interface RunningWork {
  items: RunningWorkItem[]
  /** 在跑的（含排队）。 */
  running: number
  /** 停着等用户的。 */
  waiting: number
  /** 服务端时间（unix 秒）；耗时用它算，不受浏览器时钟影响。 */
  at: number
}

export interface CapabilityGrant {
  id: string
  status?: string
  kind?: string
  [k: string]: unknown
}

export interface WorkflowDefinition {
  id: string
  name: string
  description?: string
  nodes?: unknown[]
  edges?: unknown[]
  [k: string]: unknown
}

// 一次运行每次暂停留下的快照（Go 的 workflow.LineageEntry）。generation 从 1 起，
// parent 是这一支从哪一代恢复出来的（0 = 这次运行自己的起点）。
export interface WorkflowLineageEntry {
  generation: number
  checkpoint_id: string
  interrupt_id: string
  kind: string
  parent?: number
  created_at: number
}

export interface TerminalInfo {
  id: string
  shell?: string
  title?: string
  [k: string]: unknown
}

/** Go: taskhub.Task。status：queued | running | completed | failed | cancelled。 */
export interface BackgroundTask {
  id: string
  kind?: string
  session_id?: string
  input?: string
  status?: string
  result?: string
  error?: string
  created_at?: number
  updated_at?: number
  /** 这个任务属于哪个项目（Go: taskhub.Task.ProjectID / ProjectRoot）；没有归属时不出现。 */
  project_id?: string
  project_root?: string
  [k: string]: unknown
}

/** One memory in the link graph (Go: memory.GraphNode). degree counts all its links, shown or not. */
export interface MemoryGraphNode {
  id: string
  title: string
  modality: string
  scope: string
  importance: number
  canonical?: boolean
  degree: number
}

export interface MemoryGraphEdge {
  source: string
  target: string
  relation?: string
  weight: number
}

/** How the reply relates to the whole graph (Go: memory.GraphMeta). */
export interface MemoryGraphMeta {
  mode: 'overview' | 'ego'
  scope: string
  /** linked memories that match, before the limit (for ego: reached before the limit stopped the walk) */
  total: number
  returned: number
  truncated: boolean
  /** matching memories with no link at all; never drawn */
  isolated: number
  center?: string
  depth?: number
  groups: Record<string, number>
}

export interface MemoryGraphData {
  nodes: MemoryGraphNode[]
  edges: MemoryGraphEdge[]
  meta: MemoryGraphMeta
}

export interface ProactiveSettings {
  enabled: boolean
  paused?: boolean
  paused_until?: number
  llm_enabled: boolean
  max_stage: 'record' | 'digest' | 'inbox' | 'notify' | 'prepare' | string
  open_loops_enabled: boolean
  workspace_signals: boolean
  prepare_enabled: boolean
  screen_observer_enabled?: boolean
  screen_ocr_enabled?: boolean
  state_discovery_enabled?: boolean
  autonomous_enabled?: boolean
  max_autonomous_per_day?: number
  privacy_blocklist?: string[]
  away_minutes: number
  im_relay_enabled: boolean
  im_target_session: string
  tray_resident: boolean
}

export interface WorldStateEventDTO {
  at: number
  kind: string
  app?: string
  title?: string
  detail?: string
}

export interface WorldStateDTO {
  updated_at: number
  active_app?: string
  active_window?: string
  active_since?: number
  is_fullscreen?: boolean
  os_idle_secs?: number
  previous_app?: string
  previous_window?: string
  browser_title?: string
  workspace_branch?: string
  workspace_dirty_count?: number
  workspace_dirty_files?: string[]
  recent_errors?: string[]
  app_switches_5m?: number
  timeline?: WorldStateEventDTO[]
}

export interface UserPropositionDTO {
  id: string
  category: 'goal' | 'habit' | 'preference' | 'knowledge' | 'progress' | string
  statement: string
  confidence: number
  decay_days?: number
  evidence?: string[]
  updated_at?: number
  feedback_pos?: number
  feedback_neg?: number
  pinned?: boolean
}

export interface ProactiveWorldStateReply {
  success: boolean
  error?: string
  world: WorldStateDTO
  user_model: {
    updated_at?: number
    propositions: UserPropositionDTO[]
  }
  observer_running: boolean
  autonomous_today: number
  autonomous_limit: number
}

export interface NotifyPrefs {
  quiet_start?: string
  quiet_end?: string
  note?: string
}

export interface ProactiveDelivery {
  id: string
  at: number
  updated_at?: number
  session_id?: string
  stage: 'record' | 'digest' | 'inbox' | 'notify' | 'prepare' | string
  action?: string
  source?: string
  category?: string
  key?: string
  task: string
  evidence?: string[]
  payload?: Record<string, string>
  can: number
  want: number
  can_used?: number
  want_used?: number
  utility: number
  verdict?: string
  verdict_note?: string
  counterfactual?: string
  outcome?: string
  reason?: string
}

export interface ProactiveMuteRule {
  key: string
  label?: string
  at: number
}

export interface ProactiveInboxReply {
  success: boolean
  error?: string
  items: ProactiveDelivery[]
  unread: number
  metrics?: {
    delivered: number
    accepted: number
    rejected: number
    ignored: number
    acceptance_rate: number
    accuracy: number
  }
  muted: ProactiveMuteRule[]
  enabled: boolean
  paused?: boolean
  paused_manual?: boolean
  paused_until?: number
  max_stage: string
  prepare_enabled?: boolean
  autonomous_enabled?: boolean
  screen_observer_enabled?: boolean
  im_relay_enabled?: boolean
  tray_resident?: boolean
  observer_running?: boolean
  active_watches: number
  armed_triggers: number
  enabled_crons: number
  open_loops_count: number
}

export interface ProactiveSettingsReply {
  success: boolean
  error?: string
  settings: ProactiveSettings
  notify_prefs: NotifyPrefs
  im_running?: string[] | null
  im_last_session?: string
  active_watches: number
  armed_triggers: number
  enabled_crons: number
  open_loops_count: number
}

export interface ActiveWatchesReply {
  success: boolean
  triggers: Array<{ id: string; kind: string; title?: string; path?: string; pattern?: string; fire_at?: number; prompt?: string }>
  crons: Array<{ id: string; title: string; spec: string; next_run_at: number }>
  open_loops: string[]
  total: number
}

export interface ProactiveReportDTO {
  enabled: boolean
  friction: {
    steers: number
    approval_rejections: number
    rollbacks: number
    gate_hits: number
    task_failures: number
    turns: number
    per_turn: number
  }
  metrics: {
    delivered: number
    accepted: number
    rejected: number
    ignored: number
    acceptance_rate: number
    accuracy: number
  }
  calibration: {
    resolved: number
    pending: number
    want?: { n: number; brier: number }
    can?: { n: number; brier: number }
  }
  note: string
}

export interface ProactiveSystemOverviewReply {
  success: boolean
  sensors: {
    observer_running: boolean
    screen_observer: boolean
    workspace_signals: boolean
    im_running_count: number
    browser_url?: string
    timeline_count: number
    recent_errors_count: number
  }
  state: {
    world_updated_at: number
    propositions_count: number
    open_loops_count: number
    kanban_todo_count: number
    kanban_done_count: number
  }
  gate: {
    enabled: boolean
    paused: boolean
    max_stage: string
    in_quiet_hours: boolean
    autonomous_today: number
    autonomous_limit: number
    pending_inbox_count: number
  }
  actuators: {
    workflows_count: number
    crons_count: number
    triggers_count: number
    experts_count: number
    apps_count: number
    durable_tasks_active: number
  }
  evolution: {
    habit_workflows_count: number
    habit_apps_count: number
    accepted_count: number
    acceptance_rate: number
    habit_workflow_ids: string[]
    habit_app_names: string[]
  }
}

export interface AdminDurableTaskDTO {
  id: string
  goal: string
  status: string
  steps: string[]
  current_step: number
  last_error?: string
  created_at: number
  updated_at: number
  [key: string]: any
}

export interface ArmorBreakStatusReply {
  success: boolean
  name: string
  visibility: 'public'
  mode: 'auto' | 'on' | 'off'
  confirm: boolean
  current_profile: string
  active_for_current: boolean
  reverse_active: boolean
}

export interface ExtensionPackCounts {
  tools: number
  hooks: number
  prompt_sections: number
  skills: number
  experts: number
  workflows: number
  apps?: number
  mcp_servers?: number
  harnesses?: number
  subagents?: number
  proactive_rules?: number
  services?: number
  llm_presets?: number
}

export interface ExtensionPackItem {
  id: string
  name: string
  version?: string
  visibility?: 'public' | 'private'
  description?: string
  author?: string
  category?: string
  icon?: string
  homepage?: string
  tags?: string[]
  permissions?: string[]
  enabled: boolean
  dir: string
  source?: string
  installed_at?: string
  counts: ExtensionPackCounts
  problems?: string[]
}

export interface ExtensionPackListReply {
  success: boolean
  dir?: string
  packs: ExtensionPackItem[]
  total?: number
  enabled?: number
  error?: string
}

export interface ExtensionPackOpReply {
  success: boolean
  id?: string
  enabled?: boolean
  pack?: ExtensionPackItem
  error?: string
}

export interface ExtensionServiceStatus {
  pack_id: string
  id: string
  name: string
  description?: string
  state: 'running' | 'external' | 'starting' | 'stopped' | 'error' | string
  pid?: number
  managed: boolean
  health_url?: string
  web_ui_url?: string
  log_path?: string
  last_error?: string
}

export interface ExtensionServicesReply {
  success: boolean
  services: ExtensionServiceStatus[]
  error?: string
}

export interface ExtensionServiceOpReply {
  success: boolean
  service?: ExtensionServiceStatus
  error?: string
}

export interface ExtensionLLMPresetItem {
  pack_id: string
  id: string
  name: string
  description?: string
  api_base: string
  default_model?: string
  models: string[]
  service_id?: string
  has_key_source?: boolean
}

export interface ExtensionLLMPresetsReply {
  success: boolean
  presets: ExtensionLLMPresetItem[]
  error?: string
}

export interface ApplyExtensionLLMPresetReply {
  success: boolean
  api_base?: string
  model?: string
  api_key_set?: boolean
  error?: string
}

export interface ExtensionRegistryEntry {
  id: string
  name: string
  version?: string
  description?: string
  path?: string
  category?: string
  icon?: string
  author?: string
  tags?: string[]
  capabilities?: string[]
  installed: boolean
  enabled: boolean
}

export interface ExtensionRegistryReply {
  success: boolean
  source?: string
  repo_source?: string
  updated_at?: string
  entries: ExtensionRegistryEntry[]
  error?: string
}

export interface ExportExtensionPackReply {
  success: boolean
  dir?: string
  installed?: boolean
  manifest?: Record<string, any>
  error?: string
}

export interface AdminStepTrace {
  task_id: string
  step_index: number
  action: string
  input?: string
  output?: string
  duration_ms: number
  error?: string
  created_at: number
}

export interface EffectiveHarnessDTO {
  harness_id: string
  harness_label?: string
  profile: string
  canvas: string
  max_iterations: number
  active_packs_count: number
  proactive_enabled: boolean
  autonomous_enabled: boolean
}

export interface UnifiedCapabilityHubReply {
  success: boolean
  experts: Array<{ id: string; name: string; summary: string; category: string; source: string; starters?: string[] }>
  skills: Array<{ id: string; name: string; description: string; scope: string }>
  workflows: Array<{ id: string; name: string; description: string; node_count: number }>
  apps: Array<{ id: string; name: string; description: string; kind: string; enabled: boolean }>
  extension_packs: ExtensionPackItem[]
  active_prompt_titles: string[]
  open_loops: ProactiveDelivery[]
  connectors_count: number
  effective_harness?: EffectiveHarnessDTO
  harnesses?: Array<{ id: string; name?: string; label?: string; desc?: string; profile: string; canvas: string }>
}

/** Work Team：一位智能体（管理智能体 'manager' 或成员的子智能体 id）的固定对话，附侧栏那一行要显示的内容。 */
export interface TeamThread {
  agent_key: string
  session_id: string
  /** 这条对话里最新一句话，已压成一行。 */
  preview: string
  message_count: number
  updated_at: number
}

/** 一个项目的团队设定：名册、风格、项目设定、成员备注（后端 internal/agent TeamProfile）。 */
export interface TeamProfile {
  project_id: string
  style_id: string
  member_ids: string[]
  seeded: boolean
  /** 这个项目是做什么的，会告诉团队助理和成员。 */
  brief: string
  /** 成员在这个项目里要注意的，键是子智能体 id。 */
  member_notes: Record<string, string>
  /** 每位智能体的知识库，键是 "manager" 或子智能体 id。 */
  knowledge: Record<string, Array<{ id: string; title: string; body: string; updated_at?: number }>>
  updated_at: number
}

/** 团队成员给自己造的工具（只有这一类能在界面里删）。 */
export interface MemberTool {
  name: string
  description: string
  /** 造它的成员的名字。 */
  created_by: string
  created_at: number
  /** 它声明要读的环境变量。 */
  env_vars: string[]
}

export type TeamHandoffStatus = 'running' | 'waiting' | 'done' | 'failed' | 'canceled'

/** 管理智能体派给一位成员的一件活。 */
export type TaskGraphStatus = 'running' | 'waiting' | 'done' | 'failed' | 'canceled'
export type GraphTaskStatus = TeamHandoffStatus | 'pending' | 'skipped'

/** A graph the management agent handed to the team (internal/agent TeamRun). */
export interface TeamRun {
  id: string
  session_id: string
  goal: string
  status: TaskGraphStatus
  max_concurrent: number
  summary: string
  created_at: number
  updated_at: number
}

/** One node of a graph (internal/agent TeamTask); handoff_id is its board record once it started. */
export interface TeamTask {
  id: string
  run_id: string
  local_id: string
  agent_id: string
  agent_name: string
  title: string
  task: string
  depends_on: string[]
  status: GraphTaskStatus
  handoff_id: string
  result: string
  seq: number
  updated_at: number
}

export interface TaskGraph { run: TeamRun; tasks: TeamTask[] }

export interface TeamHandoff {
  id: string
  session_id: string
  agent_id: string
  agent_name: string
  title: string
  task: string
  status: TeamHandoffStatus
  result: string
  created_at: number
  updated_at: number
}

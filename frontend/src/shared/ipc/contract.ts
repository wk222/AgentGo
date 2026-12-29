// 前端 → Go AppService 的 IPC 契约：方法名 → [参数元组, 返回值]。
// 参数与 Go 方法签名一一对应（internal/bridge）；新增后端方法时先在这里登记，
// wailsCall 才会给出参数/返回类型检查。未登记的方法仍可用旧签名调用（返回 unknown）。
import type {
  APITestResult, TaskGraph, AgentPackExportReply, AgentPackImportReply, AgentPackInspectReply, AgentPackManifestReply, AgentPackImportResultReply, AppInfo, ArtifactRecord, BrowserFrameReply, BrowserSettingsReply, CallTraceEvent, BackgroundTask, CapabilityGrant, CompletionReply, ConfigEntry, DiagnosticsExport, DiagnosticsSnapshot, ExpertInfo, ExpertListReply, ForkSessionReply, FrictionReply, MemberTool, GovernanceAuditReply, GovernancePolicyReply, HooksStatus, IMLoginState, IMSaveRequest, IMStatus, KanbanBoardReply, KanbanTaskReply, MCPConnectorList, MCPConnectorRequest, MCPTestResult, MemoryContradiction, MemoryRecord, NewSessionWithExpertReply, PackItemReply, PathGrantRevokeReply, PathGrantsReply, PatternRuleItem, SessionExpertReply, TeamHandoff, TeamProfile, TeamThread,
  MemoryTreeNode, MemoryTreeOverview, MemoryGraphData, ApplyTruthReply, ContextReport, FeatureFlagsReply, FlowgramReply, LLMConfigReply, ProjectInfo, ProjectListReply, Reply, ResolveApplyTruthReply, SessionExport, SessionMessagesPageReply, SessionPageReply, SessionSearchHit, SessionSummary, TerminalInfo,
  RunningWork, TruthResolution, UsageSummary, WorkflowDefinition, WorkflowLineageEntry, WorkspaceEntry, WorkspaceInfoReply,
  ProactiveSettings, ProactiveSettingsReply, ProactiveInboxReply, ActiveWatchesReply, ProactiveReportDTO, ProactiveDelivery, ProactiveMuteRule,
  ProactiveWorldStateReply, ProactiveSystemOverviewReply, AdminDurableTaskDTO, AdminStepTrace, ArmorBreakStatusReply, ExtensionPackListReply, ExtensionPackOpReply, ExtensionRegistryReply, ExportExtensionPackReply, ExtensionServicesReply, ExtensionServiceOpReply, ExtensionLLMPresetsReply, ApplyExtensionLLMPresetReply, UnifiedCapabilityHubReply, UserPropositionDTO,
} from './types'
import type { FileSearchResult, GitStatusItem, WorkspaceReviewChange } from '../../features/workspace/types'
import type { ApprovalRow, QuestionRow } from '../../features/tasks/pendingModel'
import type { RunRow, StepRow } from '../../features/tasks/workflowRunsModel'
import type { SubagentDef } from '../../features/extensions/subagentsModel'
import type { GatewayStatus } from '../../features/settings/gatewayModel'
import type { RollbackPreview, RollbackResult, TurnCheckpoint } from '../../stores/turnCheckpointModel'

type M<A extends unknown[], R> = { args: A; ret: R }

// 一个插件的状态。missing 是「声明需要但没有提供者」的服务名，是 skipped 的常见原因。
export type PluginStatusItem = {
  name: string
  state: string
  error?: string
  missing?: string[]
  provides?: string[]
  inject?: string[]
  optional?: string[]
  disabled?: boolean
  protected?: boolean
}

// 插件之间经服务形成的依赖边。resolved=false 表示这条依赖现在满足不了。
export type PluginEdgeItem = {
  from: string
  to: string
  service: string
  optional?: boolean
  resolved: boolean
}

export type PluginGraphReply = { nodes: PluginStatusItem[]; edges: PluginEdgeItem[] }

// dump 的结果。manifest_error 有值时说明清单读不了，正在用内置列表。
export type PluginDumpReply = {
  success: boolean
  error?: string
  nodes?: PluginStatusItem[]
  edges?: PluginEdgeItem[]
  manifest_path?: string
  manifest_error?: string
  manifest_names?: string[]
  // 清单里有、这一版没有的插件。从别处拷来的清单会这样，不说就等于「它什么都没做」。
  manifest_missing?: string[]
}

export interface IpcContract {
  SelectWorkspaceDirectory: M<[], {success: boolean; cancelled?: boolean; path?: string; error?: string}>
  EnhancePrompt: M<[text: string], {success: boolean; text?: string; error?: string}>
  GetCreationCenter: M<[], Record<string, any>>
  ExtensionVersions: M<[action: string, payload: string], Record<string, any>>
  // 项目：AgentGo 记住的工作文件夹，最近打开的在前；active_id 是当前工作区所在的那个。
  ListProjects: M<[], ProjectListReply>
  // 只登记不切换；目录必须真实存在，拼错的路径不会变成项目。
  AddProject: M<[path: string], Reply<{ project?: ProjectInfo }>>
  // 切到某个项目的工作区。忙时和 SetWorkspaceRoot 一样返回 busy + holders。
  OpenProject: M<[projectID: string], Reply<{ project?: ProjectInfo; workspace?: Record<string, unknown> }>>
  // 只改显示名，root（也就是身份）不变。
  RenameProject: M<[projectID: string, name: string], Reply<{ project?: ProjectInfo }>>
  // 当前项目不能移除；会话和任务保留路径快照，历史仍可读。
  RemoveProject: M<[projectID: string], Reply>
  // 给没有归属的老对话手动归类；已经有项目的对话不会被改。
  AssignSessionProject: M<[sessionID: string, projectID: string], Reply<{ project?: ProjectInfo }>>
  // 会话 / 模式
  ListSessions: M<[], SessionSummary[]>
  // 分页读会话（offset 从最新一条起跳）：侧栏按页加载，has_more 说明后面还有，不必先读全部
  ListSessionsPage: M<[offset: number, limit: number], SessionPageReply>
  NewSession: M<[title: string], Reply>
  // cancelled 表示删除前已发出停止信号；stopped 表示那轮运行确实已经退出
  DeleteSession: M<[sessionID: string], Reply<{ id?: string; cancelled?: boolean; stopped?: boolean }>>
  // 重命名：返回清理后（单行、≤80 字）实际保存的标题；导出：生成 Markdown，url 可下载，filename 是建议的保存名
  RenameSession: M<[sessionID: string, title: string], Reply<{ id?: string; title?: string }>>
  ExportSession: M<[sessionID: string], Reply<Partial<SessionExport>>>
  // 在所有对话的文字里找词（用户和助理说过的话，不含工具输出）：每个对话一条，最近的在前；空词返回空列表
  SearchSessions: M<[query: string, limit: number], Reply<{ query?: string; hits?: SessionSearchHit[] }>>
  // 分叉：把整条对话（消息、模型上下文、模式、计划任务）复制成一条新对话，原对话不动；
  // 原对话正在运行或停在审批上时拒绝（success=false, busy=true）。title 为空则自动取「原标题（分叉）」
  ForkSession: M<[sessionID: string, title: string], Reply<ForkSessionReply>>
  // 专家：一份「这条对话以什么角色工作」的规则（官方内置 + 用户目录 + 工作区 .agentgo/experts/）。
  // 绑定只影响之后的消息，不改审批和沙箱；key 可以是 id 或名字，expert 为空 = 取消专家
  ListExperts: M<[], Reply<ExpertListReply>>
  GetExpert: M<[key: string], Reply<{ expert?: ExpertInfo }>>
  GetSessionExpert: M<[sessionID: string], Reply<SessionExpertReply>>
  SetSessionExpert: M<[sessionID: string, expert: string], Reply<SessionExpertReply>>
  NewSessionWithExpert: M<[title: string, expert: string], Reply<NewSessionWithExpertReply>>
  // Work Team 的专家文件（管理智能体 team-manager，或成员 team-m-<子智能体 id>）：整份文件（头部 + 规则）写进用户专家目录，别的 id 一律拒绝
  SaveTeamExpert: M<[id: string, text: string], Reply<{ id?: string; path?: string }>>
  // Work Team 每个智能体只有一条固定对话：agent_key 是 'manager' 或成员的子智能体 id；清空上下文 = 解绑，旧对话留在库里
  GetTeamThreads: M<[], Reply<{ threads?: TeamThread[] }>>
  BindTeamThread: M<[agentKey: string, sessionID: string], Reply>
  ClearTeamThread: M<[agentKey: string], Reply>
  // Work Team 属于项目（当前打开的工作文件夹）：名册、风格、项目设定、成员备注是该项目的团队设定；对话和派活也按项目分。
  // profile 为 null = 该项目还没存过；any_profile = 是否有任何项目存过（决定能否沿用项目功能之前的旧名册）。
  // SaveTeamProfile 的 projectID 是页面读设定时的项目，切换后迟到的写入会被拒绝。
  GetTeamProfile: M<[], Reply<{ project_id?: string; profile?: TeamProfile | null; any_profile?: boolean }>>
  SaveTeamProfile: M<[projectID: string, profileJSON: string], Reply<{ profile?: TeamProfile }>>
  // 管理智能体派给成员的活（对话记录里不留工具调用，这是唯一的底账），新的在前
  ListTeamHandoffs: M<[limit: number], Reply<{ handoffs?: TeamHandoff[] }>>
  // 成员给自己造的工具，新的在前；删除只认成员自制的，内置工具和别处造的会被拒绝
  ListMemberTools: M<[], Reply<{ tools?: MemberTool[] }>>
  DeleteUserCreatedTool: M<[name: string], Reply<{ name?: string }>>
  CancelHandoff: M<[id: string], Reply<{ state?: 'running' | 'waiting' | 'stale' }>>
  // 经理一次交给团队的任务图（run_task_graph）：每张图带它的任务；取消 = 没开始的不再开始，进行中和等批准的按单个任务停掉
  ListTaskGraphs: M<[limit: number], Reply<{ graphs?: TaskGraph[] }>>
  CancelTaskGraph: M<[runID: string], Reply<{ stopped?: number }>>
  // cancelled 是被发了停止信号的会话数；stopped 表示它们是不是都真的停了
  DeleteSessionsBatch: M<[sessionIDs: string[]], Reply<{ deleted?: number; cancelled?: number; stopped?: number }>>
  DeleteOtherSessions: M<[keepSessionID: string], Reply<{ deleted?: number; keep_id?: string; cancelled?: number; stopped?: boolean }>>
  DeleteSessionsByTitle: M<[title: string, keepSessionID: string], Reply<{ deleted?: number; cancelled?: number; stopped?: boolean }>>
  GetSessionMessages: M<[sessionID: string], Reply>
  // 分页读消息（offset 从最新一条起跳，页内仍是从旧到新）；total 是整条对话的长度
  GetSessionMessagesPage: M<[sessionID: string, offset: number, limit: number], SessionMessagesPageReply>
  GetRunEvents: M<[sessionID: string, afterSeq: number, limit: number], Reply<{ session_id?: string; events?: unknown[]; run?: { run_id?: string; status?: string; error?: string; seq?: number } }>>
  GetSessionModeForSession: M<[sessionID: string], Reply>
  SetSessionMode: M<[profile: string, canvas: string], Reply>
  SetSessionModeForSession: M<[sessionID: string, profile: string, canvas: string], Reply>
  SetSessionHarness: M<[sessionID: string, harnessID: string], Reply>
  StopSession: M<[sessionID: string], Reply>
  CancelEngineSession: M<[sessionID: string], Reply>
  CancelEngineRun: M<[runID: string], Reply>
  CancelAgentRun: M<[sessionID: string], Reply>
  SteerSession: M<[sessionID: string, instruction: string], Reply<{ steered?: boolean }>>
  UploadAttachment: M<[base64Data: string, mimeType: string], string>
  // 拖入聊天的文件：优先按「名称+大小+修改时间」找回原路径，找不到再复制进工作区 uploads/
  ResolveDroppedFile: M<[name: string, size: number, modifiedMs: number], {success: boolean; path?: string}>
  ImportChatFile: M<[name: string, base64Data: string], {success: boolean; path?: string; name?: string; bytes?: number; reused?: boolean; error?: string}>

  // 审批 / 交互
  ResolveApproval: M<[approvalID: string, approved: boolean, note: string, finalArgs: string], Reply>
  // 记录决定后立即返回，续跑在后台进行并通过 engine:event 报告（done 载荷带 resume=true）。
  // 桌面端用这个：批准不再阻塞一次调用，界面也不必等 16 分钟超时才知道结果。
  ResolveApprovalAsync: M<[approvalID: string, approved: boolean, note: string, finalArgs: string], Reply<{ accepted?: boolean }>>
  // pattern：存成「同类命令」规则（工具 + 命令前缀，限当前工作区，重启后仍在）；不适合做规则的命令只批准本次（remembered 为空）
  ApproveAndRemember: M<[approvalID: string, scope: 'call' | 'tool' | 'pattern', note: string], Reply<{ remembered?: string; pattern?: string; remember_note?: string }>>
  ListPatternRules: M<[], Array<{ tool: string; prefix: string; workspace: string; created_at: string }>>
  RemovePatternRule: M<[tool: string, prefix: string], Reply>
  // 本会话里"这个工具不再问"的工具名。审批摩擦的另一半：被问烦了之后，得能看见自己放开了什么。
  ListRememberedTools: M<[sessionID: string], string[]>
  // 工作区外已批准的目录。这些是磁盘上记着的，重启后依然有效，所以要能查看和收回。
  ListPathGrants: M<[workspaceRoot: string], PathGrantsReply>
  RevokePathGrant: M<[workspaceRoot: string, path: string], PathGrantRevokeReply>
  RevokeAllPathGrants: M<[workspaceRoot: string], PathGrantRevokeReply>
  // 分享包：把工作流 / 动态工具 / 内部应用打成一个 .agentpack 带走，或装回来。
  // 导入带可执行代码的包需要 confirm=true；否则返回 need_confirm 预览，界面不能跳过这一步。
  ExportAgentPack: M<[title: string, workflows: string[], toolNames: string[], innerapps: string[], outPath: string], AgentPackExportReply>
  InspectAgentPack: M<[path: string], AgentPackInspectReply>
  ImportAgentPack: M<[path: string, confirm: boolean, overwrite: boolean], AgentPackImportReply>
  // 任务看板：用户自己的待办板（三列：todo / doing / done）。和运行中的后台任务不是一回事。
  ListKanbanBoards: M<[], KanbanBoardReply[]>
  ListKanbanTasks: M<[boardID: string], KanbanTaskReply[]>
  CreateKanbanTask: M<[boardID: string, title: string, status: string], Reply>
  UpdateKanbanTaskStatus: M<[taskID: string, status: string], Reply>
  AnswerQuestion: M<[interruptID: string, answerJSON: string], Reply>
  ResolveA2UIInteraction: M<[interactID: string, action: string, dataJSON: string], Reply>
  CancelA2UIInteraction: M<[interactID: string], Reply>

  // LLM / 设置
  GetContextReport: M<[sessionId: string], { success?: boolean; available?: boolean; session_id?: string; report?: ContextReport }>
  GetLLMConfig: M<[], LLMConfigReply>
  SetLLMConfig: M<[apiBase: string, apiKey: string, model: string, fallbackModel: string], Reply>
  TestLLM: M<[], APITestResult>
  LoadAzureLunaConfig: M<[], Reply>
  LoadDeepSeekConfig: M<[model: string], Reply>
  GetFeatureFlags: M<[], FeatureFlagsReply>
  // 操作确认方式 strict / balanced / open：改文件、执行命令前要不要逐次询问（设置后立即对新的工具调用生效）
  GetGovernancePolicy: M<[], GovernancePolicyReply>
  SetGovernanceControlMode: M<[mode: 'strict' | 'balanced' | 'open'], GovernancePolicyReply>
  // 按操作面覆盖档位（hostShell / fileEdit / computer / mcp / toolMutation / delegation / other）。
  // 传空对象表示全部跟随全局档位。未知的操作面或档位会被拒绝，不会被静默忽略。
  SetGovernanceSurfaces: M<[surfaces: Record<string, string>], GovernancePolicyReply>
  // 所有对话最近的操作记录（新的在前）。limit ≤ 0 取默认条数，sinceUnix > 0 只要这个时间（Unix 秒）之后的
  ListGovernanceAudit: M<[limit: number, sinceUnix: number], GovernanceAuditReply>
  // 审批摩擦：这段时间里运行时打断了几次、每次等了多久。sinceUnix = 0 看全部历史。
  // 看的是"每会话问了几次"，不是"多少工具标了需要审批"——纸面宽松也可能每次编辑都打断。
  GetApprovalFriction: M<[sinceUnix: number], FrictionReply>
  // 不打诊断包就能看的几项：日志、数据目录、数据库在哪，以及会话数。
  GetDiagnostics: M<[], DiagnosticsSnapshot>
  // 内联补全（FIM）：给光标前后的代码，返回该插入的内容。前端据此显示 ghost text。
  GenerateCompletion: M<[prefix: string, suffix: string, language: string], CompletionReply>
  // 插件：这台机器实际在跑什么。dump 比 list 多三件事——每个插件的依赖是否满足、
  // 生效的清单文件是哪个、清单里写了但这一版没有的名字。
  ListPlugins: M<[], PluginStatusItem[]>
  PluginGraph: M<[], PluginGraphReply>
  PluginDump: M<[], PluginDumpReply>
  GetArmorBreakStatus: M<[], ArmorBreakStatusReply>
  SetArmorBreakConfig: M<[mode: 'auto' | 'on' | 'off', confirm: boolean], ArmorBreakStatusReply>
  ListExtensionPacks: M<[], ExtensionPackListReply>
  InstallExtensionPack: M<[source: string, subdir: string], ExtensionPackOpReply>
  SetExtensionPackEnabled: M<[id: string, enabled: boolean], ExtensionPackOpReply>
  UninstallExtensionPack: M<[id: string], ExtensionPackOpReply>
  ReloadExtensionPacks: M<[], ExtensionPackListReply>
  ListExtensionRegistry: M<[source: string], ExtensionRegistryReply>
  ExportExtensionPack: M<[reqJSON: string], ExportExtensionPackReply>
  ListExtensionServices: M<[], ExtensionServicesReply>
  RestartExtensionService: M<[packID: string, serviceID: string], ExtensionServiceOpReply>
  ListExtensionLLMPresets: M<[], ExtensionLLMPresetsReply>
  ApplyExtensionLLMPreset: M<[packID: string, presetID: string, modelOverride: string], ApplyExtensionLLMPresetReply>
  GetUnifiedCapabilityHub: M<[], UnifiedCapabilityHubReply>
  // 重载 = 重启该插件和依赖它的插件（失败的也会重试）；停止 = 停掉它和依赖它的，直到再次重载。
  // 都只改当前进程，重启后以清单为准。
  // 没人点的审批 / 没人答的提问：换会话或重开窗口后，对话看上去卡住，其实在等它们。
  // 注意 ListPendingQuestions 的 DTO 没有 json 标签，字段是 ID / SessionID / Prompt。
  // 网关只由环境变量 AGENTGO_GATEWAY_ADDR / _PORT 决定，界面只读；清单只描述不授权。
  GetGatewayStatus: M<[], GatewayStatus>
  GetCapabilityInventory: M<[format: 'json' | 'text', withSchemas: boolean], Reply<{ counts?: Record<string, number> }>>
  ListPendingApprovals: M<[], ApprovalRow[]>
  ListPendingQuestions: M<[], QuestionRow[]>
  DiscardPendingQuestion: M<[id: string], boolean>
  // 子智能体：name 和 system_prompt 必填；Delete 按 id「或」name 匹配（同名会一起删），所以界面按 id 删并拦同名。
  ListSubagents: M<[limit: number], SubagentDef[]>
  UpsertSubagent: M<[defJSON: string], Reply<{ subagent?: SubagentDef }>>
  DeleteSubagent: M<[idOrName: string], Reply>
  SeedSubagents: M<[], Reply<{ seeded?: number }>>
  RunSwarm: M<[sessionID: string, topic: string, agentIDsJSON: string], Reply<{ summary?: string; session_id?: string }>>
  StartSwarmTask: M<[sessionID: string, topic: string, agentIDsJSON: string], Reply<{ task_id?: string; session_id?: string }>>
  ReloadPlugin: M<[name: string], Reply<{ status?: PluginStatusItem }>>
  StopPlugin: M<[name: string], Reply<{ status?: PluginStatusItem }>>
  SetPluginEnabled: M<[name: string, enabled: boolean], Reply<{ enabled?: boolean; persisted?: boolean; status?: PluginStatusItem }>>
  // 浏览器设置：浏览器程序路径（非 Chrome/Edge 时，如奇安信）+ 允许打开的内网主机；保存后立即生效，不用重启
  GetBrowserFrame: M<[lastKey: string], BrowserFrameReply>
  // 同事在“浏览器”页签的地址栏里自己打开网页（没写 http/https 时自动补）；内网主机视为他同意并记住
  OpenBrowserPage: M<[address: string], Reply<{ url?: string; title?: string }>>
  // “浏览器”页签画面的大小（CSS 像素）：网页按这个大小排版，1:1 显示而不是缩小一个更宽的页面
  SetBrowserViewport: M<[width: number, height: number], Reply>
  SendBrowserInput: M<[kind: string, x: number, y: number, deltaY: number, text: string], Reply>
  SetBrowserWindow: M<[mode: string], BrowserSettingsReply>
  GetBrowserSettings: M<[], BrowserSettingsReply>
  SetBrowserSettings: M<[path: string, privateHosts: string], BrowserSettingsReply>
  GetMemorySettings: M<[], { total_tokens: number; automatic_tokens: number; hierarchy: boolean }>
  SetMemorySettings: M<[totalTokens: number, automaticTokens: number, hierarchy: boolean], Reply>
  GetConfigSnapshot: M<[], ConfigEntry[]>
  // 用量与诊断：近 N 天模型用量（按模型/按天）、当前版本、一键生成可发给维护人员的诊断包（不含对话/记忆内容与密钥）
  GetUsageSummary: M<[days: number], Reply<Partial<UsageSummary>>>
  GetAppInfo: M<[], AppInfo>
  ExportDiagnostics: M<[], Reply<Partial<DiagnosticsExport>>>
  // 用户钩子：<数据目录>/hooks.json 里列的脚本，在工具调用前后、收到消息时、一轮结束后运行。只读状态 + 立即重读
  GetHooksStatus: M<[], HooksStatus>
  ReloadHooks: M<[], HooksStatus>
  // 请求级调试串联：默认关闭；只在内存里留最近几个会话，密钥已隐藏
  GetCallTrace: M<[sessionID: string, runID: string, callID: string], Reply<{ enabled?: boolean; sessions?: string[]; events?: CallTraceEvent[] }>>
  SetCallTrace: M<[enabled: boolean], Reply<{ enabled?: boolean }>>
  ClearCallTrace: M<[sessionID: string], Reply>
  // 对话里交付的文件（deliver_file）：列出当前状态；移除后删除下载副本，内容不变的同一文件不会被再次交付
  ListSessionArtifacts: M<[sessionID: string], Reply<{ artifacts?: ArtifactRecord[] }>>
  RemoveArtifact: M<[sessionID: string, artifactID: string], Reply<{ artifact?: ArtifactRecord }>>
  // 聊天软件（Telegram/飞书/钉钉/企微/微信/Discord）：读写 <数据目录>/channels.yml 并立即重连；密钥只回「是否已填」。失败时 Promise 拒绝，消息是原因
  GetIMStatus: M<[], IMStatus>
  SaveIMChannel: M<[req: IMSaveRequest], IMStatus>
  RemoveIMChannel: M<[platform: string], IMStatus>
  ReloadIM: M<[], IMStatus>
  // 连接器（MCP）：在这里添加的存在 <数据目录>/mcp_servers.json，每次启动自动连接；密钥只写不读（只回名字/是否已填）。
  // 保存会先真的连一次，连不上就不保存、原来的连接不动；失败时 Promise 拒绝，消息是英文原因
  ListMCPConnectors: M<[], MCPConnectorList>
  SaveMCPConnector: M<[req: MCPConnectorRequest], MCPConnectorList>
  SetMCPConnectorEnabled: M<[name: string, enabled: boolean], MCPConnectorList>
  RemoveMCPConnector: M<[name: string], MCPConnectorList>
  TestMCPConnector: M<[req: MCPConnectorRequest], MCPTestResult>
  StartWeixinLogin: M<[], IMLoginState>
  GetWeixinLoginState: M<[], IMLoginState>
  CancelWeixinLogin: M<[], IMLoginState>
  ListRegisteredTools: M<[], string[]>
  ListSkills: M<[], Reply[]>
  GetSkillContext: M<[skillIDs: string[]], string>
  ListScheduledJobs: M<[], Reply[]>
  CreateScheduledJob: M<[title: string, spec: string, prompt: string, sessionID: string], Reply>
  ToggleScheduledJob: M<[id: string, enabled: boolean], Reply<{ enabled?: boolean }>>
  TriggerScheduledJobNow: M<[id: string], Reply>
  DeleteScheduledJob: M<[id: string], Reply>
  GetRuntimeThreadOverview: M<[], Reply>
  ClearFinishedTrackedRuns: M<[], Reply<{ cleared?: number }>>
  ListBackgroundTasks: M<[limit: number], BackgroundTask[]>
  StartBackgroundTask: M<[kind: string, sessionID: string, prompt: string], Reply>
  CancelBackgroundTask: M<[taskID: string], Reply>
  GetRunningWork: M<[], RunningWork>
  ListAdminTasks: M<[limit: number, offset: number], AdminDurableTaskDTO[]>
  CreateAdminDurableTask: M<[goal: string], Reply<{ id?: string; goal?: string; steps?: string[]; status?: string }>>
  GetAdminTaskTraces: M<[taskID: string], AdminStepTrace[]>
  PauseAdminTask: M<[taskID: string], Reply>
  ResumeAdminTask: M<[taskID: string], Reply>
  CancelAdminTask: M<[taskID: string], Reply>
  RetryAdminTask: M<[taskID: string], Reply>
  TakeOverAdminTask: M<[taskID: string, humanResult: string], Reply>
  DiagnoseAdminTask: M<[taskID: string], string>
  ListCapabilityGrants: M<[kind: string], CapabilityGrant[]>
  TransitionCapabilityGrant: M<[id: string, status: string], void>
  VerifyCapabilityGrant: M<[id: string, result: string], void>

  // 工作区 / 文件 / Git / Review
  GetWorkspaceInfo: M<[], WorkspaceInfoReply>
  SetWorkspaceRoot: M<[path: string], WorkspaceInfoReply>
  ListWorkspace: M<[relPath: string], WorkspaceEntry[]>
  ListWorkspaceDir: M<[relPath: string], WorkspaceEntry[]>
  ReadWorkspaceFile: M<[relPath: string], Reply>
  WriteWorkspaceFile: M<[relPath: string, content: string], Reply>
  DeleteWorkspacePath: M<[relPath: string], Reply>
  RenameWorkspacePath: M<[oldPath: string, newPath: string], Reply>
  SearchFiles: M<[pattern: string, maxResults: number], string[]>
  WorkspaceDiagnostics: M<[], Reply<{ total?: number }>>
  WorkspaceFileDiff: M<[relPath: string], Reply<{ original_content?: string; modified_content?: string }>>
  WorkspaceGitStage: M<[relPath: string], Reply>
  WorkspaceGitUnstage: M<[relPath: string], Reply>
  BeginWorkspaceReview: M<[sessionID: string], Reply>
  AcceptAllWorkspaceReview: M<[sessionID: string], Reply>
  RejectAllWorkspaceReview: M<[sessionID: string], Reply>
  // 按轮回退：每轮开始前后端按内容存一份工作区文件（只在内存里，重启即失效；超过 8 MB 的文件与
  // .git、node_modules 等被忽略的目录不在内）。List 只给当前工作区里还能回退的轮次；Preview 不改任何文件，
  // busy 非空表示现在有运行或待审批、不能回退；Rollback 回退前会自动存一份现状（undo_checkpoint_id 可用来撤销），
  // 个别文件写不回去时 success=false 但 result 仍在，要逐项告诉用户。
  ListTurnCheckpoints: M<[sessionID: string], Reply<{ enabled?: boolean; checkpoints?: TurnCheckpoint[] }>>
  PreviewTurnRollback: M<[sessionID: string, checkpointID: string], Reply<{ preview?: RollbackPreview; more?: number; busy?: string }>>
  RollbackToTurn: M<[sessionID: string, checkpointID: string], Reply<{ result?: RollbackResult; undo_checkpoint_id?: string; busy?: boolean }>>

  CreateWorkspaceDir: M<[relPath: string], Reply>
  CreateWorkspaceFile: M<[relPath: string], Reply>
  WorkspaceReadBase64: M<[relPath: string], Reply<{ data_url?: string; size?: number }>>
  WorkspaceSearch: M<
    [query: string, isRegex: boolean, matchCase: boolean, matchWholeWord: boolean, includePattern: string, excludePattern: string, maxResults: number],
    Reply<{ results?: FileSearchResult[]; totalMatches?: number; totalFiles?: number }>
  >
  GenerateInlineEdit: M<
    [filePath: string, language: string, selectedText: string, contextBefore: string, contextAfter: string, instruction: string],
    Reply<{ replacement?: string }>
  >
  // 只有本地分支（git branch --list）；分离头指针时 current 形如 "(HEAD detached at …)"，别当分支名；
  // 其他 worktree 里检出的分支行首带 "+ "。checkout 失败时 git 的原话在 output / error。
  WorkspaceGitCheckout: M<[branch: string], Reply<{ output?: string }>>
  WorkspaceGitStatus: M<[], Reply<{ branch?: string; staged?: GitStatusItem[]; unstaged?: GitStatusItem[]; untracked?: GitStatusItem[] }>>
  WorkspaceGitCommit: M<[message: string], Reply>
  WorkspaceGitBranches: M<[], Reply<{ branches?: string[]; current?: string }>>
  ListWorkspaceReview: M<[sessionID: string], Reply<{ active?: boolean; changes?: WorkspaceReviewChange[]; skipped_count?: number }>>
  WorkspaceReviewFile: M<[sessionID: string, relPath: string], Reply<{ original_content?: string; modified_content?: string }>>
  AcceptWorkspaceReviewFile: M<[sessionID: string, relPath: string], Reply>
  RejectWorkspaceReviewFile: M<[sessionID: string, relPath: string], Reply>

  // 终端
  TerminalCreate: M<[id: string, shell: string, cwd: string, cols: number, rows: number], TerminalInfo>
  ExecuteTerminalCommand: M<[command: string], Reply<{ stdout?: string }>>
  TerminalList: M<[], TerminalInfo[]>
  TerminalWrite: M<[id: string, data: string], void>
  TerminalResize: M<[id: string, cols: number, rows: number], void>
  TerminalClose: M<[id: string], void>

  // 记忆
  ListMemories: M<[limit: number], MemoryRecord[]>
  GetMemoryGraph: M<[centerID: string], Reply>
  // 记忆图谱：mode=overview（关联最多的记忆）或 ego（center 的邻域，depth 1–3）；modalities 逗号分隔，空=全部；limit 1–300。只读。
  GetMemoryGraphView: M<[scope: string, mode: string, center: string, depth: number, modalities: string, limit: number], Reply<{ graph?: MemoryGraphData; not_found?: boolean }>>
  GetMemoryTree: M<[scope: string, nodeID: string], Reply<{ overview?: MemoryTreeOverview; node?: MemoryTreeNode; hierarchy?: boolean }>>
  LocateMemoryTreeNode: M<[scope: string, nodeID: string], Reply<{ chain?: MemoryTreeNode[] }>>
  RefreshMemoryTree: M<[scope: string], Reply<{ overview?: MemoryTreeOverview; hierarchy?: boolean }>>
  PreviewMemoryContext: M<
    [scope: string, query: string, tokens: number],
    Reply<{ prompt?: string; node_ids?: string[]; nodes?: MemoryTreeNode[]; budget?: number; tokens?: number; hierarchy?: boolean }>
  >
  // 改一条：只覆盖非零字段（content/scope/modality/importance>0/metadata），所以只发改过的；
  // 关联：relation 自由文本，(source,target) 唯一，重复只加权，后端不查 id 是否存在。
  ListMemoriesByScope: M<[scope: string, limit: number], MemoryRecord[]>
  UpdateMemory: M<[recordJSON: string], Reply<{ record?: MemoryRecord }>>
  LinkMemories: M<[sourceID: string, targetID: string, relation: string], Reply>
  MemoryContextPrompt: M<[scope: string], Reply>
  MemoryDistill: M<[scope: string], Reply>
  MemoryFeedback: M<[id: string, signal: string], Reply>
  MemoryGC: M<[], Reply>
  MemoryRecallQA: M<[query: string, scope: string, modality: string, limit: number], Reply<{
    query?: string
    elapsed_ms?: number
    count?: number
    prompt?: string
    records?: Array<MemoryRecord & { rank?: number; estimated_score?: number; why?: string }>
  }>>
  DetectMemoryContradictions: M<[newFact: string, scope: string], MemoryContradiction[]>
  ResolveMemoryTruth: M<[factAID: string, factBID: string], TruthResolution>
  ResolveAndApplyMemoryTruth: M<[factAID: string, factBID: string], ResolveApplyTruthReply>
  ApplyMemoryTruthResolution: M<[factAID: string, factBID: string, resolutionJSON: string], ApplyTruthReply>

  // Inner Apps
  ListInnerApps: M<[limit: number], Reply[]>
  InvokeInnerApp: M<[name: string, input: string, capability: string], Reply>
  OpenInnerAppSession: M<[name: string], Reply>
  OpenInnerAppWindow: M<[name: string], Reply>
  // Process apps: the local programs the agent builds (aap/1). Starting runs code on this computer.
  ListProcessApps: M<[], Reply>
  StartProcessApp: M<[name: string, restart: boolean], Reply>
  StopProcessApp: M<[name: string], Reply>
  VerifyProcessApp: M<[name: string], Reply>
  GetInnerAppPageHTML: M<[name: string], Reply>
  ReadInnerAppFile: M<[name: string, relPath: string], Reply>
  BuildInnerAppIteratively: M<[name: string, displayName: string, description: string, mode: string, workflowID: string, systemPrompt: string, maxIterations: number, overwrite: boolean], Reply>
  CallInnerAppSessionAPI: M<[name: string, sessionID: string, nonce: string, action: string, payloadJSON: string], Reply>

  // 工作流
  ListWorkflows: M<[], WorkflowDefinition[]>
  // 运行历史：workflowID 为空 = 所有工作流；时间是 Unix 秒。只读，续跑需要暂停那一刻才有的 checkpoint，历史里没有。
  ListWorkflowRuns: M<[workflowID: string, limit: number], RunRow[]>
  GetWorkflowRun: M<[runID: string], Reply<{ run?: RunRow; steps?: StepRow[] | null }>>
  SaveWorkflow: M<[def: WorkflowDefinition], Reply>
  RunWorkflow: M<[workflowID: string, input: string], Reply>
  ResumeWorkflow: M<[workflowID: string, checkPointID: string, interruptID: string, resumeJSON: string], Reply>
  // 检查点谱系：一次运行每次暂停都留一份快照（generation 从 1 起），用来挑更早的暂停点。
  ListWorkflowLineage: M<[checkPointID: string], Reply<{ entries?: WorkflowLineageEntry[] }>>
  // 时间旅行：从更早的暂停点继续；进度仍写回这次运行自己的检查点，被选中的那一代不变。
  ResumeWorkflowFromGeneration: M<[workflowID: string, checkPointID: string, generation: number, resumeJSON: string], Reply>
  GetWorkflowFlowgram: M<[workflowID: string], FlowgramReply>
  SaveWorkflowFlowgram: M<[workflowID: string, flowgramJSON: string], Reply>
  EnsureWorkflowHappyPath: M<[], Reply>
  OpenWorkflowWindow: M<[workflowID: string], Reply>

  // 主动式智能体与注意力收件箱
  GetProactiveSettings: M<[], ProactiveSettingsReply>
  SaveProactiveSettings: M<[payloadJSON: string], ProactiveSettingsReply>
  SetProactiveControl: M<[action: 'enable' | 'disable' | 'pause' | 'pause_tomorrow' | 'resume' | 'preset' | 'toggle_screen' | 'toggle_im' | 'toggle_tray', minutes: number, preset: '' | 'observe' | 'prepare' | 'autonomous'], Reply<{ settings?: ProactiveSettings; paused?: boolean; paused_until?: number; observer_running?: boolean }>>
  ListProactiveInbox: M<[limit: number, includeHandled: boolean], ProactiveInboxReply>
  ActOnProactiveItem: M<[id: string, action: 'accept' | 'apply_prepare' | 'run_task' | 'run_workflow' | 'spawn_expert' | 'open_app' | 'promote_workflow' | 'promote_cron' | 'promote_app' | 'start_durable_task' | 'ignore' | 'discard_prepare' | 'reject' | 'mute' | 'undo_autonomous', note: string], Reply<{
    item?: ProactiveDelivery
    workflow_id?: string
    workflow_name?: string
    workflow_output?: string
    job_id?: string
    job_spec?: string
    app_name?: string
    session_id?: string
    expert_id?: string
    open_app?: string
    task_id?: string
    admin_task_id?: string
    fork_dir?: string
  }>>
  UnmuteProactivePattern: M<[key: string], Reply<{ muted?: ProactiveMuteRule[] }>>
  TriggerProactiveScan: M<[], Reply<{ unread?: number; new_pattern?: number; new_model?: number }>>
  GetProactiveReport: M<[days: number], ProactiveReportDTO>
  ListActiveWatches: M<[], ActiveWatchesReply>
  PingDesktopActivity: M<[], Reply<{ at?: number }>>
  GetProactiveWorldState: M<[], ProactiveWorldStateReply>
  GetProactiveSystemOverview: M<[], ProactiveSystemOverviewReply>
  MatrixKernelLedger: M<[format: string, limit: number], string>
  ExportEvolvedAgentPack: M<[title: string], Reply<{ path?: string; extpack_path?: string; workflow_count?: number; app_count?: number }>>
  ManageUserProposition: M<[id: string, action: 'confirm' | 'delete'], Reply<{ user_model?: { updated_at?: number; propositions: UserPropositionDTO[] } }>>

  // 桌面窗口控制与伴随态（无边框窗口 / Spotlight 胶囊 / 轻提醒）
  GetWindowState: M<[], { desktop: boolean; maximized: boolean }>
  WindowMinimize: M<[], Reply>
  WindowToggleMaximize: M<[], Reply<{ maximized?: boolean }>>
  WindowClose: M<[], Reply>
  ToggleSpotlightWindow: M<[], Reply<{ visible?: boolean }>>
  HideAuxWindow: M<[name: string], Reply>
  FocusMainWindow: M<[page: string], Reply>
  ShowAmbientToast: M<[deliveryID: string], Reply>
  GenerateDailyBrief: M<[kind: string], Reply<{ created?: boolean; reason?: string; item?: ProactiveDelivery }>>
}

export type IpcMethod = keyof IpcContract
export type IpcArgs<K extends IpcMethod> = IpcContract[K]['args']
export type IpcRet<K extends IpcMethod> = IpcContract[K]['ret']

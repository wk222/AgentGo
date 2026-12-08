// Pure classification, filtering, and status formatting helpers for Mate's Extensions page.
import type { PluginStatusItem } from '@agentgo/shared/ipc/contract'

export type ExtensionVisibility = 'public' | 'private'
export type ExtensionGroup = 'extension' | 'core'
export type ExtensionTab = 'all' | 'public' | 'private'

export interface ExtensionMeta {
  label: string
  summary: string
  visibility: ExtensionVisibility
  group: ExtensionGroup
  icon: string
}

export interface PrivatePluginMetaInfo {
  label: string
  summary: string
}

export interface ClassifyOptions {
  privateIds?: ReadonlySet<string>
  privateMetas?: ReadonlyMap<string, PrivatePluginMetaInfo>
}

const KNOWN_PLUGINS: Record<string, ExtensionMeta> = {
  rekit: {
    label: '逆向工具箱 (ReKit)',
    summary: '提供二进制字符串提取、APK 检查、抓包分析、证据链记录等原生逆向能力。',
    visibility: 'public',
    group: 'extension',
    icon: 'Wrench',
  },
  officedoc: {
    label: 'Office 文档引擎',
    summary: '读写与生成 Word (.docx)、Excel (.xlsx)、PowerPoint (.pptx) 与 PDF 材料。',
    visibility: 'public',
    group: 'extension',
    icon: 'FileText',
  },
  browsercontrol: {
    label: '内置浏览器控制',
    summary: '网页导航、页面快照、点击输入与自动化表单填写，配合右侧实时停靠面板使用。',
    visibility: 'public',
    group: 'extension',
    icon: 'Globe',
  },
  codetools: {
    label: '代码工作区工具',
    summary: '文件检索、结构读取、增量编辑与工作区执行控制。',
    visibility: 'public',
    group: 'extension',
    icon: 'Code2',
  },
  docindex: {
    label: '本地文档索引',
    summary: '自动切片与全文检索本地长文档，支撑高精度问答与引用定位。',
    visibility: 'public',
    group: 'extension',
    icon: 'FileSearch',
  },
  visionocr: {
    label: '屏幕与图像 OCR',
    summary: '离线识别截图、扫描件与屏幕画面文字，供主动观察与文档整理调用。',
    visibility: 'public',
    group: 'extension',
    icon: 'ScanText',
  },
  visionadvisor: {
    label: '视觉分析顾问',
    summary: '结合界面截图与上下文分析布局、报错和视觉细节。',
    visibility: 'public',
    group: 'extension',
    icon: 'Eye',
  },
  'process-apps': {
    label: '本地自建程序托管',
    summary: '管理智能体为工作区编写并常驻运行的本地小程序进程。',
    visibility: 'public',
    group: 'extension',
    icon: 'Cpu',
  },
  declaredtools: {
    label: '自定义声明工具',
    summary: '加载工作区或数据目录 tools.json 中声明的外部 CLI/脚本工具。',
    visibility: 'public',
    group: 'extension',
    icon: 'Terminal',
  },
  userhooks: {
    label: '用户钩子脚本',
    summary: '在工具调用前后执行 hooks.json 中定义的安全校验或审计脚本。',
    visibility: 'public',
    group: 'extension',
    icon: 'Webhook',
  },
  im: {
    label: '聊天软件双向渠道',
    summary: '接入微信、企业微信、钉钉、飞书等外部聊天渠道与离座审批中继。',
    visibility: 'public',
    group: 'extension',
    icon: 'MessageSquare',
  },
  'coding-agent': {
    label: '编码智能体节点',
    summary: '在工作流与自动化流程中编排独立编码执行节点。',
    visibility: 'public',
    group: 'extension',
    icon: 'Workflow',
  },
}

const CORE_PLUGINS = new Set([
  'db', 'sessions', 'memory', 'kanban', 'taskhub', 'scheduler', 'triggers',
  'agent', 'eino', 'ide', 'model', 'gateway', 'tools', 'apps', 'extpacks',
  'governance', 'workspace', 'checkpoint', 'workflow', 'matrix',
])

const STATE_META: Record<string, { label: string; tone: 'ok' | 'warn' | 'bad' | 'idle' }> = {
  running: { label: '运行中', tone: 'ok' },
  pending: { label: '未启动', tone: 'idle' },
  disabled: { label: '已关闭', tone: 'idle' },
  stopped: { label: '已停止', tone: 'idle' },
  skipped: { label: '已跳过', tone: 'warn' },
  failed: { label: '启动失败', tone: 'bad' },
}

export interface ClassifiedExtension {
  name: string
  label: string
  summary: string
  visibility: ExtensionVisibility
  group: ExtensionGroup
  icon: string
  state: string
  stateLabel: string
  tone: 'ok' | 'warn' | 'bad' | 'idle'
  protected: boolean
  error: string
  missing: string[]
  raw: PluginStatusItem
}

export function classifyPlugin(node: PluginStatusItem, options?: ClassifyOptions): ClassifiedExtension {
  const name = String(node.name || '').trim()
  const known = KNOWN_PLUGINS[name]
  const privMeta = options?.privateMetas?.get(name)
  const isPrivate =
    Boolean(options?.privateIds?.has(name)) ||
    Boolean(privMeta) ||
    known?.visibility === 'private' ||
    name.toLowerCase().includes('private')
  const isCore = known ? known.group === 'core' : CORE_PLUGINS.has(name)
  const st = STATE_META[node.state] || { label: node.state || '未知', tone: 'idle' as const }
  return {
    name,
    label: privMeta?.label || known?.label || name,
    summary: privMeta?.summary || known?.summary || '系统扩展模块',
    visibility: isPrivate ? 'private' : 'public',
    group: isCore ? 'core' : 'extension',
    icon: isPrivate ? 'Lock' : (known?.icon || 'Puzzle'),
    state: node.state,
    stateLabel: st.label,
    tone: st.tone,
    protected: Boolean(node.protected),
    error: String(node.error || ''),
    missing: Array.isArray(node.missing) ? node.missing : [],
    raw: node,
  }
}

export function partitionExtensions(
  nodes: PluginStatusItem[],
  options?: ClassifyOptions,
): {
  privateExts: ClassifiedExtension[]
  publicExts: ClassifiedExtension[]
  corePlugins: ClassifiedExtension[]
} {
  const privateExts: ClassifiedExtension[] = []
  const publicExts: ClassifiedExtension[] = []
  const corePlugins: ClassifiedExtension[] = []

  for (const node of nodes) {
    const item = classifyPlugin(node, options)
    if (item.group === 'core') {
      corePlugins.push(item)
    } else if (item.visibility === 'private') {
      privateExts.push(item)
    } else {
      publicExts.push(item)
    }
  }
  const sortFn = (a: ClassifiedExtension, b: ClassifiedExtension) => a.label.localeCompare(b.label, 'zh-CN')
  privateExts.sort(sortFn)
  publicExts.sort(sortFn)
  corePlugins.sort(sortFn)
  return { privateExts, publicExts, corePlugins }
}

export function showSectionForTab(section: ExtensionVisibility, tab: ExtensionTab): boolean {
  return tab === 'all' || tab === section
}

export function armorModeLabel(mode?: string): string {
  switch ((mode || '').trim().toLowerCase()) {
    case 'on':
      return '强制开启'
    case 'off':
      return '已关闭'
    default:
      return '逆向自动生效'
  }
}

export interface PackContributionCounts {
  tools?: number
  hooks?: number
  prompt_sections?: number
  skills?: number
  experts?: number
  workflows?: number
  apps?: number
  mcp_servers?: number
  harnesses?: number
  subagents?: number
  proactive_rules?: number
  services?: number
  llm_presets?: number
}

export function summarizePackContributions(counts?: PackContributionCounts): string[] {
  if (!counts) return []
  const items: Array<[number | undefined, string]> = [
    [counts.services, '后台服务'],
    [counts.llm_presets, '模型预设'],
    [counts.tools, '工具'],
    [counts.hooks, '钩子'],
    [counts.prompt_sections, '提示词'],
    [counts.experts, '专家'],
    [counts.skills, '技能'],
    [counts.workflows, '工作流'],
    [counts.apps, '应用'],
    [counts.mcp_servers, 'MCP'],
    [counts.harnesses, '模式预设'],
    [counts.subagents, '子智能体'],
    [counts.proactive_rules, '主动规则'],
  ]
  const out: string[] = []
  for (const [n, label] of items) {
    if (typeof n === 'number' && n > 0) {
      out.push(`${n} ${label}`)
    }
  }
  return out
}

export function filterPacksByTab<T extends { visibility?: string }>(packs: T[], tab: ExtensionTab): T[] {
  if (tab === 'all') return packs
  return packs.filter((p) => {
    const isPriv = (p.visibility || '').toLowerCase() === 'private'
    return tab === 'private' ? isPriv : !isPriv
  })
}

export function serviceStateLabel(state?: string): { label: string; tone: 'ok' | 'warn' | 'err' | 'muted' } {
  switch ((state || '').toLowerCase()) {
    case 'running':
      return { label: '运行中', tone: 'ok' }
    case 'external':
      return { label: '外部复用', tone: 'ok' }
    case 'starting':
      return { label: '启动中', tone: 'warn' }
    case 'error':
      return { label: '异常', tone: 'err' }
    default:
      return { label: '已停止', tone: 'muted' }
  }
}

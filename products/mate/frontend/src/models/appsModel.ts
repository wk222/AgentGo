// Pure helpers for Mate's Micro-Apps (Agent Application) gallery: normalizing InnerApp entries,
// categorizing UI vs tool apps, tab counts, filtering, and office starter app ideas.

export type AppTab = 'all' | 'ui' | 'pinned'

export interface AgentAppCard {
  name: string
  displayName: string
  description: string
  kind: string
  enabled: boolean
  hasUI: boolean
  actionCount: number
}

export interface AppIdea {
  id: string
  title: string
  desc: string
  prompt: string
}

export const APP_IDEAS: ReadonlyArray<AppIdea> = [
  {
    id: 'weekly-board',
    title: '个人周报与待办看板',
    desc: '记录每天成果、拖延原因和下周计划，一键生成汇总文本',
    prompt: '请帮我做一个交互式“个人周报与待办看板”微应用（Inner App）：支持记录本周进展、重点阻塞和下周计划，支持按状态筛选并一键整理导出成给领导看的周报摘要，注册完成后打开给我试用。',
  },
  {
    id: 'quote-diff',
    title: '报价与表格核对器',
    desc: '粘入或选择两份清单，高亮显示单价变化与缺失条目',
    prompt: '请帮我做一个交互式“报价与清单核对器”微应用（Inner App）：可以输入或选择工作区里的两份数据，直观对比新增项、缺失项和金额/数量差异，并支持一键让搭档给出复核说明。',
  },
  {
    id: 'daily-form',
    title: '日常信息收集与汇总页',
    desc: '把零散汇报填进固定结构里，自动保存并随时汇总分析',
    prompt: '请帮我做一个交互式“日常收集与汇总表单”微应用（Inner App）：界面清爽直观，填写提交后能保存在工作区并随时汇总最近记录。',
  },
]

function str(v: unknown): string {
  return typeof v === 'string' ? v : v == null ? '' : String(v)
}

export function normalizeApps(raw: unknown): AgentAppCard[] {
  if (!Array.isArray(raw)) return []
  const out: AgentAppCard[] = []
  for (const r of raw) {
    if (!r || typeof r !== 'object') continue
    const o = r as Record<string, unknown>
    const name = str(o.name).trim()
    if (!name) continue
    const displayName = str(o.display_name || o.displayName || name).trim() || name
    const description = str(o.description).trim()
    const kind = str(o.kind).trim().toLowerCase() || 'tool'
    const enabled = o.enabled !== false
    const bundlePath = str(o.bundle_path || o.bundlePath).trim()
    const hasUI = Boolean(o.has_ui) || kind === 'ui' || bundlePath !== ''
    const actionCount = Array.isArray(o.actions) ? o.actions.length : 0
    out.push({ name, displayName, description, kind, enabled, hasUI, actionCount })
  }
  out.sort((a, b) => {
    if (a.enabled !== b.enabled) return a.enabled ? -1 : 1
    if (a.hasUI !== b.hasUI) return a.hasUI ? -1 : 1
    return a.displayName.localeCompare(b.displayName, 'zh-CN')
  })
  return out
}

export function appKindLabel(app: Pick<AgentAppCard, 'kind' | 'hasUI'>): string {
  if (app.hasUI || app.kind === 'ui') return '交互应用'
  if (app.kind === 'workflow') return '流程应用'
  return '工具应用'
}

export function filterApps(
  list: ReadonlyArray<AgentAppCard>,
  tab: AppTab,
  pinnedNames: ReadonlyArray<string>,
  query: string,
): AgentAppCard[] {
  const pinSet = new Set(pinnedNames)
  const q = query.trim().toLowerCase()
  return list.filter(app => {
    if (tab === 'ui' && !app.hasUI) return false
    if (tab === 'pinned' && !pinSet.has(app.name)) return false
    if (!q) return true
    return (
      app.displayName.toLowerCase().includes(q)
      || app.name.toLowerCase().includes(q)
      || app.description.toLowerCase().includes(q)
    )
  })
}

export function countAppTabs(
  list: ReadonlyArray<AgentAppCard>,
  pinnedNames: ReadonlyArray<string>,
): Record<AppTab, number> {
  const pinSet = new Set(pinnedNames)
  let ui = 0
  let pinned = 0
  for (const app of list) {
    if (app.hasUI) ui += 1
    if (pinSet.has(app.name)) pinned += 1
  }
  return { all: list.length, ui, pinned }
}

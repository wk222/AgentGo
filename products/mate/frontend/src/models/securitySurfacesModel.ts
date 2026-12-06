// Pure helpers for Mate's per-surface governance policy, out-of-workspace path grants,
// and approval friction calibration summary.

export interface SurfaceItemMeta {
  id: string
  label: string
  hint: string
}

export const SURFACE_ITEMS: ReadonlyArray<SurfaceItemMeta> = [
  { id: 'hostShell', label: '运行命令', hint: '在电脑上执行脚本、终端命令或申请管理员权限' },
  { id: 'fileEdit', label: '改工作区文件', hint: '新建、编辑或删除当前工作文件夹内的文件（支持按轮回滚）' },
  { id: 'computer', label: '操控电脑', hint: '屏幕截图与模拟鼠标键盘操作' },
  { id: 'mcp', label: '连接器工具', hint: '外部 MCP 连接器提供的能力调用' },
  { id: 'toolMutation', label: '创建工具与流程', hint: '由智能体新建声明式工具或自动化工作流' },
  { id: 'delegation', label: '委派子智能体', hint: '调度子智能体或外部编码代理协同' },
  { id: 'other', label: '其他只读操作', hint: '检索、记忆、阅读文档等低风险只读操作' },
]

export const SURFACE_MODES: ReadonlyArray<{ id: string; label: string }> = [
  { id: '', label: '跟随全局' },
  { id: 'strict', label: '每次都问' },
  { id: 'balanced', label: '有风险再问' },
  { id: 'open', label: '不再询问' },
]

export function surfaceLabel(id: string): string {
  return SURFACE_ITEMS.find(s => s.id === id)?.label || id
}

export function surfaceModeLabel(mode: string): string {
  return SURFACE_MODES.find(m => m.id === mode)?.label || mode || '跟随全局'
}

export function countSurfaceOverrides(surfaces?: Record<string, string> | null): number {
  if (!surfaces || typeof surfaces !== 'object') return 0
  let n = 0
  for (const v of Object.values(surfaces)) {
    if (typeof v === 'string' && v.trim() !== '') n++
  }
  return n
}

export function buildNextSurfaces(
  current: Record<string, string> | null | undefined,
  surface: string,
  mode: string,
): Record<string, string> {
  const next: Record<string, string> = {}
  if (current && typeof current === 'object') {
    for (const [k, v] of Object.entries(current)) {
      if (typeof v === 'string' && v.trim() !== '') next[k] = v.trim()
    }
  }
  const cleanMode = String(mode || '').trim()
  if (cleanMode) next[surface] = cleanMode
  else delete next[surface]
  return next
}

export interface FrictionSummaryView {
  totalPrompts: number
  sessions: number
  promptsPerSession: string
  avgWaitLabel: string
  topTools: Array<{ tool: string; count: number }>
}

export function formatWaitDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '0 秒'
  const sec = Math.round(ms / 1000)
  if (sec < 60) return `${sec} 秒`
  const min = Math.floor(sec / 60)
  const rem = sec % 60
  return rem > 0 ? `${min} 分 ${rem} 秒` : `${min} 分钟`
}

export function summarizeFriction(raw: any): FrictionSummaryView {
  if (!raw || typeof raw !== 'object') {
    return { totalPrompts: 0, sessions: 0, promptsPerSession: '0', avgWaitLabel: '0 秒', topTools: [] }
  }
  const total = Number(raw.total_prompts ?? raw.total ?? 0) || 0
  const sessions = Number(raw.sessions ?? raw.session_count ?? 0) || 0
  const per = sessions > 0 ? (total / sessions).toFixed(1) : total > 0 ? String(total) : '0'
  const avgMs = Number(raw.avg_wait_ms ?? raw.average_wait_ms ?? 0) || 0
  const rawTools = Array.isArray(raw.by_tool) ? raw.by_tool : Array.isArray(raw.top_tools) ? raw.top_tools : []
  const topTools = rawTools
    .map((t: any) => ({
      tool: String(t?.tool || t?.name || '').trim(),
      count: Number(t?.prompts ?? t?.count ?? 0) || 0,
    }))
    .filter((t: { tool: string; count: number }) => t.tool !== '' && t.count > 0)
    .sort((a: { count: number }, b: { count: number }) => b.count - a.count)
    .slice(0, 5)
  return {
    totalPrompts: total,
    sessions,
    promptsPerSession: per,
    avgWaitLabel: formatWaitDuration(avgMs),
    topTools,
  }
}

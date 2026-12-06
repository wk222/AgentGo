// Pure aggregation & fuzzy filtering model for Mate's Ctrl+K / Slash Unified Command Palette.
import type { UnifiedCapabilityHubReply } from '@agentgo/shared/ipc/types'

export type CommandGroup = 'all' | 'expert' | 'skill' | 'workflow' | 'app' | 'extension' | 'action' | 'task'

export interface CommandItem {
  id: string
  group: Exclude<CommandGroup, 'all'>
  groupLabel: string
  title: string
  subtitle: string
  keywords: string
  icon: string
  badge?: string
  payload?: any
}

export interface SessionSummaryInput {
  id: string
  title: string
}

export interface NavActionInput {
  id: string
  title: string
  subtitle: string
  icon: string
  keywords?: string
  payload?: any
}

export const COMMAND_GROUPS: Array<{ id: CommandGroup; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'expert', label: '专家' },
  { id: 'workflow', label: '工作流' },
  { id: 'app', label: '微应用' },
  { id: 'skill', label: '技能' },
  { id: 'extension', label: '扩展包' },
  { id: 'action', label: '快捷动作' },
  { id: 'task', label: '任务' },
]

export function buildCommandItems(
  hub: Partial<UnifiedCapabilityHubReply> | null | undefined,
  sessions: readonly SessionSummaryInput[] = [],
  actions: readonly NavActionInput[] = [],
): CommandItem[] {
  const out: CommandItem[] = []

  for (const a of actions) {
    out.push({
      id: `act:${a.id}`,
      group: 'action',
      groupLabel: '快捷动作',
      title: a.title,
      subtitle: a.subtitle,
      keywords: `${a.title} ${a.subtitle} ${a.keywords || ''}`.toLowerCase(),
      icon: a.icon,
      payload: a.payload ?? a.id,
    })
  }

  for (const e of hub?.experts ?? []) {
    out.push({
      id: `exp:${e.id}`,
      group: 'expert',
      groupLabel: '专家',
      title: e.name || e.id,
      subtitle: e.summary || '绑定该专家开始新任务',
      keywords: `${e.name} ${e.id} ${e.summary} ${e.category}`.toLowerCase(),
      icon: 'Sparkles',
      badge: e.source === 'extension' ? '扩展' : e.category,
      payload: e,
    })
  }

  for (const wf of hub?.workflows ?? []) {
    out.push({
      id: `wf:${wf.id}`,
      group: 'workflow',
      groupLabel: '工作流',
      title: wf.name || wf.id,
      subtitle: wf.description || `包含 ${wf.node_count} 个节点的自动化工作流`,
      keywords: `${wf.name} ${wf.id} ${wf.description} workflow`.toLowerCase(),
      icon: 'Workflow',
      badge: `${wf.node_count} 节点`,
      payload: wf,
    })
  }

  for (const app of hub?.apps ?? []) {
    out.push({
      id: `app:${app.name}`,
      group: 'app',
      groupLabel: '微应用',
      title: app.name,
      subtitle: app.description || `打开 ${app.kind || '交互'} 微应用`,
      keywords: `${app.name} ${app.description} ${app.kind} app`.toLowerCase(),
      icon: 'LayoutGrid',
      badge: app.kind || 'app',
      payload: app,
    })
  }

  for (const pk of hub?.extension_packs ?? []) {
    out.push({
      id: `ext:${pk.id}`,
      group: 'extension',
      groupLabel: '扩展包',
      title: pk.name || pk.id,
      subtitle: pk.description || '点击切换启用状态',
      keywords: `${pk.name} ${pk.id} ${pk.description || ''} extension`.toLowerCase(),
      icon: 'Blocks',
      badge: pk.enabled ? '已生效' : '已停用',
      payload: pk,
    })
  }

  for (const sk of hub?.skills ?? []) {
    out.push({
      id: `sk:${sk.name}`,
      group: 'skill',
      groupLabel: '技能',
      title: sk.name,
      subtitle: sk.description || '在当前输入插入该技能指令',
      keywords: `${sk.name} ${sk.id} ${sk.description} skill`.toLowerCase(),
      icon: 'Wand2',
      badge: sk.scope === 'extension' ? '扩展' : undefined,
      payload: sk,
    })
  }

  for (const s of sessions.slice(0, 20)) {
    if (!s.id) continue
    out.push({
      id: `sess:${s.id}`,
      group: 'task',
      groupLabel: '最近任务',
      title: s.title || '未命名任务',
      subtitle: '切换到此对话任务',
      keywords: `${s.title} ${s.id}`.toLowerCase(),
      icon: 'MessageSquare',
      payload: s.id,
    })
  }

  return out
}

export function filterCommandItems(
  items: readonly CommandItem[],
  query: string,
  group: CommandGroup = 'all',
  limit = 40,
): CommandItem[] {
  const q = query.trim().toLowerCase()
  const scoped = group === 'all' ? items : items.filter(i => i.group === group)
  if (!q) {
    return scoped.slice(0, limit)
  }
  const scored: Array<{ item: CommandItem; score: number }> = []
  for (const item of scoped) {
    const titleLow = item.title.toLowerCase()
    const subLow = item.subtitle.toLowerCase()
    let score = 0
    if (titleLow === q) score = 100
    else if (titleLow.startsWith(q)) score = 80
    else if (titleLow.includes(q)) score = 60
    else if (subLow.includes(q)) score = 40
    else if (item.keywords.includes(q)) score = 20
    if (score > 0) {
      scored.push({ item, score })
    }
  }
  scored.sort((a, b) => b.score - a.score)
  return scored.slice(0, limit).map(x => x.item)
}

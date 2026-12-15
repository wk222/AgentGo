// 「审批摩擦」卡的纯展示逻辑：把后端算好的数字读成人话，不碰 DOM，方便单测。
//
// 这个面板要回答一个问题：这个运行时有多经常停下来问人，问的时候人等了多久。
// 策略在纸面上可以很宽松（没几个工具标了需要审批），却仍然每次编辑都打断——所以
// 真正该看的数字是"每个会话问了几次"，而不是"有多少工具需要审批"。
//
// 它也是判断一次策略改动有没有用的依据："改文件不再问了"是一句话，
// "每会话从 14 次降到 2 次"才是证据。

export interface ToolFriction {
  tool: string
  asked: number
  approved: number
  rejected: number
  never_answered: number
  waited_ms: number
  median_wait_ms: number
  max_wait_ms: number
}

export interface SurfaceFriction {
  surface: string
  asked: number
  skipped: number
}

export interface FrictionReport {
  window?: { Since?: number; Until?: number }
  sessions: number
  prompts: number
  answered_prompts: number
  approved: number
  rejected: number
  remembered: number
  denied: number
  waited_ms: number
  shadow_would_skip: number
  by_tool: ToolFriction[]
  by_surface: SurfaceFriction[]
  notes?: string[]
}

const MINUTE = 60_000

/** 每会话问了几次。分母为 0 时返回 null，不假装是 0。 */
export function promptsPerSession(r: FrictionReport | null): number | null {
  if (!r || !r.sessions || r.sessions <= 0) return null
  return r.prompts / r.sessions
}

/** 等待时长：不足 1 秒给毫秒，不足 1 分钟给秒，再长给分。空值给 —。 */
export function formatWait(ms?: number): string {
  if (!ms || !Number.isFinite(ms) || ms <= 0) return '—'
  if (ms < 1000) return `${Math.round(ms)} 毫秒`
  if (ms < MINUTE) return `${(ms / 1000).toFixed(1).replace(/\.0$/, '')} 秒`
  const min = ms / MINUTE
  return `${min < 10 ? min.toFixed(1).replace(/\.0$/, '') : Math.round(min)} 分`
}

/**
 * 摩擦等级：用每会话提示数判，不看工具数。
 * 阈值取"一天里会不会让人烦"：每会话 2 次以内是正常，10 次以上说明策略太紧。
 */
export type FrictionLevel = 'low' | 'medium' | 'high' | 'unknown'

export function frictionLevel(r: FrictionReport | null): FrictionLevel {
  const per = promptsPerSession(r)
  if (per === null) return 'unknown'
  if (per <= 2) return 'low'
  if (per < 10) return 'medium'
  return 'high'
}

export function frictionLevelLabel(level: FrictionLevel): string {
  switch (level) {
    case 'low': return '低'
    case 'medium': return '中'
    case 'high': return '高'
    default: return '—'
  }
}

/** 最该看的几个工具：按询问次数降序，取前 n 个；次数为 0 的不列。 */
export function topFrictionTools(r: FrictionReport | null, n = 5): ToolFriction[] {
  if (!r || !Array.isArray(r.by_tool)) return []
  return r.by_tool
    .filter(t => t && t.asked > 0)
    .slice()
    .sort((a, b) => b.asked - a.asked || a.tool.localeCompare(b.tool))
    .slice(0, n)
}

/**
 * 一次审批的结论分布：同意 / 拒绝 / 记住 / 直接拒绝。
 * 只统计已答复的；没答复的单独算"卡住了"，不是摩擦而是队列问题。
 */
export function outcomeBreakdown(r: FrictionReport | null): {
  approved: number; rejected: number; remembered: number; denied: number; unanswered: number
} {
  if (!r) return { approved: 0, rejected: 0, remembered: 0, denied: 0, unanswered: 0 }
  const answered = r.answered_prompts || 0
  return {
    approved: r.approved || 0,
    rejected: r.rejected || 0,
    remembered: r.remembered || 0,
    denied: r.denied || 0,
    unanswered: Math.max(0, (r.prompts || 0) - answered),
  }
}

/** 一句话结论：这台的审批是太紧、正常，还是根本没人答。 */
export function frictionHeadline(r: FrictionReport | null): string {
  if (!r || !r.prompts) return '这段时间没有发起过审批请求。'
  const o = outcomeBreakdown(r)
  if (o.unanswered > 0 && o.unanswered >= r.prompts / 2) {
    return `${r.prompts} 次请求里有 ${o.unanswered} 次没人答复：多半是请求没送到你会看的界面上，不是策略太紧。`
  }
  const per = promptsPerSession(r)
  const level = frictionLevel(r)
  const waited = formatWait(r.waited_ms)
  const perText = per === null ? '' : `每会话 ${per.toFixed(1).replace(/\.0$/, '')} 次，`
  if (level === 'low') return `${r.prompts} 次请求，${perText}摩擦偏低；累计等待 ${waited}。`
  if (level === 'medium') return `${r.prompts} 次请求，${perText}摩擦中等；累计等待 ${waited}。`
  return `${r.prompts} 次请求，${perText}摩擦偏高——考虑把常用工具加进"总是允许"。累计等待 ${waited}。`
}

/** 观察期的文字：0 表示看的是全部历史。 */
export function windowLabel(r: FrictionReport | null): string {
  const since = r?.window?.Since || 0
  if (!since) return '全部历史'
  const days = Math.floor((Date.now() / 1000 - since) / 86400)
  if (days <= 0) return '最近 24 小时'
  return `最近 ${days} 天`
}

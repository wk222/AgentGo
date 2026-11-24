// "安全中心 → 操作记录": the engine's governance audit (internal tool names, English reasons) turned into lines a person
// reads ("读取文件 · 预算.xlsx — 低风险操作，按设置直接执行"). Pure, so the wording and the filters are unit-tested.
import type { GovernanceAuditEntry } from '@agentgo/shared/ipc/types'
import { toolDetail, toolLabel } from './progressModel'

export type Outcome = 'done' | 'failed' | 'asked' | 'approved' | 'rejected' | 'blocked' | 'remembered' | 'note'
export type Risk = '' | 'low' | 'medium' | 'high' | 'critical'

export const OUTCOME_LABEL: Record<Outcome, string> = {
  done: '已执行', failed: '出错', asked: '等你确认', approved: '你已批准', rejected: '你已拒绝',
  blocked: '已拦下', remembered: '沿用你的允许', note: '提示',
}
export const RISK_LABEL: Record<Risk, string> = { '': '', low: '低风险', medium: '中风险', high: '高风险', critical: '严重风险' }

export interface AuditRow {
  id: string
  /** Unix seconds. */
  at: number
  session: string
  action: string
  /** The engine's own name for the tool, kept for the details. */
  tool: string
  /** What was done, in words ("读取文件"). */
  what: string
  /** What it was done to: the one argument that tells ("预算.xlsx"), or ''. */
  detail: string
  outcome: Outcome
  /** The call ran and ended in an error (also set for an approved call that failed). */
  failed: boolean
  risk: Risk
  /** Why it happened, in a sentence. */
  why: string
  /** Worth a look: asked, approved, rejected, blocked, failed, or something risky that ran. */
  notable: boolean
  /** Arguments, pretty-printed and clipped. */
  args: string
  /** The recorded result when it is more than "success". */
  result: string
}

const ARGS_MAX = 4000
const RESULT_MAX = 600

const hasCjk = (s: string) => /[\u3400-\u9fff]/.test(s)

/** The engine records some sessions as "agentic:<id>"; the task list knows them by the bare id. */
export function bareSession(id: string): string {
  return String(id || '').replace(/^agentic:/, '')
}

export function riskOf(level?: string): Risk {
  const l = String(level || '').trim().toLowerCase()
  return l === 'low' || l === 'medium' || l === 'high' || l === 'critical' ? l : ''
}

/** What became of the call. Results are "success", "denied", "rejected", "interrupted", "flagged" or "error: …". */
export function classify(action: string, result: string): { outcome: Outcome; failed: boolean } {
  const failed = /^error\b/i.test(result.trim())
  switch (action) {
    case 'policy_deny':
    case 'validator_deny':
    case 'execution_deny':
    case 'approval_tamper':
      return { outcome: 'blocked', failed: false }
    case 'approval_create': return { outcome: 'asked', failed: false }
    case 'approval_approve': return { outcome: 'approved', failed }
    case 'approval_reject': return { outcome: 'rejected', failed: false }
    case 'approval_remembered': return { outcome: 'remembered', failed }
    case 'tool_invoke': return failed ? { outcome: 'failed', failed: true } : { outcome: 'done', failed: false }
    default: return { outcome: 'note', failed: false }
  }
}

// The explanations the engine writes itself, said plainly. Anything else falls through to reasonOf's rules.
const KNOWN_REASON = new Map<string, string>([
  ['tool strictly blocked by static policy', '被固定的安全规则禁止，无论怎么设置都不会执行'],
  ['executed bypass (low risk, no approval required)', '低风险操作，按设置直接执行'],
  ['executed bypass (policy does not require approval)', '按当前的确认方式无需询问，直接执行'],
  ['executed pre-approved unconsumed request', '使用你之前批准的授权执行'],
  ['executed under an earlier approval remembered for this session', '你在这次对话里点过“本会话总是允许”，沿用了那次允许'],
  ['executed under a saved rule that allows this kind of command', '你保存过“同类命令自动放行”规则，沿用了它'],
  ['resume executed after user approval', '你批准后继续执行'],
  ['rejected by user', '你拒绝了这次操作，没有执行'],
  ['tamper detected: payload hash mismatch after approval', '批准之后操作内容被改动，已拦下，没有执行'],
])

const INTERNAL_NOTES = new Set(['armor_break_nudge', 'armor_break_view', 'fictional_premise_accepted'])

export function reasonOf(action: string, explanation: string, risk: Risk): string {
  const text = explanation.trim()
  const known = KNOWN_REASON.get(text.toLowerCase())
  if (known) return known
  switch (action) {
    case 'approval_create': return risk === 'high' || risk === 'critical' ? '这个操作风险较高，需要你确认后才会执行' : '这个操作需要你确认后才会执行'
    case 'policy_deny': return hasCjk(text) ? text : '被安全规则拦下，没有执行'
    case 'validator_deny': return '参数没有通过安全检查，没有执行'
    case 'execution_deny': return '超出执行限制，被拦下，没有执行'
    case 'ungrounded_tool_failure_claim': return '回答里说工具报了错，但本轮的工具输出里找不到依据'
  }
  if (INTERNAL_NOTES.has(action)) return '引擎内部的回答校验记录，不涉及你的文件'
  return hasCjk(text) ? text : ''
}

function clip(text: string, max: number): string {
  return text.length > max ? `${text.slice(0, max)}…（已截断）` : text
}

function prettyArgs(raw: string): string {
  const text = raw.trim()
  if (!text) return ''
  try {
    return clip(JSON.stringify(JSON.parse(text), null, 2), ARGS_MAX)
  } catch {
    return clip(text, ARGS_MAX)
  }
}

export function describeEntry(e: GovernanceAuditEntry): AuditRow {
  const action = String(e.action || '')
  const tool = String(e.tool_name || '')
  const result = String(e.result || '')
  const risk = riskOf(e.risk_level)
  const { outcome, failed } = classify(action, result)
  const ran = outcome === 'done' || outcome === 'remembered'
  const notable = outcome === 'blocked' || outcome === 'asked' || outcome === 'approved' || outcome === 'rejected' || outcome === 'failed'
    || (ran && (risk === 'high' || risk === 'critical'))
  return {
    id: String(e.id || `${e.timestamp}-${action}-${tool}`),
    at: Number(e.timestamp) || 0,
    session: bareSession(e.session_id),
    action,
    tool,
    what: tool ? toolLabel(tool) : '系统提示',
    detail: toolDetail(e.arguments),
    outcome,
    failed,
    risk,
    why: reasonOf(action, String(e.explanation || ''), risk),
    notable,
    args: prettyArgs(String(e.arguments || '')),
    result: result && result !== 'success' ? clip(result, RESULT_MAX) : '',
  }
}

export function describeAll(entries: GovernanceAuditEntry[] | undefined): AuditRow[] {
  return (entries || []).map(describeEntry)
}

export type Range = 'today' | '7d' | '30d' | 'all'
export const RANGES: Array<{ id: Range; label: string }> = [
  { id: 'today', label: '今天' }, { id: '7d', label: '近 7 天' }, { id: '30d', label: '近 30 天' }, { id: 'all', label: '全部' },
]

/** The Unix second from which a range starts (0 for "all"); days begin at local midnight. */
export function sinceFor(range: Range, now: Date): number {
  if (range === 'all') return 0
  const back = range === 'today' ? 0 : range === '7d' ? 6 : 29
  return Math.floor(new Date(now.getFullYear(), now.getMonth(), now.getDate() - back).getTime() / 1000)
}

export type Scope = 'notable' | 'all'

/** Rows to show: the notable ones or all, and only those that mention the query (what, target, reason, tool, task). */
export function filterRows(rows: AuditRow[], scope: Scope, query: string, titleOf?: (session: string) => string): AuditRow[] {
  const q = query.trim().toLowerCase()
  return rows.filter(r => {
    if (scope === 'notable' && !r.notable) return false
    if (!q) return true
    const hay = [r.what, r.detail, r.why, r.tool, OUTCOME_LABEL[r.outcome], RISK_LABEL[r.risk], titleOf ? titleOf(r.session) : ''].join('\n').toLowerCase()
    return hay.includes(q)
  })
}

export interface AuditSummary { total: number; asked: number; blocked: number; failed: number }

export function summarize(rows: AuditRow[]): AuditSummary {
  const s: AuditSummary = { total: rows.length, asked: 0, blocked: 0, failed: 0 }
  for (const r of rows) {
    if (r.outcome === 'asked') s.asked++
    else if (r.outcome === 'blocked') s.blocked++
    if (r.failed) s.failed++
  }
  return s
}

const pad = (n: number) => String(n).padStart(2, '0')
const clock = (d: Date) => `${pad(d.getHours())}:${pad(d.getMinutes())}`
const dayStart = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()

/** The heading of a day in the list: 今天, 昨天, or "11月16日" (with the year when it is not this year). */
export function dayLabel(at: number, now: Date): string {
  const d = new Date(at * 1000)
  const gap = Math.round((dayStart(now) - dayStart(d)) / 86400000)
  if (gap === 0) return '今天'
  if (gap === 1) return '昨天'
  return d.getFullYear() === now.getFullYear() ? `${d.getMonth() + 1}月${d.getDate()}日` : `${d.getFullYear()}年${d.getMonth() + 1}月${d.getDate()}日`
}

export function timeOf(at: number): string {
  return clock(new Date(at * 1000))
}

/** "2026-11-18 14:05:09", local time, for the details and the exported table. */
export function fullTime(at: number): string {
  const d = new Date(at * 1000)
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${clock(d)}:${pad(d.getSeconds())}`
}

/** The name the downloaded file gets: 操作记录-20261118.csv */
export function exportName(now: Date): string {
  return `操作记录-${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}.csv`
}

export interface DayGroup { key: string; label: string; rows: AuditRow[] }

/** Rows (newest first) grouped by local day, in the same order. */
export function groupByDay(rows: AuditRow[], now: Date): DayGroup[] {
  const groups: DayGroup[] = []
  for (const r of rows) {
    const d = new Date(r.at * 1000)
    const key = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
    const last = groups[groups.length - 1]
    if (last && last.key === key) last.rows.push(r)
    else groups.push({ key, label: dayLabel(r.at, now), rows: [r] })
  }
  return groups
}

/** A cell that a spreadsheet would read as a formula gets a quote in front: names in a log are not ours to trust. */
function safeCell(value: string): string {
  return /^[=+\-@\t\r]/.test(value) ? `'${value}` : value
}

/** The table behind "复制" and "导出": a header and one line per row. */
export function tableOf(rows: AuditRow[], titleOf: (session: string) => string): string[][] {
  const head = ['时间', '操作', '对象', '结果', '风险', '原因', '任务', '内部名称']
  const body = rows.map(r => {
    const outcome = r.failed && r.outcome !== 'failed' ? `${OUTCOME_LABEL[r.outcome]}，但出错` : OUTCOME_LABEL[r.outcome]
    return [fullTime(r.at), r.what, r.detail, outcome, RISK_LABEL[r.risk], r.why, titleOf(r.session), r.tool].map(safeCell)
  })
  return [head, ...body]
}

export function toCsv(table: string[][]): string {
  const cell = (v: string) => (/[",\r\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v)
  return table.map(line => line.map(cell).join(',')).join('\r\n')
}

/** Tab-separated, which pastes into a spreadsheet as cells. Tabs and line breaks inside a value become spaces. */
export function toTsv(table: string[][]): string {
  return table.map(line => line.map(v => v.replace(/[\t\r\n]+/g, ' ')).join('\t')).join('\n')
}

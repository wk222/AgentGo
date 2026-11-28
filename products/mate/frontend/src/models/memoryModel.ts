// 设置 → 记忆: what the assistant keeps about the person and the work, shown so it can be read, corrected or forgotten.
// Pure, so the wording and the rules can be tested without the dialog.
//
// What the engine does (read from internal/, not assumed):
//   - Every finished turn stores the assistant's reply as an "episode" memory (agent/middleware.go AfterAgent,
//     memory_episode.go): scope = the session id, source_trust 0.35, metadata.verification = "assistant_report_unverified".
//     The older SendMessage path stores "User: …\nAssistant: …" in one record; both are shown.
//   - With auto-learn on (default), the user's message is queued and distilled into typed memories in the background.
//   - "Forget" is MemoryFeedback(id, "disproved"): the record's status becomes "forgotten" and ListActive no longer
//     returns it. There is no delete and no way back from this screen.
//   - UpdateMemory overwrites only the non-empty fields it is given, so an edit sends the id and the new content only.

export interface MemoryRow {
  id: string
  content: string
  modality: string
  scope: string
  importance: number
  recallCount: number
  createdAt: number
  updatedAt: number
  /** The engine marked this as the assistant's own report of what it did, not something checked. */
  unverified: boolean
}

export type KindId = 'fact' | 'episode' | 'note'
export type KindFilter = 'all' | KindId

export const KIND_FILTERS: ReadonlyArray<{ id: KindFilter; label: string; hint: string }> = [
  { id: 'all', label: '全部', hint: '' },
  { id: 'fact', label: '事实', hint: '关于你、你的工作和偏好的明确信息' },
  { id: 'note', label: '总结与心得', hint: '助理对一段工作的归纳' },
  { id: 'episode', label: '对话片段', hint: '每次任务结束后，助理留下的回复记录' },
]

/** Which of the four groups a memory type belongs to; an unknown type is shown with the summaries rather than lost. */
export function kindOf(modality: string): KindId {
  const m = String(modality || '').toLowerCase()
  if (m === 'fact') return 'fact'
  if (m === 'episode') return 'episode'
  return 'note'
}

const MODALITY_LABELS: Record<string, string> = {
  fact: '事实', episode: '对话片段', reflection: '总结', insight: '心得', journal: '日志',
}

export function modalityLabel(modality: string): string {
  return MODALITY_LABELS[String(modality || '').toLowerCase()] ?? '记录'
}

function num(v: unknown): number {
  const n = Number(v)
  return Number.isFinite(n) ? n : 0
}

/** Rows as the engine returns them, made safe to render: junk entries and ones without text or id are dropped; newest first. */
export function normalizeRows(raw: unknown): MemoryRow[] {
  if (!Array.isArray(raw)) return []
  const rows: MemoryRow[] = []
  for (const r of raw) {
    if (!r || typeof r !== 'object') continue
    const o = r as Record<string, unknown>
    const id = String(o.id ?? '').trim()
    const content = String(o.content ?? '')
    if (!id || !content.trim()) continue
    const status = String(o.status ?? 'active')
    if (status && status !== 'active') continue
    const meta = (o.metadata && typeof o.metadata === 'object' ? o.metadata : {}) as Record<string, unknown>
    rows.push({
      id,
      content,
      modality: String(o.modality ?? 'fact'),
      scope: String(o.scope ?? ''),
      importance: num(o.importance),
      recallCount: Math.max(0, Math.floor(num(o.recall_count))),
      createdAt: num(o.created_at),
      updatedAt: num(o.updated_at) || num(o.created_at),
      unverified: meta.verification === 'assistant_report_unverified',
    })
  }
  return rows.sort((a, b) => b.updatedAt - a.updatedAt)
}

/** "User: …\nAssistant: …" (older path) becomes two readable lines; anything else is left as written. */
export function readableText(content: string): string {
  const text = String(content || '').trim()
  const m = /^User:\s*([\s\S]*?)\nAssistant:\s*([\s\S]*)$/.exec(text)
  if (!m) return text
  return `你：${m[1].trim()}\n助理：${m[2].trim()}`
}

/** The first `max` characters, cut at a line break or space when one is near, with a mark that it goes on. */
export function previewText(content: string, max = 150): string {
  const text = readableText(content).replace(/\n{3,}/g, '\n\n')
  const chars = Array.from(text)
  if (chars.length <= max) return text
  const head = chars.slice(0, max).join('')
  const cut = Math.max(head.lastIndexOf('\n'), head.lastIndexOf(' '), head.lastIndexOf('。'))
  return `${cut > max * 0.6 ? head.slice(0, cut + (head[cut] === '。' ? 1 : 0)) : head}…`
}

export function isLong(content: string, max = 150): boolean {
  return Array.from(readableText(content)).length > max
}

export function kindCounts(rows: MemoryRow[]): Record<KindFilter, number> {
  const out: Record<KindFilter, number> = { all: rows.length, fact: 0, episode: 0, note: 0 }
  for (const r of rows) out[kindOf(r.modality)]++
  return out
}

export function filterRows(rows: MemoryRow[], kind: KindFilter, query: string): MemoryRow[] {
  const q = String(query || '').trim().toLowerCase()
  return rows.filter(r => (kind === 'all' || kindOf(r.modality) === kind) && (!q || readableText(r.content).toLowerCase().includes(q)))
}

/** Only things the person can meaningfully correct: a fact or a summary. An episode is a record of what happened. */
export function canEdit(row: MemoryRow): boolean {
  return kindOf(row.modality) !== 'episode'
}

/** The request body for UpdateMemory: id and content only, so nothing else (importance, type) is changed by an edit. */
export function contentPatch(row: MemoryRow, next: string): { json: string } | { error: string } {
  const text = String(next || '').trim()
  if (!text) return { error: '内容不能为空；想让助理忘掉这条，请用“忘掉”' }
  if (text === row.content.trim()) return { error: '没有改动' }
  return { json: JSON.stringify({ id: row.id, content: text }) }
}

const pad = (n: number) => String(n).padStart(2, '0')

/** 今天 14:05 / 昨天 14:05 / 11月18日 / 2025年3月2日 — local time; `now` is a parameter so it can be tested. */
export function dateLabel(sec: number, now: Date = new Date()): string {
  if (!sec || sec <= 0) return ''
  const d = new Date(sec * 1000)
  const startOf = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime()
  const days = Math.round((startOf(now) - startOf(d)) / 86400000)
  const hm = `${pad(d.getHours())}:${pad(d.getMinutes())}`
  if (days === 0) return `今天 ${hm}`
  if (days === 1) return `昨天 ${hm}`
  if (d.getFullYear() === now.getFullYear()) return `${d.getMonth() + 1}月${d.getDate()}日`
  return `${d.getFullYear()}年${d.getMonth() + 1}月${d.getDate()}日`
}

/** The small line under a memory: when, how often it was brought into a conversation, and whether it was checked. */
export function metaLine(row: MemoryRow, now: Date = new Date()): string {
  const parts = [dateLabel(row.updatedAt, now)]
  if (row.recallCount > 0) parts.push(`用过 ${row.recallCount} 次`)
  return parts.filter(Boolean).join(' · ')
}

export const FORGET_CONFIRM = {
  title: '让助理忘掉这条？',
  message: '忘掉之后，助理不会再用到它，这里也不会再显示。这一步在界面上无法恢复。',
  okText: '忘掉',
}

export function headline(total: number, shown: number, limit: number): string {
  if (total === 0) return '助理还没有记住什么'
  const base = `助理记着 ${total} 条`
  if (total >= limit) return `${base}（只列出最近 ${limit} 条）`
  return shown === total ? base : `${base}，当前显示 ${shown} 条`
}

/** How many records to ask the engine for. */
export const LIST_LIMIT = 300

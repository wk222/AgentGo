// The sidebar's task list: newest first, grouped by how long ago, optionally filtered by a search
// box. Pure, so it is unit-tested with a fixed "now".

export interface SessionLike {
  id?: string
  session_id?: string
  title?: string
  name?: string
  updated?: string | number
  updated_at?: string | number
}

export type GroupKey = 'today' | 'yesterday' | 'week' | 'earlier'

export interface SessionGroup<T> {
  key: GroupKey
  label: string
  items: T[]
}

const LABELS: Record<GroupKey, string> = { today: '今天', yesterday: '昨天', week: '近 7 天', earlier: '更早' }
const ORDER: GroupKey[] = ['today', 'yesterday', 'week', 'earlier']

/** Last-update time in ms; 0 when the session carries none (or something unreadable). */
export function sessionTime(s: SessionLike): number {
  const raw = s.updated_at ?? s.updated
  if (raw === undefined || raw === null || raw === '') return 0
  if (typeof raw === 'number' || /^\d+(\.\d+)?$/.test(String(raw))) {
    const n = Number(raw)
    // Seconds since the epoch are below 1e11 until the year 5138; milliseconds are above it.
    return n < 1e11 ? n * 1000 : n
  }
  const t = Date.parse(String(raw))
  return Number.isNaN(t) ? 0 : t
}

/** Local midnight `back` days before `now`; stepping by calendar day keeps it right across DST changes. */
function dayStart(now: number, back: number): number {
  const d = new Date(now)
  d.setHours(0, 0, 0, 0)
  d.setDate(d.getDate() - back)
  return d.getTime()
}

export function groupSessions<T extends SessionLike>(sessions: T[], now: number = Date.now()): SessionGroup<T>[] {
  const today = dayStart(now, 0)
  const yesterday = dayStart(now, 1)
  const weekAgo = dayStart(now, 6)
  const groupOf = (t: number): GroupKey => (t >= today ? 'today' : t >= yesterday ? 'yesterday' : t >= weekAgo ? 'week' : 'earlier')

  // Array.prototype.sort is stable, so sessions without a time keep the order they came in.
  const sorted = [...sessions].sort((a, b) => sessionTime(b) - sessionTime(a))
  const buckets: Record<GroupKey, T[]> = { today: [], yesterday: [], week: [], earlier: [] }
  for (const s of sorted) buckets[groupOf(sessionTime(s))].push(s)
  return ORDER.filter(k => buckets[k].length > 0).map(k => ({ key: k, label: LABELS[k], items: buckets[k] }))
}

/** The short date at the right of a task row: the time today, 昨天, then 月日, and the year only when it is not this one. */
export function whenLabel(ms: number, now: number = Date.now()): string {
  if (!ms || ms <= 0) return ''
  const d = new Date(ms)
  if (ms >= dayStart(now, 0)) return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
  if (ms >= dayStart(now, 1)) return '昨天'
  if (d.getFullYear() === new Date(now).getFullYear()) return `${d.getMonth() + 1}月${d.getDate()}日`
  return `${d.getFullYear()}/${d.getMonth() + 1}/${d.getDate()}`
}

export function filterSessions<T>(sessions: T[], query: string, titleOf: (s: T) => string): T[] {
  const q = query.trim().toLowerCase()
  if (!q) return sessions
  return sessions.filter(s => titleOf(s).toLowerCase().includes(q))
}

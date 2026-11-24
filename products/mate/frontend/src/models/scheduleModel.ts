// Scheduled tasks as the page shows them: the engine's rows tidied up, what a schedule says in plain words,
// when a job runs next. Pure, so it is unit-tested with a fixed "now".

export interface Job {
  id: string
  title: string
  /** As stored: what the person typed ("每天9:00"), or "cron:0 9 * * *". */
  spec: string
  prompt: string
  /** Empty: every run opens a new conversation. */
  sessionId: string
  /** Unix seconds; 0 when there is none (a one-off that has run, a spec that no longer parses). */
  nextRunAt: number
  lastRunAt: number
  enabled: boolean
  fireCount: number
  /** Unix seconds; set while a run that came due is held back by quiet hours (it then runs at this time). */
  heldUntil: number
  /** How the latest run went: '' (never ran / unknown), running, completed, failed, cancelled, interrupted. */
  lastStatus: string
  lastError: string
}

export type JobTab = 'all' | 'on' | 'off'

const num = (v: unknown): number => {
  const n = Number(v)
  return Number.isFinite(n) && n > 0 ? n : 0
}

/** Running jobs by how soon they run, then paused ones by name. A job with no next time goes last among running ones. */
export function sortJobs(jobs: Job[]): Job[] {
  return [...jobs].sort((a, b) => {
    if (a.enabled !== b.enabled) return a.enabled ? -1 : 1
    if (a.enabled) {
      const an = a.nextRunAt || Number.MAX_SAFE_INTEGER
      const bn = b.nextRunAt || Number.MAX_SAFE_INTEGER
      if (an !== bn) return an - bn
    }
    return a.title.localeCompare(b.title, 'zh-Hans-CN')
  })
}

/** The engine's list as the page uses it: rows without an id are dropped, missing fields get neutral values. */
export function normalizeJobs(raw: unknown): Job[] {
  if (!Array.isArray(raw)) return []
  const out: Job[] = []
  for (const row of raw) {
    if (!row || typeof row !== 'object') continue
    const o = row as Record<string, unknown>
    const id = String(o.id ?? '').trim()
    if (!id) continue
    const prompt = String(o.prompt ?? '').trim()
    out.push({
      id,
      title: String(o.title ?? '').trim() || prompt.slice(0, 24) || '定时任务',
      spec: String(o.spec ?? '').trim(),
      prompt,
      sessionId: String(o.session_id ?? '').trim(),
      nextRunAt: num(o.next_run_at),
      lastRunAt: num(o.last_run_at),
      enabled: o.enabled === true,
      fireCount: num(o.fire_count),
      heldUntil: num(o.held_until),
      lastStatus: String(o.last_status ?? '').trim(),
      lastError: String(o.last_error ?? '').trim(),
    })
  }
  return sortJobs(out)
}

export function filterJobs(jobs: Job[], tab: JobTab): Job[] {
  if (tab === 'on') return jobs.filter(j => j.enabled)
  if (tab === 'off') return jobs.filter(j => !j.enabled)
  return jobs
}

export function tabCounts(jobs: Job[]): Record<JobTab, number> {
  const on = jobs.filter(j => j.enabled).length
  return { all: jobs.length, on, off: jobs.length - on }
}

const pad = (n: number) => String(n).padStart(2, '0')
const hhmm = (h: number, m: number) => `${pad(h)}:${pad(m)}`
const WEEKDAYS = ['日', '一', '二', '三', '四', '五', '六']

function describeCron(expr: string): string | null {
  const f = expr.trim().split(/\s+/)
  if (f.length !== 5) return null
  const [min, hour, dom, mon, dow] = f
  const isNum = (s: string) => /^\d{1,2}$/.test(s)
  if (/^\*\/\d+$/.test(min) && hour === '*' && dom === '*' && mon === '*' && dow === '*') return `每 ${min.slice(2)} 分钟`
  if (min === '0' && /^\*\/\d+$/.test(hour) && dom === '*' && mon === '*' && dow === '*') return `每 ${hour.slice(2)} 小时`
  if (isNum(min) && isNum(hour) && dom === '*' && mon === '*') {
    const t = hhmm(Number(hour), Number(min))
    if (dow === '*') return `每天 ${t}`
    if (dow === '1-5') return `工作日 ${t}`
    if (/^[0-7]$/.test(dow)) return `每周${WEEKDAYS[Number(dow) % 7]} ${t}`
  }
  return null
}

/** What a stored schedule says in plain words. What people typed in Chinese is already plain and stays as it is. */
export function describeSpec(spec: string): string {
  const s = spec.trim()
  if (!s) return ''
  if (/^cron:/i.test(s) || /^[\d*/,-]+(\s+[\d*/,\-a-z]+){4}$/i.test(s)) {
    const expr = s.replace(/^cron:\s*/i, '')
    return describeCron(expr) ?? `按 cron 规则 ${expr}`
  }
  const at = s.match(/^at:\s*(.+)$/i)
  if (at) return `${at[1].trim()}（一次）`
  const every = s.match(/^every\s*(\d+)\s*([mhd])$/i)
  if (every) return `每 ${every[1]} ${({ m: '分钟', h: '小时', d: '天' } as const)[every[2].toLowerCase() as 'm' | 'h' | 'd']}`
  const daily = s.match(/^daily\s+(\d{1,2}):(\d{2})$/i)
  if (daily) return `每天 ${hhmm(Number(daily[1]), Number(daily[2]))}`
  const weekdays = s.match(/^weekdays\s+(\d{1,2}):(\d{2})$/i)
  if (weekdays) return `工作日 ${hhmm(Number(weekdays[1]), Number(weekdays[2]))}`
  // "每天9:00", "工作日 9点", "每周一 9点半": the same words with the time written the same way everywhere.
  const natural = s.match(/^(每天|每日|工作日|每周[一二三四五六日天]|每星期[一二三四五六日天])\s*(\d{1,2})\s*(?::|：|点)\s*(半|\d{1,2})?$/)
  if (natural) {
    const minute = natural[3] === '半' ? 30 : Number(natural[3] || 0)
    return `${natural[1] === '每日' ? '每天' : natural[1]} ${hhmm(Number(natural[2]), minute)}`
  }
  return s
}

/** Local midnight `back` days before `now` (negative: after); stepping by calendar day keeps it right across DST. */
function dayStart(now: number, back: number): number {
  const d = new Date(now)
  d.setHours(0, 0, 0, 0)
  d.setDate(d.getDate() - back)
  return d.getTime()
}

/** A moment (unix seconds) in the words of a calendar: 今天 09:00, 明天 09:00, 11月20日 09:00. */
export function whenText(unixSec: number, now: number = Date.now()): string {
  if (!unixSec || unixSec <= 0) return ''
  const ms = unixSec * 1000
  const d = new Date(ms)
  const t = hhmm(d.getHours(), d.getMinutes())
  if (ms >= dayStart(now, 0) && ms < dayStart(now, -1)) return `今天 ${t}`
  if (ms >= dayStart(now, -1) && ms < dayStart(now, -2)) return `明天 ${t}`
  if (ms >= dayStart(now, 1) && ms < dayStart(now, 0)) return `昨天 ${t}`
  if (d.getFullYear() === new Date(now).getFullYear()) return `${d.getMonth() + 1}月${d.getDate()}日 ${t}`
  return `${d.getFullYear()}/${d.getMonth() + 1}/${d.getDate()} ${t}`
}

export function nextText(job: Job, now: number = Date.now()): string {
  if (!job.enabled) return '已暂停'
  if (!job.nextRunAt) return '没有下一次'
  if (job.heldUntil && job.heldUntil === job.nextRunAt) return `免打扰，已推迟到 ${whenText(job.nextRunAt, now)}`
  return `下次 ${whenText(job.nextRunAt, now)}`
}

const OUTCOME: Record<string, string> = {
  running: '运行中',
  completed: '已完成',
  failed: '失败',
  cancelled: '已取消',
  interrupted: '中途中断',
}

const clip = (s: string, n: number) => (s.length > n ? `${s.slice(0, n)}…` : s)

/** When the job last ran and how it went. The run's outcome is not whether a phone received anything. */
export function lastText(job: Job, now: number = Date.now()): string {
  if (!job.lastRunAt) return '还没运行过'
  const base = `上次 ${whenText(job.lastRunAt, now)}`
  const outcome = OUTCOME[job.lastStatus]
  if (!outcome) return base
  if (job.lastStatus === 'failed' && job.lastError) return `${base} · 失败：${clip(job.lastError, 24)}`
  return `${base} · ${outcome}`
}

/** The full failure, for a tooltip; '' when the last run did not fail. */
export function lastDetail(job: Job): string {
  return job.lastStatus === 'failed' ? job.lastError : ''
}

/** The reason a new job cannot be created yet, or '' when it can. The engine checks the schedule itself. */
export function jobProblem(spec: string, prompt: string): string {
  if (!spec.trim()) return '请写下什么时候做'
  if (!prompt.trim()) return '请写下要做的事'
  return ''
}

/** The spec strings the engine's scheduler understands (internal/scheduler/spec.go), as one-click choices. */
export const PRESETS = [
  { label: '每天 9:00', spec: '每天9:00' },
  { label: '工作日 9:00', spec: '工作日 9:00' },
  { label: '每周一 9:00', spec: '每周一 9:00' },
  { label: '每天 18:00', spec: '每天18:00' },
  { label: '每 2 小时', spec: 'every 2h' },
] as const

/** Starting points for an empty page; each fills the new-job dialog. */
export const EXAMPLES = [
  { title: '每日简报', spec: '每天9:00', prompt: '汇总工作文件夹里昨天新增和修改的文件，写成一段简报，列出需要我关注的事项。' },
  { title: '周报草稿', spec: '每周五 17:00', prompt: '根据工作文件夹里本周的文档和记录，起草一份周报：本周完成、遇到的问题、下周计划。' },
  { title: '文件整理', spec: '工作日 18:00', prompt: '检查工作文件夹里新增的文件，按类型和项目归类，列出建议的整理方案，等我确认后再移动。' },
] as const

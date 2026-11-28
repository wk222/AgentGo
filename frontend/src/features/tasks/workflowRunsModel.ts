// 工作流运行历史的纯逻辑。
//
// 数据形状照后端（internal/workflow/store.go）：
//   - ListWorkflowRuns(workflowID, limit) -> RunRow[]        workflowID 为空 = 所有工作流
//   - GetWorkflowRun(runID) -> {success, run, steps}
//   时间戳是 Unix 秒。status: running / paused / completed / failed。
//
// 这里只做"看"，不做"续跑"：续跑要 checkPointID 和 interruptID，它们只在工作流暂停那一刻的
// 响应里出现，运行记录里没存。拿不到就不假装能续——一个点了必然失败的按钮比没有更糟。

export interface RunRow {
  id: string
  workflow_id: string
  input?: string
  output?: string
  status: string
  error?: string
  created_at: number
  updated_at: number
}

export interface StepRow {
  id: string
  run_id: string
  node_id: string
  node_type: string
  status: string
  input?: string
  output?: string
  error?: string
  created_at: number
  updated_at: number
}

export type Tone = 'ok' | 'bad' | 'warn' | 'live' | 'idle'

/** running 超过这么久没更新，多半是程序被关掉或崩了，不是还在跑。 */
export const STALE_RUNNING_SEC = 30 * 60

export function isStaleRunning(r: Pick<RunRow, 'status' | 'updated_at'>, nowSec: number): boolean {
  return r.status === 'running' && r.updated_at > 0 && nowSec - r.updated_at > STALE_RUNNING_SEC
}

export function statusLabel(r: Pick<RunRow, 'status' | 'updated_at'>, nowSec: number): string {
  if (isStaleRunning(r, nowSec)) return '疑似中断'
  switch (r.status) {
    case 'running': return '运行中'
    case 'paused': return '暂停中'
    case 'completed': return '已完成'
    case 'failed': return '失败'
    default: return r.status || '未知'
  }
}

export function statusTone(r: Pick<RunRow, 'status' | 'updated_at'>, nowSec: number): Tone {
  if (isStaleRunning(r, nowSec)) return 'warn'
  switch (r.status) {
    case 'running': return 'live'
    case 'paused': return 'warn'
    case 'completed': return 'ok'
    case 'failed': return 'bad'
    default: return 'idle'
  }
}

export function stepTone(status: string): Tone {
  if (status === 'completed') return 'ok'
  if (status === 'failed') return 'bad'
  if (status === 'running') return 'live'
  return 'idle'
}

/** 运行时长。没结束的（running/paused）不给时长，免得显示一个会误导的"耗时"。 */
export function durationLabel(r: Pick<RunRow, 'status' | 'created_at' | 'updated_at'>): string {
  if (r.status !== 'completed' && r.status !== 'failed') return ''
  const sec = Math.max(0, (r.updated_at || 0) - (r.created_at || 0))
  if (!r.created_at || !r.updated_at) return ''
  if (sec < 1) return '不到 1 秒'
  if (sec < 60) return `${sec} 秒`
  if (sec < 3600) return `${Math.floor(sec / 60)} 分 ${sec % 60} 秒`
  return `${Math.floor(sec / 3600)} 小时 ${Math.floor((sec % 3600) / 60)} 分`
}

/** 最新的在前；同一秒的按 id 稳定排序。 */
export function sortRuns(rows: RunRow[] | null | undefined): RunRow[] {
  if (!Array.isArray(rows)) return []
  return rows.filter(r => r && r.id).slice().sort((a, b) =>
    (b.created_at || 0) - (a.created_at || 0) || a.id.localeCompare(b.id))
}

/** 失败的步骤排最前——展开一条运行，人想看的是"哪一步坏了"。其余保持执行顺序。 */
export function orderSteps(steps: StepRow[] | null | undefined): StepRow[] {
  if (!Array.isArray(steps)) return []
  const failed = steps.filter(s => s.status === 'failed')
  const rest = steps.filter(s => s.status !== 'failed')
  return [...failed, ...rest]
}

export function workflowName(id: string, defs: Array<{ id: string; name?: string }> | null | undefined): string {
  const hit = Array.isArray(defs) ? defs.find(d => d && d.id === id) : undefined
  return (hit?.name || '').trim() || id || '（未知工作流）'
}

/** 多行内容折成一行并截断，列表里只看个大概。 */
export function oneLine(text: string | undefined, max = 80): string {
  const s = String(text || '').replace(/\s+/g, ' ').trim()
  return s.length <= max ? s : s.slice(0, max) + '…'
}

export function runsHeadline(rows: RunRow[], nowSec: number): string {
  if (rows.length === 0) return '还没有工作流运行记录。'
  const failed = rows.filter(r => r.status === 'failed').length
  const paused = rows.filter(r => r.status === 'paused').length
  const stale = rows.filter(r => isStaleRunning(r, nowSec)).length
  const parts = [`最近 ${rows.length} 次运行`]
  if (failed > 0) parts.push(`${failed} 次失败`)
  if (paused > 0) parts.push(`${paused} 次停在暂停`)
  if (stale > 0) parts.push(`${stale} 次疑似中断（超过 30 分钟没有更新）`)
  return parts.join('，') + '。'
}

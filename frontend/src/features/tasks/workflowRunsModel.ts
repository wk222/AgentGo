// 工作流运行历史的纯逻辑。
//
// 数据形状照后端（internal/workflow/store.go）：
//   - ListWorkflowRuns(workflowID, limit) -> RunRow[]        workflowID 为空 = 所有工作流
//   - GetWorkflowRun(runID) -> {success, run, steps}
//   时间戳是 Unix 秒。status: running / paused / completed / failed。
//
// 这里看运行、也看暂停点的谱系：续跑要 checkPointID 和 interruptID，它们只在工作流暂停那一刻的
// 响应里出现，运行记录里没存。检查点 id 能按后端公式算出来，interruptID 由谱系给出，所以"从更早的
// 一代继续"是能点的东西；最新那一代的普通续跑仍然不在这里（它属于暂停那一刻的响应）。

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

// —— 检查点谱系 / 时间旅行 ——
//
// 后端的检查点 id 是 wf:<workflowID>:<runID>（internal/workflow.CheckpointID），运行记录里
// workflow_id 和 id 都有，所以这里算得出来，不是猜的。谱系本身由 ListWorkflowLineage 给出。

/** 这次运行的检查点 id。 */
export function checkpointIDFor(r: Pick<RunRow, 'workflow_id' | 'id'>): string {
  return `wf:${r.workflow_id}:${r.id}`
}

export interface LineageRow {
  generation: number
  checkpoint_id: string
  interrupt_id: string
  kind: string
  /** 这一支从哪一代恢复出来的；0 = 这次运行自己的起点。 */
  parent: number
  created_at: number
}

/** 把 IPC 的 entries 变成能安全渲染的行：形状不对的丢掉，按代排序。 */
export function normalizeLineage(raw: unknown): LineageRow[] {
  if (!Array.isArray(raw)) return []
  const out: LineageRow[] = []
  for (const e of raw) {
    if (!e || typeof e !== 'object') continue
    const x = e as Record<string, unknown>
    const generation = Number(x.generation)
    if (!Number.isFinite(generation) || generation <= 0) continue
    out.push({
      generation,
      checkpoint_id: String(x.checkpoint_id || ''),
      interrupt_id: String(x.interrupt_id || ''),
      kind: String(x.kind || ''),
      parent: Number(x.parent) || 0,
      created_at: Number(x.created_at) || 0,
    })
  }
  return out.sort((a, b) => a.generation - b.generation)
}

export function lineageKindLabel(kind: string): string {
  switch (kind) {
    case 'ask_user': return '等待回答'
    case 'tool_approval': return '等待审批'
    case 'wait_signal': return '等待信号'
    default: return kind || '暂停'
  }
}

/**
 * 从某个暂停点继续要带的数据。ask_user 节点收 {"payload": 文本}；审批走待办面板、信号要等
 * emit，各自的恢复通道不在这里，所以返回 null——不给一个点了必然失败的按钮。
 */
export function resumePayloadFor(kind: string, answer: string): string | null {
  if (kind !== 'ask_user') return null
  const text = String(answer || '').trim()
  if (!text) return null
  return JSON.stringify({ payload: text })
}

// —— 节点进度 ——
//
// 节点跑的过程中可以自己报进度（后端 workflow:node-event），不落库，只在运行时推给界面。
// 形状不对的丢掉：事件通道是松的，不能让一条脏事件把列表弄坏。

export interface NodeEventRow {
  run_id: string
  node_id: string
  kind: string
  text: string
}

export function normalizeNodeEvent(raw: unknown): NodeEventRow | null {
  if (!raw || typeof raw !== 'object') return null
  const x = raw as Record<string, unknown>
  const nodeID = String(x.node_id || '')
  if (!nodeID) return null
  return {
    run_id: String(x.run_id || ''),
    node_id: nodeID,
    kind: String(x.kind || ''),
    text: String(x.text || ''),
  }
}

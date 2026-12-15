// Pure helpers for Mate's Automation → Workflows tab: normalizing definitions, filtering,
// latest run summaries, and practical office workflow starters.
import type { RunRow } from '@agentgo/features/tasks/workflowRunsModel'

export interface WorkflowCard {
  id: string
  name: string
  description: string
  nodeCount: number
  edgeCount: number
}

export interface WorkflowStarter {
  id: string
  title: string
  desc: string
  prompt: string
}

export type RunTone = 'ok' | 'bad' | 'warn' | 'live' | 'idle'

const STALE_RUNNING_SEC = 30 * 60

export const WORKFLOW_STARTERS: ReadonlyArray<WorkflowStarter> = [
  {
    id: 'daily-digest',
    title: '每日资料汇总简报',
    desc: '扫描工作文件夹当天新增文档，提取要点并输出简报',
    prompt: '请帮我创建一个可复用的工作流：1）扫描当前工作文件夹今天新增或修改的文档；2）提取关键结论和待办；3）整理成一份简报 Markdown 保存到工作文件夹。建好后保存为工作流，方便我以后一键运行。',
  },
  {
    id: 'excel-reconcile',
    title: '多表清洗对账并出报告',
    desc: '自动读取两份表格、核对差异并生成异常清单',
    prompt: '请帮我创建一个“表格清洗与对账”工作流：读取输入的两个表格路径，统一列名和格式后对比差异行，最后输出差异汇总表格并说明异常条目。建好后保存为工作流。',
  },
  {
    id: 'doc-review',
    title: '文档审阅与风险清单',
    desc: '分段通读合同或方案，逐项标出风险点与修改建议',
    prompt: '请帮我创建一个“方案/合同审阅”工作流：先列出核心章节与关键约束，再分点检查歧义、遗漏项和风险点，最后输出一份结构化的审阅清单。建好后保存为工作流。',
  },
]

function str(v: unknown): string {
  return typeof v === 'string' ? v : v == null ? '' : String(v)
}

export function normalizeWorkflows(raw: unknown): WorkflowCard[] {
  if (!Array.isArray(raw)) return []
  const out: WorkflowCard[] = []
  for (const r of raw) {
    if (!r || typeof r !== 'object') continue
    const o = r as Record<string, unknown>
    const id = str(o.id).trim()
    if (!id) continue
    const name = str(o.name).trim() || id
    const description = str(o.description).trim()
    const nodeCount = Array.isArray(o.nodes) ? o.nodes.length : 0
    const edgeCount = Array.isArray(o.edges) ? o.edges.length : 0
    out.push({ id, name, description, nodeCount, edgeCount })
  }
  return out
}

export function filterWorkflows(list: ReadonlyArray<WorkflowCard>, query: string): WorkflowCard[] {
  const q = query.trim().toLowerCase()
  if (!q) return [...list]
  return list.filter(wf =>
    wf.name.toLowerCase().includes(q) || wf.description.toLowerCase().includes(q) || wf.id.toLowerCase().includes(q),
  )
}

export function workflowMetaText(wf: Pick<WorkflowCard, 'nodeCount' | 'edgeCount'>): string {
  if (wf.nodeCount <= 0) return '空白流程'
  return `${wf.nodeCount} 个步骤 · ${wf.edgeCount} 条连线`
}

export function latestRunByWorkflow(runs: unknown): Record<string, RunRow> {
  if (!Array.isArray(runs)) return {}
  const map: Record<string, RunRow> = {}
  for (const r of runs) {
    if (!r || typeof r !== 'object') continue
    const row = r as RunRow
    if (!row.workflow_id) continue
    const prev = map[row.workflow_id]
    if (!prev || Number(row.created_at || 0) > Number(prev.created_at || 0)) {
      map[row.workflow_id] = row
    }
  }
  return map
}

export function runTone(status: string, updatedAt = 0, nowSec = Math.floor(Date.now() / 1000)): RunTone {
  if (!status) return 'idle'
  if (status === 'running' && updatedAt > 0 && nowSec - updatedAt > STALE_RUNNING_SEC) return 'warn'
  switch (status) {
    case 'completed': return 'ok'
    case 'failed': return 'bad'
    case 'paused': return 'warn'
    case 'running': return 'live'
    default: return 'idle'
  }
}

export function runStatusText(status: string, updatedAt = 0, nowSec = Math.floor(Date.now() / 1000)): string {
  if (!status) return '尚未运行'
  if (status === 'running' && updatedAt > 0 && nowSec - updatedAt > STALE_RUNNING_SEC) return '疑似中断'
  switch (status) {
    case 'completed': return '已完成'
    case 'failed': return '失败'
    case 'paused': return '暂停中'
    case 'running': return '运行中'
    default: return status
  }
}

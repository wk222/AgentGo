// 「任务看板」的纯展示逻辑：三列分组、拖动的合法性、计数。
//
// 后端 kanban 包（ListBoards / ListTasks / CreateTask / UpdateTaskStatus）是完整的，
// 前端一个入口都没有——用户没法看见也改不了自己的任务看板。
//
// 纯函数，不碰 DOM。

/** Go: kanban.Task。状态只有三档。 */
export interface KanbanTask {
  id: string
  board_id?: string
  title: string
  status: string
  sort?: number
}

/** Go: bridge.ListKanbanBoards 的一行。 */
export interface KanbanBoard {
  id: string
  title: string
  tasks?: number
}

/** 三列，顺序固定：没做 → 在做 → 做完。 */
export const COLUMNS = [
  { id: 'todo', label: '待办' },
  { id: 'doing', label: '进行中' },
  { id: 'done', label: '已完成' },
] as const

export type ColumnID = typeof COLUMNS[number]['id']

/** 后端认的合法状态；未知状态归到 todo，不让一条脏数据把整列弄丢。 */
export function normalizeStatus(status: string): ColumnID {
  const s = String(status || '').toLowerCase().trim()
  if (s === 'doing' || s === 'done') return s
  return 'todo'
}

export function columnLabel(id: string): string {
  return COLUMNS.find(c => c.id === id)?.label ?? id
}

/**
 * 按三列分组。列顺序固定，列内按 sort 再按标题，
 * 这样同一个任务不会因为列表返回顺序变化而在界面上跳。
 */
export function groupByColumn(tasks: KanbanTask[] | null | undefined): Array<{ id: ColumnID; label: string; tasks: KanbanTask[] }> {
  const all = Array.isArray(tasks) ? tasks : []
  const buckets = new Map<ColumnID, KanbanTask[]>()
  for (const c of COLUMNS) buckets.set(c.id, [])
  for (const t of all) {
    const id = normalizeStatus(t?.status)
    buckets.get(id)!.push(t)
  }
  return COLUMNS.map(c => ({
    id: c.id,
    label: c.label,
    tasks: buckets.get(c.id)!.slice().sort((a, b) => {
      const sa = typeof a.sort === 'number' ? a.sort : 0
      const sb = typeof b.sort === 'number' ? b.sort : 0
      if (sa !== sb) return sa - sb
      return String(a.title || '').localeCompare(String(b.title || ''))
    }),
  }))
}

/** 总数与各列数量。标题上要用。 */
export function counts(tasks: KanbanTask[] | null | undefined): { total: number; todo: number; doing: number; done: number } {
  const all = Array.isArray(tasks) ? tasks : []
  let todo = 0, doing = 0, done = 0
  for (const t of all) {
    const c = normalizeStatus(t?.status)
    if (c === 'doing') doing++
    else if (c === 'done') done++
    else todo++
  }
  return { total: all.length, todo, doing, done }
}

/**
 * 能不能移动。同列不动（避免无意义的写库），未知目标列不动。
 * 这是拖动和下拉两种交互共用的判断。
 */
export function canMove(task: KanbanTask | null | undefined, to: string): boolean {
  if (!task) return false
  const target = normalizeStatus(to)
  if (!COLUMNS.some(c => c.id === target)) return false
  return normalizeStatus(task.status) !== target
}

/** 新任务的标题：去空白后不能为空。返回错误文案，空串表示可以建。 */
export function newTaskProblem(title: string): string {
  const t = String(title || '').trim()
  if (!t) return '标题不能为空'
  if (t.length > 200) return '标题太长了（超过 200 字）'
  return ''
}

/** 一句话结论：这板子上还剩多少没做完。 */
export function boardHeadline(tasks: KanbanTask[] | null | undefined): string {
  const c = counts(tasks)
  if (c.total === 0) return '这个看板还没有任务。'
  if (c.done === c.total) return `${c.total} 个任务全部完成。`
  return `${c.total} 个任务：${c.todo} 个待办、${c.doing} 个进行中、${c.done} 个已完成。`
}

/** 板子选择器的文字：标题 + 任务数。 */
export function boardLabel(b: KanbanBoard | null | undefined): string {
  if (!b) return ''
  const n = typeof b.tasks === 'number' ? b.tasks : 0
  return n > 0 ? `${b.title || b.id}（${n}）` : (b.title || b.id)
}

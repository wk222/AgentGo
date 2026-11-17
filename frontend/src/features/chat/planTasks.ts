import type { Message } from '../../stores/useChat'

// The to-do list an agent keeps through TaskCreate / TaskUpdate (or write_todos / todo_write),
// rebuilt from the tool calls in the transcript.
export interface PlanTaskItem {
  id: string
  subject: string
  status: 'pending' | 'in_progress' | 'completed'
}

export function extractSessionPlanTasks(messages: Message[]): PlanTaskItem[] {
  const map = new Map<string, PlanTaskItem>()
  let autoId = 0
  for (const m of messages) {
    if (m.type !== 'tool_call' || !m.toolName || !m.arguments) continue
    const name = m.toolName.trim()
    try {
      const args = JSON.parse(m.arguments)
      if (name === 'TaskCreate') {
        autoId++
        let id = String(args.id || args.taskId || autoId)
        if (m.content) {
          const match = String(m.content).match(/(?:id|task)[#:\s"]*([a-zA-Z0-9_-]+)/i)
          if (match?.[1]) id = match[1]
        }
        const subject = String(args.subject || args.title || args.description || `步骤 ${autoId}`).trim()
        map.set(id, { id, subject, status: 'pending' })
      } else if (name === 'TaskUpdate') {
        const id = String(args.taskId || args.id || '')
        const status = String(args.status || '')
        if (status === 'deleted') {
          map.delete(id)
        } else {
          const prev = map.get(id) || { id: id || String(++autoId), subject: String(args.subject || `步骤 ${id}`), status: 'pending' as const }
          if (args.subject) prev.subject = String(args.subject)
          if (status === 'in_progress' || status === 'completed' || status === 'pending') prev.status = status
          map.set(prev.id, prev)
        }
      } else if ((name === 'write_todos' || name === 'todo_write') && Array.isArray(args.todos)) {
        map.clear()
        args.todos.forEach((t: any, idx: number) => {
          const id = String(t.id || idx + 1)
          const st = t.status === 'completed' || t.status === 'in_progress' ? t.status : 'pending'
          map.set(id, { id, subject: String(t.content || t.subject || t.title || `步骤 ${idx + 1}`), status: st })
        })
      }
    } catch {}
  }
  return Array.from(map.values())
}

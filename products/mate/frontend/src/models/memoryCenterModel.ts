// Pure scope filtering and normalization helpers for Mate's Memory Center page.
import type { MemoryRecord } from '@agentgo/shared/ipc/types'

export type MemoryScopeFilter = 'all' | 'user' | 'project' | 'session'

const SCOPE_LABELS: Record<string, string> = {
  user: '个人偏好',
  project: '项目记忆',
  workspace: '项目记忆',
  session: '会话记忆',
  global: '全局记忆',
}

export function scopeLabel(scope: string): string {
  const key = String(scope || '').trim().toLowerCase()
  return SCOPE_LABELS[key] ?? (scope || '通用记忆')
}

export function normalizeMemoryRecords(raw: unknown): MemoryRecord[] {
  if (!Array.isArray(raw)) return []
  return raw
    .filter((r): r is MemoryRecord => Boolean(r && typeof r === 'object' && typeof (r as any).id === 'string'))
    .slice()
    .sort((a, b) => Number(b.updated_at || b.created_at || 0) - Number(a.updated_at || a.created_at || 0))
}

export function filterMemories(
  records: readonly MemoryRecord[],
  scope: MemoryScopeFilter,
  query: string,
): MemoryRecord[] {
  const q = query.trim().toLowerCase()
  return records.filter(r => {
    const s = String(r.scope || '').toLowerCase()
    if (scope !== 'all') {
      if (scope === 'project') {
        if (s !== 'project' && s !== 'workspace') return false
      } else if (s !== scope) {
        return false
      }
    }
    if (!q) return true
    return (
      String(r.content || '').toLowerCase().includes(q) ||
      String(r.modality || '').toLowerCase().includes(q) ||
      String(r.scope || '').toLowerCase().includes(q)
    )
  })
}

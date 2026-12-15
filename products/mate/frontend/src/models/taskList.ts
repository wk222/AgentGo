// How the sidebar arranges tasks beyond "newest first": the ones the person pinned on top, the ones put away
// (archived) behind a fold at the end. The engine keeps neither, so both are the person's own notes, kept in this
// window (state/useTaskMeta.ts). Pure, so it is unit-tested.
import { groupSessions, sessionTime, type SessionLike } from './sessionGroups'

export interface TaskMeta {
  /** Ids of pinned tasks, the most recently pinned first. */
  pinned: string[]
  /** Ids of archived tasks, the most recently archived first. */
  archived: string[]
}

/** One section of the list: a time bucket, or a project in project mode. */
export interface TaskGroup<T> {
  key: string
  label: string
  items: T[]
}

export interface TaskList<T> {
  pinned: T[]
  groups: TaskGroup<T>[]
  archived: T[]
}

export interface ArrangeOptions<T> {
  /** 'time' (the default) groups by recency; 'project' groups by the project a task belongs to. */
  groupBy?: 'time' | 'project'
  /** Where a task belongs; a null or empty key means it is not filed under a project. */
  projectOf?: (s: T) => { key: string; label: string } | null
}

const without = (ids: string[], id: string) => ids.filter(x => x !== id)

/** Notes as they were saved, however damaged: only non-empty strings count, each once. */
export function readMeta(raw: unknown): TaskMeta {
  const list = (v: unknown): string[] => {
    const out: string[] = []
    if (Array.isArray(v)) for (const x of v) if (typeof x === 'string' && x !== '' && !out.includes(x)) out.push(x)
    return out
  }
  const o = raw && typeof raw === 'object' ? raw as Record<string, unknown> : {}
  const archived = list(o.archived)
  // A task cannot be both: putting it away wins.
  return { pinned: list(o.pinned).filter(id => !archived.includes(id)), archived }
}

export const emptyMeta = (): TaskMeta => ({ pinned: [], archived: [] })

/** Pinned (to the top of the pins) or not. */
export function withPin(meta: TaskMeta, id: string, on: boolean): TaskMeta {
  const pinned = without(meta.pinned, id)
  return { pinned: on ? [id, ...pinned] : pinned, archived: without(meta.archived, id) }
}

/** Put away (and unpinned: a task put away is not on top), or brought back. */
export function withArchive(meta: TaskMeta, id: string, on: boolean): TaskMeta {
  const archived = without(meta.archived, id)
  return { pinned: without(meta.pinned, id), archived: on ? [id, ...archived] : archived }
}

/** The task is gone (deleted): forget it everywhere. */
export function withoutTask(meta: TaskMeta, id: string): TaskMeta {
  return { pinned: without(meta.pinned, id), archived: without(meta.archived, id) }
}

/** The tasks as the sidebar lists them. Notes about tasks that are not in `sessions` (deleted elsewhere) are ignored. */
export function arrangeTasks<T extends SessionLike>(
  sessions: T[],
  meta: TaskMeta,
  idOf: (s: T) => string,
  now: number = Date.now(),
  options: ArrangeOptions<T> = {},
): TaskList<T> {
  const archivedIds = new Set(meta.archived)
  const byId = new Map<string, T>()
  for (const s of sessions) byId.set(idOf(s), s)

  const pinned: T[] = []
  for (const id of meta.pinned) {
    const s = byId.get(id)
    if (s && !archivedIds.has(id) && !pinned.includes(s)) pinned.push(s)
  }
  const pinnedIds = new Set(pinned.map(idOf))
  const rest = sessions.filter(s => !archivedIds.has(idOf(s)) && !pinnedIds.has(idOf(s)))
  const archived = sessions.filter(s => archivedIds.has(idOf(s))).sort((a, b) => sessionTime(b) - sessionTime(a))
  const groups = options.groupBy === 'project' && options.projectOf
    ? groupByProject(rest, options.projectOf)
    : groupSessions(rest, now)
  return { pinned, groups, archived }
}

/** Sections by project, sorted by name; tasks with no project go last, under 未归属. */
export function groupByProject<T>(sessions: T[], projectOf: (s: T) => { key: string; label: string } | null): TaskGroup<T>[] {
  const buckets = new Map<string, { label: string; items: T[] }>()
  const unbound: T[] = []
  for (const s of sessions) {
    const p = projectOf(s)
    if (!p || !p.key) {
      unbound.push(s)
      continue
    }
    const b = buckets.get(p.key) ?? { label: p.label || p.key, items: [] }
    b.items.push(s)
    buckets.set(p.key, b)
  }
  const groups: TaskGroup<T>[] = [...buckets.entries()]
    .sort((a, b) => a[1].label.localeCompare(b[1].label, 'zh-CN'))
    .map(([key, b]) => ({ key: `project:${key}`, label: b.label, items: b.items }))
  if (unbound.length) groups.push({ key: 'project:', label: '未归属', items: unbound })
  return groups
}

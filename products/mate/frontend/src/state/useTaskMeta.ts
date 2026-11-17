// Which tasks are pinned and which are put away. The engine keeps neither, so they are the person's notes, a module
// singleton saved in localStorage like the rest of the window's preferences (models/taskList.ts has the rules).
import { reactive, watch } from 'vue'
import { emptyMeta, readMeta, withArchive, withPin, withoutTask, type TaskMeta } from '../models/taskList'

const KEY = 'mate-tasks.v1'

function load(): TaskMeta {
  try {
    return readMeta(JSON.parse(localStorage.getItem(KEY) || 'null'))
  } catch {
    return emptyMeta()
  }
}

const meta = reactive<TaskMeta>(load())

const apply = (next: TaskMeta) => {
  meta.pinned = next.pinned
  meta.archived = next.archived
}

watch(
  () => [meta.pinned, meta.archived],
  () => {
    try { localStorage.setItem(KEY, JSON.stringify({ pinned: meta.pinned, archived: meta.archived })) } catch { /* a note may be lost */ }
  },
  { deep: true },
)

export function useTaskMeta() {
  return {
    meta,
    isPinned: (id: string) => meta.pinned.includes(id),
    isArchived: (id: string) => meta.archived.includes(id),
    pin: (id: string) => apply(withPin(meta, id, true)),
    unpin: (id: string) => apply(withPin(meta, id, false)),
    archive: (id: string) => apply(withArchive(meta, id, true)),
    restore: (id: string) => apply(withArchive(meta, id, false)),
    /** The task was deleted: nothing about it is worth keeping. */
    forget: (id: string) => apply(withoutTask(meta, id)),
  }
}

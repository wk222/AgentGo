import { defineComponent, onMounted, ref, computed } from 'vue'
import { LoaderCircle, Plus, RefreshCw } from 'lucide-vue-next'
import { wailsCall } from '../../shared/wails'
import { notify } from '../../shared/ui/notify'
import {
  COLUMNS, boardHeadline, boardLabel, canMove, counts, groupByColumn, newTaskProblem, normalizeStatus,
  type KanbanBoard, type KanbanTask,
} from './kanbanModel'
import './kanban.css'

// 任务看板：用户自己的待办板，三列（待办 / 进行中 / 已完成）。
//
// 这和上面的"运行中的任务"不是一回事：那边是运行时正在跑的作业，这边是人自己
// 列的计划。后端 kanban 包一直是完整的，前端没有入口，所以这张板子之前看不见。
//
// 移动用下拉而不是拖动：拖动在窄面板里容易误触，而且没有键盘路径。
export default defineComponent({
  name: 'KanbanBoardView',
  setup() {
    const boards = ref<KanbanBoard[]>([])
    const boardID = ref('default')
    const tasks = ref<KanbanTask[]>([])
    const loading = ref(true)
    const error = ref('')
    const busyID = ref('')
    const newTitle = ref('')
    const creating = ref(false)

    const groups = computed(() => groupByColumn(tasks.value))
    const stat = computed(() => counts(tasks.value))

    const loadTasks = async (id: string) => {
      try {
        const list = await wailsCall('ListKanbanTasks', id)
        tasks.value = Array.isArray(list) ? (list as KanbanTask[]) : []
        error.value = ''
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
        tasks.value = []
      }
    }

    const load = async () => {
      loading.value = true
      try {
        const list = await wailsCall('ListKanbanBoards')
        boards.value = Array.isArray(list) ? (list as KanbanBoard[]) : []
        // 选中的板子不在了就退回第一块（或默认）。
        if (!boards.value.some(b => b.id === boardID.value)) {
          boardID.value = boards.value[0]?.id || 'default'
        }
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
        boards.value = []
      }
      await loadTasks(boardID.value)
      loading.value = false
    }

    onMounted(() => { void load() })

    const pickBoard = async (id: string) => {
      if (boardID.value === id) return
      boardID.value = id
      await loadTasks(id)
    }

    const move = async (task: KanbanTask, to: string) => {
      if (!canMove(task, to) || busyID.value) return
      busyID.value = task.id
      const previous = task.status
      // 先把界面改过来：这是一个用户会觉得"应该立刻生效"的操作。
      // 失败时再改回去，并把原因说出来。
      task.status = normalizeStatus(to)
      try {
        const res = await wailsCall('UpdateKanbanTaskStatus', task.id, normalizeStatus(to))
        if (res?.success === false) throw new Error(String(res.error || '修改失败'))
      } catch (e) {
        task.status = previous
        notify.error('改状态失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        busyID.value = ''
      }
    }

    const create = async () => {
      const problem = newTaskProblem(newTitle.value)
      if (problem || creating.value) {
        if (problem) notify.warning(problem)
        return
      }
      creating.value = true
      try {
        const res = await wailsCall('CreateKanbanTask', boardID.value, newTitle.value.trim(), 'todo')
        if (res?.success === false) throw new Error(String(res.error || '创建失败'))
        newTitle.value = ''
        await loadTasks(boardID.value)
        await refreshBoards()
      } catch (e) {
        notify.error('创建失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        creating.value = false
      }
    }

    /** 只刷新板子列表（任务数变了），不重载任务。 */
    const refreshBoards = async () => {
      try {
        const list = await wailsCall('ListKanbanBoards')
        boards.value = Array.isArray(list) ? (list as KanbanBoard[]) : []
      } catch { /* 板子数只是辅助，刷新失败不影响任务 */ }
    }

    return () => (
      <section class="kanban-block">
        <div class="kanban-head">
          <div class="kanban-head-left">
            <span class="kanban-title">任务看板</span>
            {boards.value.length > 0 && (
              <select
                class="kanban-board-select"
                value={boardID.value}
                onChange={(e) => void pickBoard((e.target as HTMLSelectElement).value)}
              >
                {boards.value.map(b => (
                  <option key={b.id} value={b.id}>{boardLabel(b)}</option>
                ))}
              </select>
            )}
            <span class="kanban-headline">{boardHeadline(tasks.value)}</span>
          </div>
          <button type="button" class="kanban-refresh" onClick={() => void load()} disabled={loading.value}>
            {loading.value ? <LoaderCircle size={13} class="spin" /> : <RefreshCw size={13} />}
          </button>
        </div>

        {error.value && <div class="kanban-error">读取失败：{error.value}</div>}

        <div class="kanban-add">
          <input
            class="kanban-input"
            value={newTitle.value}
            placeholder="新任务标题，回车添加"
            disabled={creating.value}
            onInput={(e) => { newTitle.value = (e.target as HTMLInputElement).value }}
            onKeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); void create() } }}
          />
          <button type="button" class="kanban-btn" disabled={creating.value || !newTitle.value.trim()} onClick={() => void create()}>
            {creating.value ? <LoaderCircle size={13} class="spin" /> : <Plus size={13} />}
            添加
          </button>
        </div>

        <div class="kanban-cols">
          {groups.value.map(col => (
            <div key={col.id} class="kanban-col">
              <div class="kanban-col-head">
                <span class={`kanban-dot dot-${col.id}`}></span>
                <span class="kanban-col-label">{col.label}</span>
                <span class="kanban-col-count">{col.tasks.length}</span>
              </div>
              <div class="kanban-col-body">
                {col.tasks.length === 0 ? (
                  <div class="kanban-empty">空</div>
                ) : (
                  col.tasks.map(t => (
                    <div key={t.id} class={['kanban-card', busyID.value === t.id && 'busy']}>
                      <div class="kanban-card-title" title={t.title}>{t.title}</div>
                      <div class="kanban-card-actions">
                        {COLUMNS.filter(c => c.id !== col.id).map(c => (
                          <button
                            key={c.id}
                            type="button"
                            class="kanban-move"
                            disabled={!!busyID.value}
                            title={`移到「${c.label}」`}
                            onClick={() => void move(t, c.id)}
                          >
                            → {c.label}
                          </button>
                        ))}
                      </div>
                    </div>
                  ))
                )}
              </div>
            </div>
          ))}
        </div>

        {stat.value.total > 0 && (
          <div class="kanban-foot">
            共 {stat.value.total} 个 · 待办 {stat.value.todo} · 进行中 {stat.value.doing} · 已完成 {stat.value.done}
          </div>
        )}
      </section>
    )
  },
})

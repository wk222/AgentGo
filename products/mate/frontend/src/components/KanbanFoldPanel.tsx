// Collapsible Kanban board inside ProactivePage: synchronized with proactive OpenLoops so completing
// a todo automatically closes its linked OpenLoop reminder.
import { computed, defineComponent, onMounted, ref, type PropType } from 'vue'
import { CheckCircle2, ChevronDown, ChevronRight, Circle, ListTodo, Plus, RefreshCw } from 'lucide-vue-next'
import type { KanbanTaskReply } from '@agentgo/shared/ipc/types'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'

export default defineComponent({
  name: 'KanbanFoldPanel',
  props: {
    onChanged: { type: Function as PropType<() => void>, default: undefined },
  },
  setup(props) {
    const open = ref(false)
    const loading = ref(false)
    const creating = ref(false)
    const draftTitle = ref('')
    const tasks = ref<KanbanTaskReply[]>([])

    const load = async () => {
      loading.value = true
      try {
        const list = await wailsCall('ListKanbanTasks', 'default').catch(() => [])
        tasks.value = Array.isArray(list) ? list : []
      } finally {
        loading.value = false
      }
    }

    onMounted(() => { void load() })

    const openTasks = computed(() => tasks.value.filter(t => t.status !== 'done'))
    const doneTasks = computed(() => tasks.value.filter(t => t.status === 'done'))

    const createTask = async () => {
      const title = draftTitle.value.trim()
      if (!title || creating.value) return
      creating.value = true
      try {
        const res = await wailsCall('CreateKanbanTask', 'default', title, 'todo')
        if (res?.success === false) {
          notify.error(res.error || '添加待办失败')
          return
        }
        draftTitle.value = ''
        notify.success('已添加待办（主动搭档将纳入跟进上下文）')
        await load()
        props.onChanged?.()
      } catch (e: any) {
        notify.error(`添加待办失败：${e?.message || e}`)
      } finally {
        creating.value = false
      }
    }

    const toggleTask = async (task: KanbanTaskReply) => {
      const nextStatus = task.status === 'done' ? 'todo' : 'done'
      try {
        const res = await wailsCall('UpdateKanbanTaskStatus', task.id, nextStatus) as { success?: boolean; closed_open_loops?: number; error?: string }
        if (res?.success === false) {
          notify.error(res.error || '更新状态失败')
          return
        }
        const closed = Number(res?.closed_open_loops || 0)
        if (nextStatus === 'done' && closed > 0) {
          notify.success(`已完成待办，并自动关闭 ${closed} 条关联主动提醒`)
        } else {
          notify.success(nextStatus === 'done' ? '已标记完成' : '已重新打开待办')
        }
        await load()
        props.onChanged?.()
      } catch (e: any) {
        notify.error(`更新失败：${e?.message || e}`)
      }
    }

    return () => (
      <section class="mt-pro-fold">
        <button type="button" class="mt-pro-fold-head" aria-expanded={open.value} onClick={() => { open.value = !open.value; if (open.value) void load() }}>
          <span class="mt-pro-fold-title">
            <ListTodo size={15} />
            <strong>待办看板（与主动 OpenLoop 双向同步）</strong>
            <em>
              待办 {openTasks.value.length} 项 · 已完 {doneTasks.value.length} 项
            </em>
          </span>
          {open.value ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
        </button>

        {open.value && (
          <div class="mt-pro-fold-body">
            <div class="mt-durable-head">
              <span class="mt-pro-muted-tip">勾选完成后，主动智能体会自动闭合对应未完待办（OpenLoop）提醒。</span>
              <button type="button" class="mt-btn" disabled={loading.value} onClick={() => void load()}>
                <RefreshCw size={12} class={loading.value ? 'mt-spin' : ''} />刷新
              </button>
            </div>

            <div class="mt-kanban-add">
              <input
                class="mt-pro-select"
                placeholder="输入新待办事项，按 Enter 加入看板…"
                value={draftTitle.value}
                onInput={(e: Event) => { draftTitle.value = (e.target as HTMLInputElement).value }}
                onKeydown={(e: KeyboardEvent) => { if (e.key === 'Enter') void createTask() }}
              />
              <button type="button" class="mt-btn primary" disabled={creating.value || !draftTitle.value.trim()} onClick={() => void createTask()}>
                <Plus size={12} />添加待办
              </button>
            </div>

            {tasks.value.length === 0 ? (
              <p class="mt-pro-muted-tip">看板暂无待办；对话中的未完承诺与手动添加项都会汇集到这里。</p>
            ) : (
              <div class="mt-kanban-list">
                {tasks.value.map(t => {
                  const isDone = t.status === 'done'
                  return (
                    <div key={t.id} class={['mt-kanban-row', isDone && 'done']}>
                      <button
                        type="button"
                        class="mt-kanban-check"
                        title={isDone ? '标为未完成' : '标为已完成并闭合 OpenLoop'}
                        onClick={() => void toggleTask(t)}
                      >
                        {isDone ? <CheckCircle2 size={16} /> : <Circle size={16} />}
                      </button>
                      <span class="mt-kanban-title">{t.title}</span>
                      <span class={['mt-pro-badge', isDone && 'ok']}>{isDone ? '已完成' : t.status === 'doing' ? '进行中' : '待处理'}</span>
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        )}
      </section>
    )
  },
})

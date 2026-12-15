// Collapsible DurableTask panel inside ProactivePage: inspect steps, pause, resume, retry, diagnose, or take over.
import { defineComponent, onMounted, ref } from 'vue'
import { Activity, ChevronDown, ChevronRight, ListTree, Pause, Play, Plus, RefreshCw, RotateCcw, Stethoscope, UserCheck, X } from 'lucide-vue-next'
import type { AdminDurableTaskDTO, AdminStepTrace } from '@agentgo/shared/ipc/types'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import { formatRelTime } from '../models/proactiveModel'

const STATUS_LABEL: Record<string, string> = {
  pending: '排队中',
  running: '执行中',
  paused: '已暂停',
  completed: '已完成',
  failed: '待接管/失败',
  cancelled: '已取消',
}

export default defineComponent({
  name: 'DurableTasksPanel',
  setup() {
    const open = ref(false)
    const loading = ref(false)
    const tasks = ref<AdminDurableTaskDTO[]>([])
    const takeoverId = ref('')
    const takeoverText = ref('')
    const diagResult = ref<Record<string, string>>({})
    const expandedTraceId = ref('')
    const tracesByTask = ref<Record<string, AdminStepTrace[]>>({})
    const traceLoadingId = ref('')
    const newGoal = ref('')
    const creatingGoal = ref(false)

    const createDurableTask = async () => {
      const goal = newGoal.value.trim()
      if (!goal || creatingGoal.value) return
      creatingGoal.value = true
      try {
        const res = await wailsCall('CreateAdminDurableTask', goal)
        if (res?.success === false) {
          notify.error(res.error || '派发长程任务失败')
          return
        }
        newGoal.value = ''
        notify.success('已派发后台长程任务')
        await load()
      } catch (e: any) {
        notify.error(`派发失败：${e?.message || e}`)
      } finally {
        creatingGoal.value = false
      }
    }

    const load = async () => {
      loading.value = true
      try {
        const list = await wailsCall('ListAdminTasks', 20, 0).catch(() => [])
        tasks.value = Array.isArray(list) ? list : []
      } finally {
        loading.value = false
      }
    }

    onMounted(() => { void load() })

    const runAction = async (label: string, fn: () => Promise<unknown>) => {
      try {
        await fn()
        notify.success(label)
        await load()
      } catch (e: any) {
        notify.error(`操作失败：${e?.message || e}`)
      }
    }

    const diagnose = async (id: string) => {
      try {
        const res = await wailsCall('DiagnoseAdminTask', id)
        diagResult.value[id] = typeof res === 'string' ? res : JSON.stringify(res)
      } catch (e: any) {
        notify.error(`诊断失败：${e?.message || e}`)
      }
    }

    const submitTakeover = async (id: string) => {
      const note = takeoverText.value.trim()
      if (!note) return
      await runAction('已注入人工结果并恢复推进', () => wailsCall('TakeOverAdminTask', id, note))
      takeoverId.value = ''
      takeoverText.value = ''
    }

    const toggleTraces = async (id: string) => {
      if (expandedTraceId.value === id) {
        expandedTraceId.value = ''
        return
      }
      expandedTraceId.value = id
      traceLoadingId.value = id
      try {
        const list = await wailsCall('GetAdminTaskTraces', id).catch(() => [])
        tracesByTask.value[id] = Array.isArray(list) ? list : []
      } finally {
        traceLoadingId.value = ''
      }
    }

    const activeCount = () => tasks.value.filter(t => ['pending', 'running', 'paused', 'failed'].includes(t.status)).length

    return () => (
      <section class="mt-pro-fold">
        <button type="button" class="mt-pro-fold-head" aria-expanded={open.value} onClick={() => { open.value = !open.value; if (open.value) void load() }}>
          <span class="mt-pro-fold-title">
            <Activity size={15} />
            <strong>长程后台任务（Durable Tasks）</strong>
            <em>
              共 {tasks.value.length} 项
              {activeCount() > 0 ? ` · 活跃/待处理 ${activeCount()} 项` : ''}
            </em>
          </span>
          {open.value ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
        </button>

        {open.value && (
          <div class="mt-pro-fold-body">
            <div class="mt-durable-head">
              <span class="mt-pro-muted-tip">支持跨会话、崩溃恢复与异常重规划的多步骤后台任务。</span>
              <button type="button" class="mt-btn" disabled={loading.value} onClick={() => void load()}>
                <RefreshCw size={12} class={loading.value ? 'mt-spin' : ''} />刷新
              </button>
            </div>

            <div class="mt-kanban-add">
              <input
                class="mt-pro-select"
                placeholder="手动派发后台长程目标（例如：定期汇总本周变更并跑回归）…"
                value={newGoal.value}
                onInput={(e: Event) => { newGoal.value = (e.target as HTMLInputElement).value }}
                onKeydown={(e: KeyboardEvent) => { if (e.key === 'Enter') void createDurableTask() }}
              />
              <button type="button" class="mt-btn primary" disabled={creatingGoal.value || !newGoal.value.trim()} onClick={() => void createDurableTask()}>
                <Plus size={12} />{creatingGoal.value ? '派发中…' : '派发任务'}
              </button>
            </div>

            {tasks.value.length === 0 ? (
              <p class="mt-pro-muted-tip">暂无长程任务；当主动发现识别出复杂多步目标时可一键转入此处执行。</p>
            ) : (
              <div class="mt-durable-list">
                {tasks.value.map(t => {
                  const total = Array.isArray(t.steps) ? t.steps.length : 0
                  const stepIdx = Math.min(Number(t.current_step || 0) + 1, Math.max(total, 1))
                  const isRunning = t.status === 'running' || t.status === 'pending'
                  const isPaused = t.status === 'paused'
                  const isFailed = t.status === 'failed'
                  return (
                    <div key={t.id} class="mt-durable-card">
                      <div class="mt-durable-row">
                        <div class="mt-durable-title">
                          <span class={['mt-pro-badge', isFailed ? 'warn' : t.status === 'completed' ? 'ok' : '']}>
                            {STATUS_LABEL[t.status] || t.status}
                          </span>
                          <strong>{t.goal}</strong>
                        </div>
                        <span class="mt-pro-time">
                          {total > 0 ? `步骤 ${stepIdx}/${total} · ` : ''}
                          {formatRelTime(t.updated_at || t.created_at)}
                        </span>
                      </div>

                      {t.last_error && <div class="mt-durable-err">异常：{t.last_error}</div>}
                      {diagResult.value[t.id] && <div class="mt-durable-diag">诊断：{diagResult.value[t.id]}</div>}

                      <div class="mt-durable-actions">
                        {isRunning && (
                          <button type="button" class="mt-btn" onClick={() => void runAction('已暂停长程任务', () => wailsCall('PauseAdminTask', t.id))}>
                            <Pause size={12} />暂停
                          </button>
                        )}
                        {isPaused && (
                          <button type="button" class="mt-btn primary" onClick={() => void runAction('已恢复执行', () => wailsCall('ResumeAdminTask', t.id))}>
                            <Play size={12} />继续
                          </button>
                        )}
                        {(isFailed || t.status === 'cancelled') && (
                          <button type="button" class="mt-btn primary" onClick={() => void runAction('已重新排队执行', () => wailsCall('RetryAdminTask', t.id))}>
                            <RotateCcw size={12} />重试
                          </button>
                        )}
                        {(isPaused || isFailed || isRunning) && (
                          <button type="button" class="mt-btn" onClick={() => { takeoverId.value = takeoverId.value === t.id ? '' : t.id }}>
                            <UserCheck size={12} />人工接管
                          </button>
                        )}
                        <button type="button" class="mt-btn" onClick={() => void diagnose(t.id)}>
                          <Stethoscope size={12} />诊断
                        </button>
                        <button type="button" class="mt-btn" onClick={() => void toggleTraces(t.id)}>
                          <ListTree size={12} />{expandedTraceId.value === t.id ? '收起轨迹' : '执行轨迹'}
                        </button>
                        {t.status !== 'completed' && t.status !== 'cancelled' && (
                          <button type="button" class="mt-btn" onClick={() => void runAction('已取消任务', () => wailsCall('CancelAdminTask', t.id))}>
                            <X size={12} />取消
                          </button>
                        )}
                      </div>

                      {expandedTraceId.value === t.id && (
                        <div class="mt-durable-traces">
                          {traceLoadingId.value === t.id ? (
                            <span class="mt-pro-muted-tip">正在加载步骤轨迹…</span>
                          ) : (tracesByTask.value[t.id] || []).length === 0 ? (
                            <span class="mt-pro-muted-tip">暂无步骤轨迹记录。</span>
                          ) : (
                            (tracesByTask.value[t.id] || []).map((tr, idx) => (
                              <div key={`${tr.step_index}-${idx}`} class="mt-durable-trace-row">
                                <div class="mt-durable-trace-head">
                                  <strong>#{tr.step_index + 1} {tr.action}</strong>
                                  <span>{tr.duration_ms} ms</span>
                                </div>
                                {tr.output && <div class="mt-durable-trace-out">{tr.output}</div>}
                                {tr.error && <div class="mt-durable-err">异常：{tr.error}</div>}
                              </div>
                            ))
                          )}
                        </div>
                      )}

                      {takeoverId.value === t.id && (
                        <div class="mt-durable-takeover">
                          <input
                            class="mt-pro-select"
                            placeholder="输入当前步骤的人工结论或处理结果…"
                            value={takeoverText.value}
                            onInput={(e: Event) => { takeoverText.value = (e.target as HTMLInputElement).value }}
                            onKeydown={(e: KeyboardEvent) => { if (e.key === 'Enter') void submitTakeover(t.id) }}
                          />
                          <button type="button" class="mt-btn primary" onClick={() => void submitTakeover(t.id)}>
                            提交并续跑
                          </button>
                        </div>
                      )}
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

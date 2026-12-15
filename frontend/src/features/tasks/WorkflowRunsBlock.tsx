import { computed, defineComponent, onMounted, onUnmounted, ref } from 'vue'
import { wailsCall, wailsEvents } from '../../shared/wails'
import {
  checkpointIDFor, durationLabel, lineageKindLabel, normalizeLineage, normalizeNodeEvent, oneLine, orderSteps,
  resumePayloadFor, runsHeadline, sortRuns, statusLabel, statusTone, stepTone,
  workflowName, type LineageRow, type NodeEventRow, type RunRow, type StepRow,
} from './workflowRunsModel'
import './workflow-runs.css'

// 任务 / 工作流运行历史：跑过几次、哪次失败、失败在哪一步。
//
// 步骤是只读的。停在暂停上的运行多一段"暂停点"：每次暂停都留了一份快照，可以从更早的一代
// 重新回答（时间旅行）。只有 ask_user 那一类给按钮——审批和信号有自己的恢复通道。
// 底部是节点自己报的进度（实时事件，不落库）。
const MAX_NODE_EVENTS = 20
export default defineComponent({
  name: 'WorkflowRunsBlock',
  setup() {
    const runs = ref<RunRow[]>([])
    const defs = ref<Array<{ id: string; name?: string }>>([])
    const loading = ref(false)
    const error = ref('')
    const openId = ref('')
    const stepsById = ref<Record<string, StepRow[]>>({})
    const stepError = ref('')
    const loadingSteps = ref(false)
    const lineageById = ref<Record<string, LineageRow[]>>({})
    const lineageError = ref('')
    const loadingLineage = ref(false)
    const answers = ref<Record<string, string>>({})
    const resuming = ref('')
    const resumeNote = ref('')
    const nodeEvents = ref<NodeEventRow[]>([])
    let offNodeEvents: (() => void) | null = null

    const load = async () => {
      loading.value = true
      error.value = ''
      try {
        const [rows, wfs] = await Promise.all([
          wailsCall('ListWorkflowRuns', '', 30),
          // 名字取不到不影响列表，退回显示 id。
          wailsCall('ListWorkflows').catch(() => []),
        ])
        runs.value = sortRuns(rows)
        defs.value = Array.isArray(wfs) ? wfs : []
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        loading.value = false
      }
    }
    onMounted(() => {
      void load()
      const events = wailsEvents()
      if (!events) return
      const off = events.On('workflow:node-event', (raw: any) => {
        const row = normalizeNodeEvent(raw?.name === 'workflow:node-event' ? raw.data : raw)
        if (!row) return
        nodeEvents.value = [...nodeEvents.value, row].slice(-MAX_NODE_EVENTS)
      })
      if (typeof off === 'function') offNodeEvents = off
    })
    onUnmounted(() => { offNodeEvents?.() })

    const now = () => Math.floor(Date.now() / 1000)
    const headline = computed(() => runsHeadline(runs.value, now()))

    const loadLineage = async (r: RunRow) => {
      loadingLineage.value = true
      lineageError.value = ''
      try {
        const res = await wailsCall('ListWorkflowLineage', checkpointIDFor(r))
        if (res?.success === false) throw new Error(String(res.error || '读取失败'))
        lineageById.value = { ...lineageById.value, [r.id]: normalizeLineage(res?.entries) }
      } catch (e) {
        lineageError.value = e instanceof Error ? e.message : String(e)
      } finally {
        loadingLineage.value = false
      }
    }

    const toggle = async (r: RunRow) => {
      if (openId.value === r.id) { openId.value = ''; return }
      openId.value = r.id
      stepError.value = ''
      lineageError.value = ''
      resumeNote.value = ''
      if (!stepsById.value[r.id]) {
        loadingSteps.value = true
        try {
          const res = await wailsCall('GetWorkflowRun', r.id)
          if (res?.success === false) throw new Error(String(res.error || '读取失败'))
          stepsById.value = { ...stepsById.value, [r.id]: orderSteps(res?.steps) }
        } catch (e) {
          stepError.value = e instanceof Error ? e.message : String(e)
        } finally {
          loadingSteps.value = false
        }
      }
      if (r.status === 'paused' && !lineageById.value[r.id]) await loadLineage(r)
    }

    const resumeFrom = async (r: RunRow, e: LineageRow, key: string) => {
      const payload = resumePayloadFor(e.kind, answers.value[key] || '')
      if (payload === null) return
      resuming.value = key
      resumeNote.value = ''
      try {
        const res = await wailsCall('ResumeWorkflowFromGeneration', r.workflow_id, checkpointIDFor(r), e.generation, payload)
        if (res?.success === false) throw new Error(String(res.error || '恢复失败'))
        resumeNote.value = `已从第 ${e.generation} 代继续。`
        // 状态、步骤、谱系都变了，重新读一遍。
        const steps = { ...stepsById.value }
        delete steps[r.id]
        stepsById.value = steps
        const lineage = { ...lineageById.value }
        delete lineage[r.id]
        lineageById.value = lineage
        await load()
        if (openId.value === r.id) await loadLineage(r)
      } catch (err) {
        resumeNote.value = '恢复失败：' + (err instanceof Error ? err.message : String(err))
      } finally {
        resuming.value = ''
      }
    }

    const when = (sec: number) => (sec ? new Date(sec * 1000).toLocaleString('zh-CN', { hour12: false }) : '')

    return () => (
      <div class="wfruns-block">
        <div class="wfruns-head">
          <div class="wfruns-head-text">
            <span class="wfruns-title">工作流运行历史</span>
            <span class="wfruns-headline">{headline.value}</span>
          </div>
          <button class="tm-btn sm" disabled={loading.value} onClick={() => void load()}>
            {loading.value ? '读取中…' : '刷新'}
          </button>
        </div>
        {error.value && <div class="wfruns-error">读取失败：{error.value}</div>}

        {runs.value.map(r => {
          const tone = statusTone(r, now())
          const open = openId.value === r.id
          const steps = stepsById.value[r.id] || []
          const lineage = lineageById.value[r.id] || []
          return (
            <div key={r.id} class={['wfruns-row', 'tone-' + tone, open ? 'open' : '']}>
              <button class="wfruns-row-main" onClick={() => void toggle(r)} aria-expanded={open}>
                <span class={['wfruns-dot', 'tone-' + tone]} />
                <span class="wfruns-name">{workflowName(r.workflow_id, defs.value)}</span>
                <span class={['wfruns-status', 'tone-' + tone]}>{statusLabel(r, now())}</span>
                <span class="wfruns-meta">
                  {when(r.created_at)}
                  {durationLabel(r) && ` · 耗时 ${durationLabel(r)}`}
                </span>
              </button>
              {!open && r.error && <div class="wfruns-brief bad">{oneLine(r.error, 120)}</div>}
              {open && (
                <div class="wfruns-detail">
                  {r.input && <div class="wfruns-io"><b>输入</b><span>{oneLine(r.input, 400)}</span></div>}
                  {r.output && <div class="wfruns-io"><b>输出</b><span>{oneLine(r.output, 400)}</span></div>}
                  {r.error && <div class="wfruns-io bad"><b>错误</b><span>{oneLine(r.error, 400)}</span></div>}
                  {r.status === 'paused' && (
                    <div class="wfruns-lineage">
                      <div class="wfruns-lineage-head">暂停点（可以从更早的一代重新回答）</div>
                      {loadingLineage.value && <div class="wfruns-brief">正在读取暂停点…</div>}
                      {lineageError.value && <div class="wfruns-error">暂停点读取失败：{lineageError.value}</div>}
                      {!loadingLineage.value && !lineageError.value && lineage.length === 0 && (
                        <div class="wfruns-brief">这次运行没有留下暂停点快照。</div>
                      )}
                      {lineage.map(e => {
                        const key = `${r.id}#${e.generation}`
                        const canResume = resumePayloadFor(e.kind, answers.value[key] || '') !== null
                        return (
                          <div key={e.generation} class="wfruns-gen">
                            <span class="wfruns-gen-no">第 {e.generation} 代</span>
                            <span class="wfruns-gen-kind">{lineageKindLabel(e.kind)}</span>
                            <span class="wfruns-gen-meta">
                              {when(e.created_at)}
                              {e.parent ? ` · 来自第 ${e.parent} 代` : ''}
                            </span>
                            {e.kind === 'ask_user' ? (
                              <span class="wfruns-gen-act">
                                <input
                                  class="wfruns-gen-input"
                                  value={answers.value[key] || ''}
                                  placeholder="这次的回答…"
                                  onInput={ev => {
                                    answers.value = { ...answers.value, [key]: (ev.target as HTMLInputElement).value }
                                  }}
                                />
                                <button
                                  class="tm-btn sm"
                                  disabled={!canResume || resuming.value === key}
                                  onClick={() => void resumeFrom(r, e, key)}
                                >
                                  {resuming.value === key ? '恢复中…' : '从这里继续'}
                                </button>
                              </span>
                            ) : (
                              <span class="wfruns-gen-note">这类暂停点在自己的面板里恢复</span>
                            )}
                          </div>
                        )
                      })}
                      {resumeNote.value && <div class="wfruns-brief">{resumeNote.value}</div>}
                    </div>
                  )}
                  {loadingSteps.value && !steps.length && <div class="wfruns-brief">正在读取步骤…</div>}
                  {stepError.value && <div class="wfruns-error">步骤读取失败：{stepError.value}</div>}
                  {!loadingSteps.value && !stepError.value && steps.length === 0 && (
                    <div class="wfruns-brief">这次运行没有记录步骤。</div>
                  )}
                  {steps.map(s => (
                    <div key={s.id} class={['wfruns-step', 'tone-' + stepTone(s.status)]}>
                      <span class={['wfruns-dot', 'tone-' + stepTone(s.status)]} />
                      <span class="wfruns-step-node">{s.node_id}</span>
                      <span class="wfruns-step-type">{s.node_type}</span>
                      <span class="wfruns-step-out">
                        {s.error ? oneLine(s.error, 160) : oneLine(s.output, 160)}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )
        })}

        {nodeEvents.value.length > 0 && (
          <div class="wfruns-live">
            <div class="wfruns-live-head">
              <span class="wfruns-lineage-head">节点进度（实时，不落库）</span>
              <button class="tm-btn sm" onClick={() => { nodeEvents.value = [] }}>清空</button>
            </div>
            {nodeEvents.value.map((e, i) => (
              <div key={i} class="wfruns-live-row">
                <span class="wfruns-live-node">{e.node_id}</span>
                <span class="wfruns-live-kind">{e.kind}</span>
                <span class="wfruns-live-text">{oneLine(e.text, 160)}</span>
              </div>
            ))}
          </div>
        )}
      </div>
    )
  },
})

// Automation → Workflows tab: card list, 1-click run dialog, run history + step viewer,
// starter prompts ("let assistant build a workflow"), and on-demand lazy-loaded canvas editor.
import { computed, defineAsyncComponent, defineComponent, onBeforeUnmount, onMounted, reactive, ref, type PropType } from 'vue'
import {
  ArrowLeft, CheckCircle2, ChevronDown, ChevronRight, ExternalLink, History, Play,
  Plus, RefreshCw, Search, Sparkles, Workflow, X,
} from 'lucide-vue-next'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import type { RunRow, StepRow } from '@agentgo/features/tasks/workflowRunsModel'
import { formatClockTime, formatRelTime } from '../models/proactiveModel'
import {
  filterWorkflows, latestRunByWorkflow, normalizeWorkflows, runStatusText, runTone,
  WORKFLOW_STARTERS, workflowMetaText, type WorkflowCard,
} from '../models/workflowsModel'
import { useComposer } from '../state/useComposer'
import { useMateChat, useTaskActions } from '../state/mateChat'

const LazyWorkflowEditor = defineAsyncComponent(async () => {
  await import('@agentgo/styles/workflow.css')
  return import('@agentgo/features/workflow/WorkflowEditor')
})

function formatRunOutput(res: any): string {
  if (!res || typeof res !== 'object') return ''
  const out = res.output ?? res.result ?? res
  if (typeof out === 'string') return out
  try {
    return JSON.stringify(out, null, 2)
  } catch {
    return String(out)
  }
}

export default defineComponent({
  name: 'MateWorkflowsPanel',
  props: {
    onLoaded: { type: Function as PropType<(count: number) => void>, default: undefined },
    onEditingChange: { type: Function as PropType<(editing: boolean) => void>, default: undefined },
  },
  setup(props) {
    const chat = useMateChat()
    const actions = useTaskActions(chat)
    const composer = useComposer()

    const list = ref<WorkflowCard[]>([])
    const runs = ref<RunRow[]>([])
    const loaded = ref(false)
    const query = ref('')
    const editingWf = ref<WorkflowCard | null>(null)

    const createDlg = reactive({ open: false, name: '', description: '', error: '', saving: false })
    const runDlg = reactive({
      open: false,
      wf: null as WorkflowCard | null,
      input: '',
      running: false,
      output: '',
      error: '',
      interrupted: false,
      checkpointId: '',
      interruptId: '',
      interruptKind: '',
      resumeInput: '',
    })
    const histDlg = reactive({
      open: false,
      wf: null as WorkflowCard | null,
      loading: false,
      rows: [] as RunRow[],
      expandedRunId: '',
      stepsByRun: {} as Record<string, StepRow[]>,
    })

    const setEditing = (wf: WorkflowCard | null) => {
      editingWf.value = wf
      props.onEditingChange?.(Boolean(wf))
    }

    const load = async () => {
      try {
        const [wfRaw, runsRaw] = await Promise.all([
          wailsCall('ListWorkflows'),
          wailsCall('ListWorkflowRuns', '', 60).catch(() => []),
        ])
        list.value = normalizeWorkflows(wfRaw)
        runs.value = Array.isArray(runsRaw) ? runsRaw : []
        props.onLoaded?.(list.value.length)
      } catch (e: any) {
        notify.error(`读取工作流失败：${e?.message || e}`)
      } finally {
        loaded.value = true
      }
    }

    onMounted(() => {
      void load()
      document.addEventListener('keydown', onKey)
    })
    onBeforeUnmount(() => {
      document.removeEventListener('keydown', onKey)
      props.onEditingChange?.(false)
    })

    function onKey(e: KeyboardEvent) {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      if (runDlg.open) runDlg.open = false
      else if (histDlg.open) histDlg.open = false
      else if (createDlg.open) createDlg.open = false
    }

    const latestMap = computed(() => latestRunByWorkflow(runs.value))
    const shown = computed(() => filterWorkflows(list.value, query.value))

    const askPartnerCreate = (promptText?: string) => {
      actions.startNew()
      composer.fillText(
        promptText || '请帮我设计并保存一个可复用的工作流：先说明步骤，再把工作流保存起来，方便我以后直接点运行。',
      )
    }

    const submitCreate = async () => {
      if (createDlg.saving) return
      const name = createDlg.name.trim()
      if (!name) {
        createDlg.error = '请填写流程名称'
        return
      }
      createDlg.saving = true
      createDlg.error = ''
      try {
        const id = `wf-${Date.now()}`
        const def = { id, name, description: createDlg.description.trim(), nodes: [], edges: [] }
        const r = await wailsCall('SaveWorkflow', def)
        if (r?.success === false) {
          createDlg.error = String(r.error || '创建失败')
          return
        }
        const { emptyFlowgramDoc } = await import('@agentgo/features/workflow/model/flowgramAdapter')
        await wailsCall('SaveWorkflowFlowgram', id, JSON.stringify(emptyFlowgramDoc()))
        createDlg.open = false
        createDlg.name = ''
        createDlg.description = ''
        await load()
        const created = list.value.find(w => w.id === id) || { id, name, description: def.description, nodeCount: 0, edgeCount: 0 }
        setEditing(created)
      } catch (e: any) {
        createDlg.error = `创建失败：${e?.message || e}`
      } finally {
        createDlg.saving = false
      }
    }

    const openRunDialog = (wf: WorkflowCard) => {
      Object.assign(runDlg, {
        open: true,
        wf,
        input: '',
        running: false,
        output: '',
        error: '',
        interrupted: false,
        checkpointId: '',
        interruptId: '',
        interruptKind: '',
        resumeInput: '',
      })
    }

    const handleWorkflowReply = (res: any, wfName: string) => {
      if (res?.interrupted) {
        runDlg.interrupted = true
        runDlg.checkpointId = String(res.checkpoint_id || '')
        runDlg.interruptId = String(res.interrupt_id || '')
        runDlg.interruptKind = String(res.interrupt_kind || '')
        runDlg.error = String(res.error || '工作流需要人工输入后恢复继续')
        return
      }
      runDlg.interrupted = false
      if (res?.success === false) {
        runDlg.error = String(res.error || '运行失败')
      } else {
        runDlg.output = formatRunOutput(res) || '运行完成'
        notify.success(`「${wfName}」运行完成`)
      }
    }

    const submitRun = async () => {
      if (!runDlg.wf || runDlg.running) return
      runDlg.running = true
      runDlg.error = ''
      runDlg.output = ''
      runDlg.interrupted = false
      try {
        const res = await wailsCall('RunWorkflow', runDlg.wf.id, runDlg.input)
        handleWorkflowReply(res, runDlg.wf.name)
        await load()
      } catch (e: any) {
        runDlg.error = `运行失败：${e?.message || e}`
      } finally {
        runDlg.running = false
      }
    }

    const submitResume = async () => {
      if (!runDlg.wf || runDlg.running) return
      runDlg.running = true
      runDlg.error = ''
      try {
        const payload = runDlg.resumeInput.trim() || '{}'
        const res = await wailsCall('ResumeWorkflow', runDlg.wf.id, runDlg.checkpointId, runDlg.interruptId, payload)
        handleWorkflowReply(res, runDlg.wf.name)
        await load()
      } catch (e: any) {
        runDlg.error = `恢复失败：${e?.message || e}`
      } finally {
        runDlg.running = false
      }
    }

    const openHistory = async (wf: WorkflowCard) => {
      Object.assign(histDlg, { open: true, wf, loading: true, rows: [], expandedRunId: '', stepsByRun: {} })
      try {
        const res = await wailsCall('ListWorkflowRuns', wf.id, 20)
        histDlg.rows = Array.isArray(res) ? res : []
      } catch (e: any) {
        notify.error(`读取运行记录失败：${e?.message || e}`)
      } finally {
        histDlg.loading = false
      }
    }

    const toggleRunSteps = async (runId: string) => {
      if (histDlg.expandedRunId === runId) {
        histDlg.expandedRunId = ''
        return
      }
      histDlg.expandedRunId = runId
      if (histDlg.stepsByRun[runId]) return
      try {
        const res = await wailsCall('GetWorkflowRun', runId)
        histDlg.stepsByRun[runId] = Array.isArray(res?.steps) ? res.steps : []
      } catch {
        histDlg.stepsByRun[runId] = []
      }
    }

    const openPopout = async (wfId: string) => {
      try {
        await wailsCall('OpenWorkflowWindow', wfId)
      } catch (e: any) {
        notify.error(`打开独立窗口失败：${e?.message || e}`)
      }
    }

    const renderCard = (wf: WorkflowCard) => {
      const latest = latestMap.value[wf.id]
      const tone = latest ? runTone(latest.status, latest.updated_at) : 'idle'
      const stText = latest ? runStatusText(latest.status, latest.updated_at) : '尚未运行'
      return (
        <article key={wf.id} class="mt-wf-card">
          <div class="mt-wf-card-top">
            <h3 title={wf.name}>{wf.name}</h3>
            <span class={['mt-wf-pill', tone]}>
              {tone === 'ok' && <CheckCircle2 size={11} />}
              {stText}
            </span>
          </div>
          <p class="mt-wf-desc" title={wf.description}>{wf.description || '多步骤自动化流程，可按需运行或编辑步骤。'}</p>
          <div class="mt-wf-meta">
            <span>{workflowMetaText(wf)}</span>
            {latest && <span>最近运行：{formatRelTime(latest.updated_at || latest.created_at)}</span>}
          </div>
          <footer class="mt-wf-foot">
            <button type="button" class="mt-btn primary" onClick={() => openRunDialog(wf)}>
              <Play size={12} />运行
            </button>
            <button type="button" class="mt-btn" onClick={() => setEditing(wf)}>
              画布编辑
            </button>
            <button type="button" class="mt-link-btn" onClick={() => void openHistory(wf)}>
              <History size={12} />记录
            </button>
          </footer>
        </article>
      )
    }

    const renderEmpty = () => (
      <div class="mt-empty wide">
        <Workflow size={30} strokeWidth={1.5} />
        <p>还没有工作流</p>
        <span>把需要重复多步做的事固化下来，随时一键重跑。可以让搭档帮你起草，或从常见模板开始：</span>
        <div class="mt-chips center">
          {WORKFLOW_STARTERS.map(s => (
            <button key={s.id} type="button" class="mt-chip" title={s.desc} onClick={() => askPartnerCreate(s.prompt)}>
              {s.title}
            </button>
          ))}
        </div>
      </div>
    )

    const renderCreateDialog = () => (
      <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget) createDlg.open = false }}>
        <div class="mt-modal sm" role="dialog" aria-modal="true" aria-label="新建空白工作流">
          <header class="mt-dlg-head">
            <h2>新建空白工作流</h2>
            <button type="button" class="mt-icon-btn" title="关闭 (Esc)" aria-label="关闭" onClick={() => { createDlg.open = false }}>
              <X size={17} />
            </button>
          </header>
          <div class="mt-dlg-body">
            <label class="mt-field">
              <span>名称</span>
              <input value={createDlg.name} maxlength={50} placeholder="例如：每日数据清洗简报" onInput={(e: Event) => { createDlg.name = (e.target as HTMLInputElement).value }} />
            </label>
            <label class="mt-field">
              <span>说明（可选）</span>
              <textarea rows={3} value={createDlg.description} placeholder="简单记下这个流程做什么" onInput={(e: Event) => { createDlg.description = (e.target as HTMLTextAreaElement).value }} />
            </label>
            {createDlg.error && <p class="mt-field-error" role="alert">{createDlg.error}</p>}
          </div>
          <footer class="mt-dlg-foot">
            <button type="button" class="mt-btn lg" onClick={() => { createDlg.open = false }}>取消</button>
            <button type="button" class="mt-btn primary lg" disabled={createDlg.saving} onClick={() => void submitCreate()}>
              {createDlg.saving ? '创建中…' : '创建并进入画布'}
            </button>
          </footer>
        </div>
      </div>
    )

    const renderRunDialog = () => (
      <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget) runDlg.open = false }}>
        <div class="mt-modal sm" role="dialog" aria-modal="true" aria-label="运行工作流">
          <header class="mt-dlg-head">
            <h2>运行「{runDlg.wf?.name}」</h2>
            <button type="button" class="mt-icon-btn" title="关闭 (Esc)" aria-label="关闭" onClick={() => { runDlg.open = false }}>
              <X size={17} />
            </button>
          </header>
          <div class="mt-dlg-body">
            <label class="mt-field">
              <span>输入内容（可选，支持纯文本或 JSON）</span>
              <textarea
                rows={4}
                value={runDlg.input}
                placeholder="例如：汇总今天工作区新增文件"
                onInput={(e: Event) => { runDlg.input = (e.target as HTMLTextAreaElement).value }}
              />
            </label>
            {runDlg.error && <p class="mt-field-error" role="alert">{runDlg.error}</p>}
            {runDlg.interrupted && (
              <div class="mt-durable-diag">
                <div><strong>工作流断点中断{runDlg.interruptKind ? ` (${runDlg.interruptKind})` : ''}</strong></div>
                <label class="mt-field">
                  <span>恢复输入（JSON 或确认参数）</span>
                  <input
                    value={runDlg.resumeInput}
                    placeholder='例如：{"approved": true}'
                    onInput={(e: Event) => { runDlg.resumeInput = (e.target as HTMLInputElement).value }}
                    onKeydown={(e: KeyboardEvent) => { if (e.key === 'Enter') void submitResume() }}
                  />
                </label>
              </div>
            )}
            {runDlg.output && <pre class="mt-wf-output">{runDlg.output}</pre>}
          </div>
          <footer class="mt-dlg-foot">
            <button type="button" class="mt-btn lg" onClick={() => { runDlg.open = false }}>关闭</button>
            {runDlg.interrupted ? (
              <button type="button" class="mt-btn primary lg" disabled={runDlg.running} onClick={() => void submitResume()}>
                {runDlg.running ? '恢复中…' : '提交并恢复执行'}
              </button>
            ) : (
              <button type="button" class="mt-btn primary lg" disabled={runDlg.running} onClick={() => void submitRun()}>
                {runDlg.running ? '运行中…' : '开始运行'}
              </button>
            )}
          </footer>
        </div>
      </div>
    )

    const renderHistoryDialog = () => (
      <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget) histDlg.open = false }}>
        <div class="mt-modal sm" role="dialog" aria-modal="true" aria-label="运行记录">
          <header class="mt-dlg-head">
            <h2>「{histDlg.wf?.name}」运行记录</h2>
            <button type="button" class="mt-icon-btn" title="关闭 (Esc)" aria-label="关闭" onClick={() => { histDlg.open = false }}>
              <X size={17} />
            </button>
          </header>
          <div class="mt-dlg-body">
            {histDlg.loading ? (
              <p class="mt-wf-empty-tip">正在读取记录…</p>
            ) : histDlg.rows.length === 0 ? (
              <p class="mt-wf-empty-tip">还没有运行记录。</p>
            ) : (
              <div class="mt-wf-runs">
                {histDlg.rows.map(r => {
                  const tone = runTone(r.status, r.updated_at)
                  const open = histDlg.expandedRunId === r.id
                  const steps = histDlg.stepsByRun[r.id] || []
                  return (
                    <div key={r.id} class="mt-wf-run">
                      <button type="button" class="mt-wf-run-head" onClick={() => void toggleRunSteps(r.id)}>
                        <span class={['mt-wf-pill', tone]}>{runStatusText(r.status, r.updated_at)}</span>
                        <span class="mt-wf-run-time">{formatClockTime(r.created_at)} · {formatRelTime(r.created_at)}</span>
                        {open ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                      </button>
                      {open && (
                        <div class="mt-wf-run-body">
                          {r.error && <p class="mt-field-error">{r.error}</p>}
                          {r.output && <pre class="mt-wf-output">{r.output}</pre>}
                          {steps.length > 0 && (
                            <ul class="mt-wf-steps">
                              {steps.map(st => (
                                <li key={st.id}>
                                  <strong>{st.node_id}</strong>
                                  <span>{st.node_type}</span>
                                  <em>{runStatusText(st.status, st.updated_at)}</em>
                                </li>
                              ))}
                            </ul>
                          )}
                        </div>
                      )}
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        </div>
      </div>
    )

    return () => {
      if (editingWf.value) {
        const wf = editingWf.value
        return (
          <div class="mt-wf-editor-shell">
            <header class="mt-wf-editor-bar">
              <button type="button" class="mt-btn" onClick={() => { setEditing(null); void load() }}>
                <ArrowLeft size={13} />返回列表
              </button>
              <strong title={wf.name}>{wf.name}</strong>
              <div class="mt-wf-editor-right">
                <button type="button" class="mt-btn" onClick={() => void openPopout(wf.id)}>
                  <ExternalLink size={13} />独立窗口打开
                </button>
              </div>
            </header>
            <div class="mt-wf-editor-host">
              <LazyWorkflowEditor
                initialWorkflowId={wf.id}
                embedded={true}
                listCount={list.value.length}
                onShowList={() => { setEditing(null); void load() }}
                onPopout={() => { void openPopout(wf.id) }}
              />
            </div>
          </div>
        )
      }

      return (
        <>
          <div class="mt-toolbar">
            <label class="mt-page-search">
              <Search size={14} />
              <input
                value={query.value}
                placeholder="搜索工作流"
                aria-label="搜索工作流"
                onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }}
              />
            </label>
            <div class="mt-wf-bar-actions">
              <button type="button" class="mt-btn lg" onClick={() => void load()}>
                <RefreshCw size={14} />刷新
              </button>
              <button type="button" class="mt-btn lg" onClick={() => askPartnerCreate()}>
                <Sparkles size={14} />让搭档编排
              </button>
              <button type="button" class="mt-btn primary lg" onClick={() => { createDlg.open = true; createDlg.error = '' }}>
                <Plus size={14} />新建空白流程
              </button>
            </div>
          </div>

          {!loaded.value ? null : list.value.length === 0 ? renderEmpty() : shown.value.length === 0 ? (
            <div class="mt-empty wide"><span>没有找到匹配的工作流。</span></div>
          ) : (
            <div class="mt-cards">{shown.value.map(renderCard)}</div>
          )}

          {createDlg.open && renderCreateDialog()}
          {runDlg.open && renderRunDialog()}
          {histDlg.open && renderHistoryDialog()}
        </>
      )
    }
  },
})

import { computed, defineComponent, onMounted, ref } from 'vue'
import { wailsCall } from '../../shared/wails'
import {
  durationLabel, oneLine, orderSteps, runsHeadline, sortRuns, statusLabel, statusTone, stepTone,
  workflowName, type RunRow, type StepRow,
} from './workflowRunsModel'
import './workflow-runs.css'

// 任务 / 工作流运行历史：跑过几次、哪次失败、失败在哪一步。
//
// 只读。续跑需要的 checkpoint 只在工作流暂停那一刻的响应里出现，历史记录里没有，
// 所以这里不放"继续"按钮——点了必然失败的按钮比没有更糟。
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
    onMounted(() => { void load() })

    const now = () => Math.floor(Date.now() / 1000)
    const headline = computed(() => runsHeadline(runs.value, now()))

    const toggle = async (r: RunRow) => {
      if (openId.value === r.id) { openId.value = ''; return }
      openId.value = r.id
      stepError.value = ''
      if (stepsById.value[r.id]) return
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
      </div>
    )
  },
})

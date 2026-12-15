// Scheduled tasks: cards for what runs by itself, a switch on each, and a small dialog to make a new one.
// Each run opens a new task in the sidebar; the engine's scheduler does the timing (internal/scheduler).
import { computed, defineComponent, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { CalendarClock, Clock, Play, Plus, Trash2, Workflow, X } from 'lucide-vue-next'
import {
  EXAMPLES, PRESETS, describeSpec, filterJobs, jobProblem, lastDetail, lastText, nextText, tabCounts,
  type Job, type JobTab,
} from '../models/scheduleModel'
import { featureOn } from '../product'
import { useSchedule } from '../state/useSchedule'
import PageTop from './PageTop'
import WorkflowsPanel from './WorkflowsPanel'

type AutoTab = 'cron' | 'workflows'

const TABS: { id: JobTab; label: string }[] = [
  { id: 'all', label: '全部' },
  { id: 'on', label: '运行中' },
  { id: 'off', label: '已暂停' },
]

export default defineComponent({
  name: 'MateSchedule',
  setup() {
    const sched = useSchedule()
    const hasWorkflows = featureOn('workflows')
    const section = ref<AutoTab>('cron')
    const wfCount = ref<number | null>(null)
    const tab = ref<JobTab>('all')
    const dialog = reactive({ open: false, title: '', spec: '', prompt: '', error: '', saving: false })

    onMounted(() => {
      void sched.load()
      document.addEventListener('keydown', onKey)
    })
    onBeforeUnmount(() => document.removeEventListener('keydown', onKey))
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape' && dialog.open && !e.defaultPrevented) dialog.open = false
    }

    const counts = computed(() => tabCounts(sched.state.jobs))
    const shown = computed(() => filterJobs(sched.state.jobs, tab.value))

    const openDialog = (seed?: { title: string; spec: string; prompt: string }) => {
      Object.assign(dialog, {
        open: true,
        title: seed?.title ?? '',
        spec: seed?.spec ?? PRESETS[0].spec,
        prompt: seed?.prompt ?? '',
        error: '',
        saving: false,
      })
    }

    const submit = async () => {
      if (dialog.saving) return
      dialog.error = jobProblem(dialog.spec, dialog.prompt)
      if (dialog.error) return
      dialog.saving = true
      const problem = await sched.create(dialog.title, dialog.spec, dialog.prompt)
      dialog.saving = false
      if (problem) {
        dialog.error = problem
        return
      }
      dialog.open = false
      tab.value = 'all'
    }

    const renderCard = (job: Job) => (
      <article key={job.id} class={['mt-job', !job.enabled && 'off']}>
        <div class="mt-job-top">
          <h3 title={job.title}>{job.title}</h3>
          <button
            type="button"
            role="switch"
            aria-checked={job.enabled}
            aria-label={job.enabled ? `暂停「${job.title}」` : `启用「${job.title}」`}
            class={['mt-switch', job.enabled && 'on']}
            onClick={() => { void sched.toggle(job) }}
          >
            <span />
          </button>
        </div>
        <div class="mt-job-row">
          <p class="mt-job-spec"><Clock size={13} />{describeSpec(job.spec) || '未设置时间'}</p>
          <span class="mt-job-last" title={lastDetail(job) || undefined}>{lastText(job)}</span>
        </div>
        <p class="mt-job-prompt" title={job.prompt}>{job.prompt}</p>
        <footer class="mt-job-foot">
          <span class="mt-job-meta">{nextText(job)}</span>
          <span class="mt-job-actions">
            <button type="button" class="mt-link-btn" title="现在就运行一次" onClick={() => { void sched.runNow(job) }}>
              <Play size={13} />立即运行
            </button>
            <button type="button" class="mt-icon-btn danger" title="删除" aria-label={`删除「${job.title}」`} onClick={() => { void sched.remove(job) }}>
              <Trash2 size={15} />
            </button>
          </span>
        </footer>
      </article>
    )

    const renderEmpty = () => (
      <div class="mt-empty wide">
        <CalendarClock size={30} strokeWidth={1.5} />
        <p>还没有定时任务</p>
        <span>设好时间和要做的事，到点我会自动开一个新任务去做。先从下面挑一个改一改：</span>
        <div class="mt-chips center">
          {EXAMPLES.map(ex => (
            <button key={ex.title} type="button" class="mt-chip" onClick={() => openDialog(ex)}>{ex.title}</button>
          ))}
        </div>
      </div>
    )

    const renderDialog = () => (
      <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget) dialog.open = false }}>
        <div class="mt-modal sm" role="dialog" aria-modal="true" aria-label="新建定时任务">
          <header class="mt-dlg-head">
            <h2>新建定时任务</h2>
            <button type="button" class="mt-icon-btn" title="关闭 (Esc)" aria-label="关闭" onClick={() => { dialog.open = false }}>
              <X size={17} />
            </button>
          </header>
          <div class="mt-dlg-body">
            <label class="mt-field">
              <span>名称（可不填）</span>
              <input value={dialog.title} maxlength={40} placeholder="例如：每日简报" onInput={(e: Event) => { dialog.title = (e.target as HTMLInputElement).value }} />
            </label>
            <div class="mt-field">
              <span>什么时候做</span>
              <div class="mt-chips">
                {PRESETS.map(p => (
                  <button key={p.spec} type="button" class={['mt-chip', dialog.spec === p.spec && 'on']} onClick={() => { dialog.spec = p.spec }}>{p.label}</button>
                ))}
              </div>
              <input
                value={dialog.spec}
                aria-label="时间规则"
                placeholder="也可以自己写：每天9:00 · 工作日 8:30 · 每周一 9点 · 每2小时 · 30分钟后"
                onInput={(e: Event) => { dialog.spec = (e.target as HTMLInputElement).value }}
              />
            </div>
            <label class="mt-field">
              <span>要做的事</span>
              <textarea
                rows={4}
                value={dialog.prompt}
                placeholder="例如：汇总工作文件夹里昨天新增的文件，写成一段简报"
                onInput={(e: Event) => { dialog.prompt = (e.target as HTMLTextAreaElement).value }}
              />
            </label>
            <p class="mt-field-note">到点后会自动开一个新任务来做这件事，结果出现在左侧任务列表里。任务用的是当前的工作文件夹和权限设置。</p>
            {dialog.error && <p class="mt-field-error" role="alert">{dialog.error}</p>}
          </div>
          <footer class="mt-dlg-foot">
            <button type="button" class="mt-btn lg" onClick={() => { dialog.open = false }}>取消</button>
            <button type="button" class="mt-btn primary lg" disabled={dialog.saving} onClick={() => { void submit() }}>{dialog.saving ? '正在创建…' : '创建'}</button>
          </footer>
        </div>
      </div>
    )

    return () => (
      <section class="mt-page">
        <PageTop />
        <div class="mt-page-scroll">
          <div class="mt-page-inner">
            <header class="mt-page-head">
              <div class="mt-page-title">
                <h1>{hasWorkflows ? '自动化' : '定时任务'}</h1>
                <p>{hasWorkflows ? '定时任务按点自动执行，工作流把多步固定流程串起来反复复用。' : '让我按时替你做事：到点自动开一个新任务，把重复的活做完。'}</p>
              </div>
              {(!hasWorkflows || section.value === 'cron') && (
                <div class="mt-page-actions">
                  <button type="button" class="mt-btn primary lg" onClick={() => openDialog()}><Plus size={15} />新建</button>
                </div>
              )}
            </header>

            {hasWorkflows && (
              <div class="mt-auto-tabs" role="tablist" aria-label="自动化类型">
                <button
                  type="button"
                  role="tab"
                  aria-selected={section.value === 'cron'}
                  class={['mt-tab', section.value === 'cron' && 'active']}
                  onClick={() => { section.value = 'cron' }}
                >
                  <CalendarClock size={14} />定时任务
                  {sched.state.loaded && <em>{sched.state.jobs.length}</em>}
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={section.value === 'workflows'}
                  class={['mt-tab', section.value === 'workflows' && 'active']}
                  onClick={() => { section.value = 'workflows' }}
                >
                  <Workflow size={14} />工作流
                  {wfCount.value !== null && <em>{wfCount.value}</em>}
                </button>
              </div>
            )}

            {hasWorkflows && section.value === 'workflows' ? (
              <WorkflowsPanel onLoaded={n => { wfCount.value = n }} />
            ) : (
              <>
                {sched.state.jobs.length > 0 && (
                  <div class="mt-tabs" role="tablist">
                    {TABS.map(t => (
                      <button key={t.id} type="button" role="tab" aria-selected={tab.value === t.id} class={['mt-tab', tab.value === t.id && 'active']} onClick={() => { tab.value = t.id }}>
                        {t.label}<em>{counts.value[t.id]}</em>
                      </button>
                    ))}
                  </div>
                )}

                {!sched.state.loaded ? null : sched.state.jobs.length === 0 ? renderEmpty() : shown.value.length === 0 ? (
                  <div class="mt-empty wide"><span>这个分类下没有任务。</span></div>
                ) : (
                  <div class="mt-cards">{shown.value.map(renderCard)}</div>
                )}
              </>
            )}
          </div>
        </div>
        {dialog.open && renderDialog()}
      </section>
    )
  },
})

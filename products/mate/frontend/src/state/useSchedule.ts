// Scheduled tasks: the engine's scheduler behind a few small actions. Each run of a job opens a new
// conversation (a job made here is never tied to one), which then shows up in the sidebar like any task.
import { reactive } from 'vue'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import { normalizeJobs, type Job } from '../models/scheduleModel'

const state = reactive({
  jobs: [] as Job[],
  /** True once the first read has finished, so the page does not flash "nothing here" before it knows. */
  loaded: false,
})

const why = (e: unknown) => (e as Error)?.message || String(e)

async function load() {
  try {
    state.jobs = normalizeJobs(await wailsCall('ListScheduledJobs'))
  } catch (e) {
    notify.error(`读取定时任务失败：${why(e)}`)
  } finally {
    state.loaded = true
  }
}

/** Creates a job. Returns '' on success, otherwise the reason (the engine words schedule mistakes itself). */
async function create(title: string, spec: string, prompt: string): Promise<string> {
  try {
    const r = await wailsCall('CreateScheduledJob', title.trim(), spec.trim(), prompt.trim(), '')
    if (r?.success === false || r?.error) return String(r.error || '没能创建')
  } catch (e) {
    return why(e)
  }
  await load()
  return ''
}

async function toggle(job: Job) {
  const next = !job.enabled
  try {
    const r = await wailsCall('ToggleScheduledJob', job.id, next)
    if (r?.success === false || r?.error) throw new Error(String(r.error || '没能修改'))
    notify.success(next ? `已启用「${job.title}」` : `已暂停「${job.title}」`)
  } catch (e) {
    notify.error(`没能${next ? '启用' : '暂停'}：${why(e)}`)
  }
  await load()
}

async function runNow(job: Job) {
  try {
    const r = await wailsCall('TriggerScheduledJobNow', job.id)
    if (r?.success === false || r?.error) throw new Error(String(r.error || '没能开始'))
    notify.success('已开始执行，结果会出现在左侧的任务列表里')
  } catch (e) {
    notify.error(`没能立即运行：${why(e)}`)
  }
  await load()
}

async function remove(job: Job) {
  const ok = await confirmDialog(`删除定时任务「${job.title}」？已经产生的任务不受影响。`, { title: '删除定时任务', okText: '删除', danger: true })
  if (!ok) return
  try {
    const r = await wailsCall('DeleteScheduledJob', job.id)
    if (r?.success === false) throw new Error('没能删除')
  } catch (e) {
    notify.error(`没能删除：${why(e)}`)
  }
  await load()
}

export function useSchedule() {
  return { state, load, create, toggle, runNow, remove }
}

// 自建程序: the programs the assistant wrote for you, whether each is running, and the three things a person can do
// with one (start, stop, check). A module singleton like the other state, so leaving the page and coming back shows the
// list at once and refreshes it behind. What each call says is worded in models/programsModel.ts.
import { reactive } from 'vue'
import { wailsCall, wailsCallWithTimeout } from '@agentgo/shared/wails'
import { confirmDialog } from '@agentgo/shared/ui/notify'
import {
  checkView, normalizePrograms, startConfirm, startOutcome, stopOutcome,
  type CheckView, type Outcome, type Program,
} from '../models/programsModel'

export type Result = { kind: 'start' | 'stop'; outcome: Outcome } | { kind: 'check'; view: CheckView | Outcome }

const state = reactive({
  list: [] as Program[],
  /** False when the feature is switched off in the engine: the programs are listed, but nothing can be started. */
  enabled: true,
  loaded: false,
  loading: false,
  /** Why the list could not be read at all; shown in place of the cards. */
  error: '',
  /** The call in flight ('' when none): 'start:<name>', 'stop:<name>' or 'check:<name>'. Calls run one at a time. */
  busy: '',
  /** What the last call on each program said; stays until the next call on it. */
  results: {} as Record<string, Result>,
})

const why = (e: unknown) => (e instanceof Error ? e.message : String(e))

async function load() {
  if (state.loading) return
  state.loading = true
  try {
    const res = (await wailsCall('ListProcessApps')) as unknown as Record<string, unknown>
    if (!res || res.success === false) throw new Error(String(res?.error || '没能读到自建程序的列表'))
    state.list = normalizePrograms(res.apps)
    state.enabled = res.enabled !== false
    state.error = ''
  } catch (e) {
    state.error = why(e)
  } finally {
    state.loading = false
    state.loaded = true
  }
}

async function run(key: string, name: string, call: () => Promise<Result>): Promise<void> {
  if (state.busy) return
  state.busy = key
  try {
    state.results[name] = await call()
  } catch (e) {
    state.results[name] = { kind: 'start', outcome: { tone: 'err', text: '这一步没成功。可以展开详情，把内容发给助理或维护人员。', detail: why(e) } }
  } finally {
    state.busy = ''
  }
  await load() // the state chip and the buttons follow what really happened
}

/** Asks first, showing the real command: starting runs code on this computer. Nothing happens if the person says no. */
async function start(p: Program, restart = false): Promise<void> {
  if (state.busy) return
  const c = startConfirm(p, restart)
  if (!(await confirmDialog(c.message, { title: c.title, okText: c.okText }))) return
  await run(`start:${p.name}`, p.name, async () => ({
    kind: 'start',
    // Starting waits for the program to answer, which can take a while; the backend's own limit is 90 s.
    outcome: startOutcome(await wailsCallWithTimeout('StartProcessApp', 100_000, p.name, restart)),
  }))
}

async function stop(p: Program): Promise<void> {
  await run(`stop:${p.name}`, p.name, async () => ({ kind: 'stop', outcome: stopOutcome(await wailsCall('StopProcessApp', p.name)) }))
}

async function check(p: Program): Promise<void> {
  await run(`check:${p.name}`, p.name, async () => ({ kind: 'check', view: checkView(await wailsCallWithTimeout('VerifyProcessApp', 70_000, p.name)) }))
}

export function usePrograms() {
  return { state, load, start, stop, check }
}

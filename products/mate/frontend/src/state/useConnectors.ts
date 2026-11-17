// Connectors: what the engine has (the ones saved here and the ones running that came from elsewhere), and the calls that
// change it. A module singleton like the other state, so leaving the page and coming back shows the list at once and
// refreshes it behind. Calls that change something run one at a time: connecting is slow and the file is shared.
import { reactive } from 'vue'
import { wailsCall } from '@agentgo/shared/wails'
import type { MCPConnector, MCPConnectorList, MCPConnectorRequest, MCPTestResult } from '@agentgo/shared/ipc/types'
import { errorText } from '../models/connectorsModel'

const state = reactive({
  list: null as MCPConnectorList | null,
  loaded: false,
  loading: false,
  /** Why the list could not be read at all; shown in place of the cards. */
  error: '',
  /** The call in flight ('' when none): 'save:<name>', 'toggle:<name>', 'remove:<name>' or 'test'. */
  busy: '',
})

/** Takes what the engine returned, or throws when it is not a list (an older engine without these calls). */
function apply(next: MCPConnectorList) {
  if (!next || typeof next !== 'object' || !Array.isArray(next.connectors)) {
    throw new Error('没能读到连接器的状态，可能需要更新到新版本。')
  }
  state.list = { config_path: next.config_path ?? '', problem: next.problem ?? '', connectors: next.connectors }
}

async function load() {
  if (state.loading) return
  state.loading = true
  try {
    apply(await wailsCall('ListMCPConnectors'))
    state.error = ''
  } catch (e) {
    state.error = errorText(e)
  } finally {
    state.loading = false
    state.loaded = true
  }
}

/** After a failed call the engine may still have changed (a failed try is shown on the card), so look again, quietly. */
async function resync() {
  try {
    apply(await wailsCall('ListMCPConnectors'))
  } catch { /* the page keeps what it had */ }
}

/** Runs one call that returns the new list. Resolves to '' on success, or to the engine's reason when it failed. */
async function run(key: string, call: () => Promise<MCPConnectorList>): Promise<string> {
  if (state.busy) return '上一个操作还没有完成，请稍等。'
  state.busy = key
  try {
    apply(await call())
    return ''
  } catch (e) {
    void resync()
    return errorText(e)
  } finally {
    state.busy = ''
  }
}

const save = (req: MCPConnectorRequest) => run(`save:${req.name}`, () => wailsCall('SaveMCPConnector', req))
const setEnabled = (name: string, enabled: boolean) => run(`toggle:${name}`, () => wailsCall('SetMCPConnectorEnabled', name, enabled))
/** Switch a saved connector on or off; for one that is on but did not connect, this is the retry. */
const toggle = (c: MCPConnector) => setEnabled(c.name, !c.enabled)
const retry = (c: MCPConnector) => setEnabled(c.name, true)
const remove = (name: string) => run(`remove:${name}`, () => wailsCall('RemoveMCPConnector', name))

/** One trial connection; nothing is saved or mounted. A failure to even ask comes back as a failed trial. */
async function test(req: MCPConnectorRequest): Promise<MCPTestResult> {
  if (state.busy) return { ok: false, error: '上一个操作还没有完成，请稍等。', transport: '', tools: [] }
  state.busy = 'test'
  try {
    return await wailsCall('TestMCPConnector', req)
  } catch (e) {
    return { ok: false, error: errorText(e), transport: '', tools: [] }
  } finally {
    state.busy = ''
  }
}

export function useConnectors() {
  return { state, load, save, toggle, retry, remove, test }
}

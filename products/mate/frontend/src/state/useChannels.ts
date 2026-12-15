// Chat apps: what the engine knows (channels.yml, the platforms that can be set up, which ones are running), the calls
// that change it, and the WeChat scan. A module singleton like the other state, so leaving the page and coming back
// shows the list at once and refreshes it behind.
import { reactive } from 'vue'
import { wailsCall } from '@agentgo/shared/wails'
import { notify } from '@agentgo/shared/ui/notify'
import { loginActive } from '@agentgo/features/settings/imModel'
import type { IMChannel, IMLoginState, IMSaveRequest, IMStatus } from '@agentgo/shared/ipc/types'
import { errorText, toggleRequest } from '../models/channelsModel'

const POLL_MS = 1500

const state = reactive({
  status: null as IMStatus | null,
  loaded: false,
  loading: false,
  /** Why the list could not be read at all; shown in place of the cards. */
  error: '',
  /** The call in flight ('' when none): 'reload', 'save:<platform>', 'toggle:<platform>' or 'remove:<platform>'. */
  busy: '',
  login: { status: 'idle' } as IMLoginState,
})

/** Takes what the engine returned, or throws when it is not a status (an older engine without these calls). */
function apply(next: IMStatus) {
  if (!next || typeof next !== 'object' || !Array.isArray(next.platforms)) {
    throw new Error('没能读到聊天软件的状态，可能需要更新到新版本。')
  }
  state.status = { ...next, channels: Array.isArray(next.channels) ? next.channels : [] }
}

async function load() {
  if (state.loading) return
  state.loading = true
  try {
    apply(await wailsCall('GetIMStatus'))
    state.error = ''
  } catch (e) {
    state.error = errorText(e)
  } finally {
    state.loading = false
    state.loaded = true
  }
}

/** After a failed save the file may still have changed (saved, then the reconnect failed), so look again, quietly. */
async function resync() {
  try {
    apply(await wailsCall('GetIMStatus'))
  } catch { /* the page keeps what it had */ }
}

/** Runs one call that returns the new status. Resolves to '' on success, or to the words for what went wrong. */
async function run(key: string, call: () => Promise<IMStatus>): Promise<string> {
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

const save = (req: IMSaveRequest) => run(`save:${req.platform}`, () => wailsCall('SaveIMChannel', req))
const toggle = (c: IMChannel) => run(`toggle:${c.platform}`, () => wailsCall('SaveIMChannel', toggleRequest(c, !c.enabled)))
const remove = (platform: string) => run(`remove:${platform}`, () => wailsCall('RemoveIMChannel', platform))
const reload = () => run('reload', () => wailsCall('ReloadIM'))

// The WeChat scan: start it, then ask how it is going until it is over.
let timer = 0
let asking = false

function stopPolling() {
  window.clearInterval(timer)
  timer = 0
}

async function poll() {
  if (asking) return
  asking = true
  try {
    const next = await wailsCall('GetWeixinLoginState')
    state.login = next
    if (!loginActive(next)) {
      stopPolling()
      if (next.status === 'done') {
        notify.success('微信已连接')
        void load()
      }
    }
  } catch (e) {
    stopPolling()
    state.login = { status: 'error', message: errorText(e) }
  } finally {
    asking = false
  }
}

async function startLogin() {
  stopPolling()
  try {
    state.login = await wailsCall('StartWeixinLogin')
    timer = window.setInterval(() => { void poll() }, POLL_MS)
  } catch (e) {
    state.login = { status: 'error', message: errorText(e) }
  }
}

async function cancelLogin() {
  stopPolling()
  try {
    state.login = await wailsCall('CancelWeixinLogin')
  } catch {
    state.login = { status: 'idle' }
  }
}

/** The dialog closed: end a scan that is still waiting, and forget how the last one went. */
async function endLogin() {
  if (loginActive(state.login)) await cancelLogin()
  stopPolling()
  state.login = { status: 'idle' }
}

export function useChannels() {
  return { state, load, save, toggle, remove, reload, startLogin, cancelLogin, endLogin, stopPolling }
}

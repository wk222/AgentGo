import { ref } from 'vue'
import type { ProactiveSettings } from '../shared/ipc/types'
import { wailsCall } from '../shared/wails'

const unread = ref(0)
const watches = ref(0)
const enabled = ref(false)
const paused = ref(false)
const pausedManual = ref(false)
const pausedUntil = ref(0)
const maxStage = ref('inbox')
const prepareEnabled = ref(true)
const autonomousEnabled = ref(false)
const screenObserverEnabled = ref(false)
const imRelayEnabled = ref(false)
const trayResident = ref(false)
const observerRunning = ref(false)
const busy = ref(false)
const preferredTasksSection = ref<'inbox' | 'threads' | 'cron' | 'queue'>('inbox')

let inFlight: Promise<void> | null = null

/** 与 Go 侧 SetProactiveControl 的枚举一致（清单 enums 段对拍，见 ipc-enums.test）。 */
export type ProactiveControlAction = 'enable' | 'disable' | 'pause' | 'pause_tomorrow' | 'resume' | 'preset' | 'toggle_screen' | 'toggle_im' | 'toggle_tray'
export type ProactivePreset = '' | 'observe' | 'prepare' | 'autonomous'

/** 与 Go 侧 ActOnProactiveItem 的枚举一致（清单 enums 段对拍，见 ipc-enums.test）。 */
export type ProactiveItemAction = 'accept' | 'apply_prepare' | 'run_task' | 'run_workflow' | 'spawn_expert' | 'open_app' | 'promote_workflow' | 'promote_cron' | 'promote_app' | 'start_durable_task' | 'ignore' | 'discard_prepare' | 'reject' | 'mute' | 'undo_autonomous'

export function useProactive() {
  function applySettings(
    s: ProactiveSettings,
    extra?: { paused?: boolean; paused_until?: number; observer_running?: boolean },
  ) {
    enabled.value = Boolean(s.enabled)
    pausedManual.value = Boolean(s.paused)
    pausedUntil.value = Number(extra?.paused_until ?? s.paused_until ?? 0)
    const nowSec = Math.floor(Date.now() / 1000)
    paused.value = extra?.paused ?? Boolean(s.paused || (pausedUntil.value > 0 && pausedUntil.value > nowSec))
    maxStage.value = s.max_stage || 'inbox'
    prepareEnabled.value = Boolean(s.prepare_enabled)
    autonomousEnabled.value = Boolean(s.autonomous_enabled)
    screenObserverEnabled.value = Boolean(s.screen_observer_enabled)
    imRelayEnabled.value = Boolean(s.im_relay_enabled)
    trayResident.value = Boolean(s.tray_resident)
    if (extra?.observer_running !== undefined) {
      observerRunning.value = Boolean(extra.observer_running)
    }
  }

  async function refresh() {
    if (inFlight) return inFlight
    inFlight = (async () => {
      try {
        const res = await wailsCall('ListProactiveInbox', 50, false)
        if (res && typeof res === 'object') {
          unread.value = Number(res.unread || 0)
          watches.value = Number(res.active_watches || 0)
          enabled.value = Boolean(res.enabled)
          paused.value = Boolean(res.paused)
          pausedManual.value = Boolean(res.paused_manual)
          pausedUntil.value = Number(res.paused_until || 0)
          maxStage.value = String(res.max_stage || 'inbox')
          prepareEnabled.value = Boolean(res.prepare_enabled)
          autonomousEnabled.value = Boolean(res.autonomous_enabled)
          screenObserverEnabled.value = Boolean(res.screen_observer_enabled)
          imRelayEnabled.value = Boolean(res.im_relay_enabled)
          trayResident.value = Boolean(res.tray_resident)
          observerRunning.value = Boolean(res.observer_running)
        }
      } catch {
        // Silent in status bar if runtime not ready yet.
      } finally {
        inFlight = null
      }
    })()
    return inFlight
  }

  async function control(action: ProactiveControlAction, minutes = 0, preset: ProactivePreset = ''): Promise<boolean> {
    if (busy.value) return false
    busy.value = true
    try {
      const res = await wailsCall('SetProactiveControl', action, minutes, preset)
      if (!res || res.success === false) return false
      if (res.settings) {
        applySettings(res.settings, {
          paused: res.paused,
          paused_until: res.paused_until,
          observer_running: res.observer_running,
        })
      }
      return true
    } catch {
      return false
    } finally {
      busy.value = false
    }
  }

  function requestTasksTab(tab: 'inbox' | 'threads' | 'cron' | 'queue') {
    preferredTasksSection.value = tab
  }

  return {
    unread,
    watches,
    enabled,
    paused,
    pausedManual,
    pausedUntil,
    maxStage,
    prepareEnabled,
    autonomousEnabled,
    screenObserverEnabled,
    imRelayEnabled,
    trayResident,
    observerRunning,
    busy,
    preferredTasksSection,
    applySettings,
    refresh,
    control,
    requestTasksTab,
  }
}

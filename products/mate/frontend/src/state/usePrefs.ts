// The person's choices (see models/prefsModel.ts), saved in localStorage like the window's other preferences.
// A module singleton: the settings page writes them and the input box reads them.
import { reactive, watch } from 'vue'
import { DEFAULT_PREFS, normalizePrefs, type SendKey } from '../models/prefsModel'

const KEY = 'mate-prefs.v1'

function read() {
  try {
    return normalizePrefs(JSON.parse(localStorage.getItem(KEY) || 'null'))
  } catch {
    return { ...DEFAULT_PREFS }
  }
}

const prefs = reactive(read())

watch(prefs, () => {
  try { localStorage.setItem(KEY, JSON.stringify({ sendKey: prefs.sendKey })) } catch { /* a preference may be lost */ }
}, { deep: true })

export function usePrefs() {
  return {
    prefs,
    setSendKey: (key: SendKey) => { prefs.sendKey = key },
  }
}

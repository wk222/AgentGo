// Mate's own UI state: which page, which panels are open, theme, the scene tab. A module
// singleton (like the shared stores), persisted in localStorage so the window reopens as it was.
import { reactive, watch } from 'vue'
import { featureOn, product } from '../product'

export type Theme = 'light' | 'dark'
export type PanelTab = 'artifacts' | 'progress' | 'overview'
export type Page = 'main' | 'settings'

const THEME_KEY = 'mate-theme'
const UI_KEY = 'mate-ui.v1'

interface Saved { sidebar?: boolean; panel?: boolean; tab?: string; scene?: string }

function readSaved(): Saved {
  try {
    const raw = JSON.parse(localStorage.getItem(UI_KEY) || '{}')
    return raw && typeof raw === 'object' ? raw : {}
  } catch {
    return {}
  }
}

/** The right-panel tabs this product turns on (product.json "features"). */
export const panelTabs: PanelTab[] = (['artifacts', 'progress', 'overview'] as const).filter(t => featureOn(t))

const saved = readSaved()

/** The saved choice; until there is one, the system's. The class on <html> cannot be trusted at this point:
 *  AgentGo's layout store (pulled in by the shared chat components) sets it from its own saved theme as it loads. */
function initialTheme(): Theme {
  try {
    const choice = localStorage.getItem(THEME_KEY)
    if (choice === 'dark' || choice === 'light') return choice
  } catch { /* fall through to the system's */ }
  return typeof matchMedia === 'function' && matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

const ui = reactive({
  page: 'main' as Page,
  sidebarOpen: saved.sidebar !== false,
  panelOpen: saved.panel === true && panelTabs.length > 0,
  panelTab: (panelTabs.includes(saved.tab as PanelTab) ? saved.tab : panelTabs[0]) as PanelTab,
  scene: product.scenes.some(s => s.id === saved.scene) ? String(saved.scene) : product.defaults.scene,
  theme: initialTheme(),
  search: '',
  /** The task whose title is being edited in the sidebar ('' when none). */
  renamingId: '',
  /** False until the first load of tasks, model and folder has finished. Until then the screen would show
   *  defaults ("gpt-4o", "还没有任务") that are not the user's, so those spots stay empty. Not saved. */
  booted: false,
})

watch(
  () => [ui.sidebarOpen, ui.panelOpen, ui.panelTab, ui.scene],
  () => {
    try {
      localStorage.setItem(UI_KEY, JSON.stringify({ sidebar: ui.sidebarOpen, panel: ui.panelOpen, tab: ui.panelTab, scene: ui.scene }))
    } catch { /* a preference may be lost */ }
  },
)

/** Puts the current theme on <html>, where the stylesheets read it. */
function applyTheme() {
  document.documentElement.classList.toggle('dark', ui.theme === 'dark')
}

function setTheme(theme: Theme) {
  ui.theme = theme
  applyTheme()
  try { localStorage.setItem(THEME_KEY, theme) } catch { /* a preference may be lost */ }
}

export function useMate() {
  return {
    ui,
    setTheme,
    applyTheme,
    toggleTheme: () => setTheme(ui.theme === 'dark' ? 'light' : 'dark'),
    toggleSidebar: () => { ui.sidebarOpen = !ui.sidebarOpen },
    togglePanel: () => { if (panelTabs.length > 0) ui.panelOpen = !ui.panelOpen },
    /** Open the right panel, optionally on a given tab. */
    showPanel: (tab?: PanelTab) => {
      if (panelTabs.length === 0) return
      if (tab && panelTabs.includes(tab)) ui.panelTab = tab
      ui.panelOpen = true
    },
    /** Edit a task's title in the sidebar, opening the sidebar if it is folded away. */
    startRename: (id: string) => { ui.sidebarOpen = true; ui.renamingId = id },
    openSettings: () => { if (featureOn('settings')) ui.page = 'settings' },
    closeSettings: () => { ui.page = 'main' },
  }
}

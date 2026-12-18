// Mate's own UI state: which page, which panels are open, theme, the scene tab. A module
// singleton (like the shared stores), persisted in localStorage so the window reopens as it was.
import { reactive, watch } from 'vue'
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'
import { isSectionId, type SectionId } from '../models/settingsModel'
import { featureOn, product } from '../product'

export type Theme = 'light' | 'dark'
export type PanelTab = 'files' | 'browser' | 'terminal' | 'artifacts' | 'progress' | 'overview'
/** What fills the middle column. Settings is not a page: it opens over whichever page is showing. */
export type Page = 'main' | 'proactive' | 'schedule' | 'apps' | 'experts' | 'connectors' | 'extensions' | 'memory' | 'teamTasks' | 'teamOutputs'
/** Work Partner: one assistant for the person. Work Team: a management agent that hands work to a team. */
export type WorkMode = 'partner' | 'team'

const THEME_KEY = 'mate-theme'
const UI_KEY = 'mate-ui.v1'

interface Saved { sidebar?: boolean; panel?: boolean; tab?: string; scene?: string; previewWidth?: number; mode?: string }

function readSaved(): Saved {
  try {
    const raw = JSON.parse(localStorage.getItem(UI_KEY) || '{}')
    return raw && typeof raw === 'object' ? raw : {}
  } catch {
    return {}
  }
}

/** The right-panel tabs this product turns on (product.json "features"). */
export const panelTabs: PanelTab[] = (['files', 'browser', 'terminal', 'artifacts', 'progress', 'overview'] as const).filter(t => featureOn(t))

const saved = readSaved()

/** Below this width the sidebar floats over the page instead of sitting beside it (shell.css keeps the same number). */
const NARROW = '(max-width: 860px)'
const isNarrow = () => typeof matchMedia === 'function' && matchMedia(NARROW).matches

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
  workMode: (saved.mode === 'team' && featureOn('team') ? 'team' : 'partner') as WorkMode,
  activeApp: '',
  paletteOpen: false,
  paletteQuery: '',
  settingsOpen: false,
  /** The section settings shows (and reopens at). Not saved. */
  settingsSection: 'general' as SectionId,
  // No saved choice yet: open beside the page, but folded away where it would cover the page.
  sidebarOpen: saved.sidebar === undefined ? !isNarrow() : saved.sidebar !== false,
  panelOpen: saved.panel === true && panelTabs.length > 0,
  panelTab: (panelTabs.includes(saved.tab as PanelTab) ? saved.tab : panelTabs[0]) as PanelTab,
  /** The delivered file open in the panel's "产物" tab (null shows the file list). Belongs to the open task; not saved. */
  preview: null as null | ArtifactRecord,
  /** The workspace file open in the panel's "文件" tab (null shows the directory list). Not saved. */
  filePreview: null as null | ArtifactRecord,
  /** The preview column's width when the person dragged it (0 = the usual width), and whether it is expanded. */
  previewWidth: typeof saved.previewWidth === 'number' && saved.previewWidth > 0 ? saved.previewWidth : 0,
  previewWide: false,
  /** The browser tab fills the whole window (for a page that is too small to read in the column). Not saved. */
  browserMax: false,
  scene: product.scenes.some(s => s.id === saved.scene) ? String(saved.scene) : product.defaults.scene,
  theme: initialTheme(),
  search: '',
  /** The task whose title is being edited in the sidebar ('' when none). */
  renamingId: '',
  /** The expert picked on the experts page for the task about to start. It is bound to the task when the first
   *  message creates it (App.tsx), and dropped when the person goes anywhere else first. Not saved. */
  expert: null as null | { id: string; name: string; starters: string[]; agent?: string },
  /** The task an expert was just bound to, so its header can say so before the engine is asked again. */
  boundExpert: null as null | { sessionId: string; name: string },
  /** False until the first load of tasks, model and folder has finished. Until then the screen would show
   *  defaults ("gpt-4o", "还没有任务") that are not the user's, so those spots stay empty. Not saved. */
  booted: false,
})

watch(
  () => [ui.sidebarOpen, ui.panelOpen, ui.panelTab, ui.scene, ui.previewWidth, ui.workMode],
  () => {
    try {
      localStorage.setItem(UI_KEY, JSON.stringify({
        sidebar: ui.sidebarOpen, panel: ui.panelOpen, tab: ui.panelTab, scene: ui.scene, previewWidth: ui.previewWidth, mode: ui.workMode,
      }))
    } catch { /* a preference may be lost */ }
  },
)

/** Puts the current theme and the product's palette on <html>, where the stylesheets read them. */
function applyTheme() {
  const root = document.documentElement
  root.classList.toggle('dark', ui.theme === 'dark')
  root.dataset.palette = product.brand.palette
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
    /** Switch between Work Partner and Work Team. The right column is each mode's own, so it opens with the team and folds away with the partner. */
    setWorkMode: (mode: WorkMode) => {
      if (mode === 'team' && !featureOn('team')) return
      if (ui.workMode === mode) return
      ui.workMode = mode
      ui.page = 'main'
      ui.activeApp = ''
      ui.settingsOpen = false
      ui.panelOpen = mode === 'team'
    },
    togglePanel: () => { if (panelTabs.length > 0) ui.panelOpen = !ui.panelOpen },
    /** Open the right panel, optionally on a given tab. */
    showPanel: (tab?: PanelTab) => {
      if (panelTabs.length === 0) return
      if (tab && panelTabs.includes(tab)) ui.panelTab = tab
      ui.panelOpen = true
    },
    /** Show a delivered file in the panel's "产物" tab, opening the panel if it is folded away. */
    openPreview: (record: ArtifactRecord) => {
      if (!panelTabs.includes('artifacts')) return
      ui.preview = record
      ui.panelTab = 'artifacts'
      ui.panelOpen = true
    },
    /** Back from a file to the list of files. */
    closePreview: () => {
      ui.preview = null
      ui.previewWide = false
    },
    /** Edit a task's title in the sidebar, opening the sidebar if it is folded away. */
    startRename: (id: string) => { ui.sidebarOpen = true; ui.renamingId = id },
    /** Open settings, at `section` when it names one. Several buttons pass this straight to onClick, so anything
     *  that is not a section id (the click event) is ignored and settings opens where it was last. */
    openSettings: (section?: unknown) => {
      if (!featureOn('settings')) return
      if (isSectionId(section)) ui.settingsSection = section
      ui.settingsOpen = true
    },
    closeSettings: () => { ui.settingsOpen = false },
    /** Show a page in the middle column (and put settings away). A page this product turns off stays unreachable. */
    openPage: (page: Page) => {
      if (page !== 'main' && !featureOn(page === 'teamTasks' || page === 'teamOutputs' ? 'team' : page)) return
      ui.page = page
      if (page !== 'apps') ui.activeApp = ''
      ui.settingsOpen = false
      // Where the sidebar floats over the page, choosing something is how it gets out of the way.
      if (isNarrow()) ui.sidebarOpen = false
    },
    /** Open an Agent Application directly inside the micro-apps page. */
    openApp: (name: string) => {
      if (!featureOn('apps') || !name) return
      ui.activeApp = name
      ui.page = 'apps'
      ui.settingsOpen = false
      if (isNarrow()) ui.sidebarOpen = false
    },
    closeApp: () => {
      ui.activeApp = ''
    },
    openPalette: (initialQuery = '') => {
      ui.paletteQuery = initialQuery
      ui.paletteOpen = true
    },
    closePalette: () => {
      ui.paletteOpen = false
      ui.paletteQuery = ''
    },
  }
}

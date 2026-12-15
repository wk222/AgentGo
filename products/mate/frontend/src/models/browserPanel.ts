// Pure parts of the right panel's "浏览器" tab: which tool calls mean the agent is working in a browser, how often to
// look at the page, and what to show for each answer. The tab itself (components/BrowserTab.tsx) only draws this.

/** The browser tools that look at or act on a page. browser_close is not one: closing is the end of the work. */
export const isBrowserTool = (tool: unknown): boolean => /^browser_(open|snapshot|click|fill|press|scroll|back|screenshot|network|inspect)$/.test(String(tool || ''))

/** How many of a task's steps are browser work; the panel opens itself when this goes from none to some. */
export function browserStepCount(steps: ReadonlyArray<{ tool: string }>): number {
  return steps.filter(s => isBrowserTool(s.tool)).length
}

const WORKSPACE_TABS = new Set(['files', 'browser', 'terminal'])

/**
 * The right panel's tabs. On the home screen there is no task yet, so workspace tools (files,
 * browser, terminal — which belong to no task) are offered; the task's artifacts, progress and overview wait for a task.
 */
export function panelTabsFor<T extends string>(tabs: readonly T[], home: boolean): T[] {
  return home ? tabs.filter(t => WORKSPACE_TABS.has(t)) : [...tabs]
}

/** The tab to show: the one asked for when it is among the tabs, else the first. */
export function activePanelTab<T extends string>(tabs: readonly T[], wanted: T): T {
  return tabs.includes(wanted) ? wanted : tabs[0]
}

export interface Viewport { width: number; height: number }

const clampPx = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, Number.isFinite(v) ? Math.round(v) : lo))

/**
 * The size the browser should lay the page out at, so the picture fills the room the column has: as wide as the
 * picture is drawn (shown 1:1 and readable), and tall enough to reach the bottom of the column. A column narrower
 * than 480 is still given a 480-wide page, shrunk — so the page is made taller by the same factor to still fill it.
 */
export function viewportFor(boxWidth: number, boxHeight: number): Viewport {
  const width = clampPx(boxWidth, 480, 2400)
  const scale = Math.min(1, Math.max(0.1, boxWidth / width)) || 1
  return { width, height: clampPx((Number.isFinite(boxHeight) ? boxHeight : 0) / scale, 420, 1600) }
}

/** Whether the size moved enough to be worth re-laying the page out (dragging the edge gives many tiny changes). */
export function viewportMoved(prev: Viewport | null, next: Viewport): boolean {
  return !prev || Math.abs(prev.width - next.width) >= 24 || Math.abs(prev.height - next.height) >= 40
}

export interface FrameReply {
  success?: boolean
  error?: string
  available?: boolean
  running?: boolean
  url?: string
  title?: string
  key?: string
  unchanged?: boolean
  image?: string
}

export interface FrameState {
  /** What the tab shows. */
  kind: 'none' | 'closed' | 'loading' | 'live'
  url: string
  title: string
  /** The picture to draw (kept from the last answer while the page has not changed). */
  image: string
  /** Sent with the next request so an unchanged page costs almost nothing. */
  key: string
  /** Set when the last request failed; the old picture stays up. */
  problem: string
}

export const emptyFrame = (): FrameState => ({ kind: 'closed', url: '', title: '', image: '', key: '', problem: '' })

/** The state after an answer. A failed request keeps what was on screen and says why; it does not blank the page. */
export function applyFrame(prev: FrameState, reply: FrameReply | null | undefined): FrameState {
  if (!reply || reply.success === false) return { ...prev, problem: String(reply?.error || '读不到浏览器画面') }
  if (reply.available === false) return { ...emptyFrame(), kind: 'none' }
  if (!reply.running) return emptyFrame()
  if (reply.unchanged && prev.image) return { ...prev, url: reply.url ?? prev.url, title: reply.title ?? prev.title, problem: '' }
  if (!reply.image) return { ...prev, kind: prev.image ? 'live' : 'loading', url: reply.url || prev.url, title: reply.title || prev.title, problem: '' }
  return { kind: 'live', url: reply.url || '', title: reply.title || '', image: reply.image, key: reply.key || '', problem: '' }
}

/** Milliseconds until the next look: quick while the page is changing, slower once it has settled or nothing is open. */
export function nextDelay(state: FrameState, unchangedInARow: number): number {
  if (state.kind === 'none') return 10000
  if (state.kind === 'closed') return 3000
  if (unchangedInARow >= 5) return 2500
  return 1200
}

// ---- the person's input on the picture ----

const clamp01 = (v: number) => (Number.isFinite(v) ? Math.min(1, Math.max(0, v)) : 0)

/** Where on the picture a click landed, as fractions of its width and height (the page works out the pixels). */
export function pointOnPicture(clientX: number, clientY: number, rect: { left: number; top: number; width: number; height: number }) {
  if (rect.width <= 0 || rect.height <= 0) return { x: 0, y: 0 }
  return { x: clamp01((clientX - rect.left) / rect.width), y: clamp01((clientY - rect.top) / rect.height) }
}

const NAMED_KEYS = new Set(['Enter', 'Backspace', 'Delete', 'Tab', 'Escape', 'ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End', 'PageUp', 'PageDown'])
const EDIT_CHORDS = new Set(['a', 'c', 'x', 'z', 'y'])

/**
 * The key to send to the page for a key press, or null when it is not one: letters and symbols arrive as text (so
 * Chinese input and the keyboard layout just work), and Ctrl+V arrives as a paste.
 */
export function pageKey(e: { key: string; ctrlKey?: boolean; metaKey?: boolean; altKey?: boolean; shiftKey?: boolean; isComposing?: boolean }): string | null {
  if (e.isComposing || e.key === 'Process') return null
  if (e.ctrlKey || e.metaKey) {
    const k = e.key.toLowerCase()
    return EDIT_CHORDS.has(k) ? `Control+${k}` : null
  }
  if (e.altKey || !NAMED_KEYS.has(e.key)) return null
  return e.shiftKey && e.key === 'Tab' ? 'Shift+Tab' : e.key
}

/** A wheel turn in pixels, whatever unit the browser reported it in. */
export function wheelPixels(deltaY: number, deltaMode = 0): number {
  const px = deltaMode === 1 ? deltaY * 16 : deltaMode === 2 ? deltaY * 600 : deltaY
  return Math.round(Math.min(2000, Math.max(-2000, Number.isFinite(px) ? px : 0)))
}

/** What to call the page: its title, else its address. */
export function pageName(state: Pick<FrameState, 'title' | 'url'>): string {
  return state.title.trim() || state.url.trim() || '空白页'
}

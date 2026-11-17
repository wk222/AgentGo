// The person's own choices about how the window behaves, kept apart from the product's (product.json). Pure: what a
// saved value means and which key press does what, so both can be tested without a browser.

/** How a message is sent from the input box: Enter, or Ctrl+Enter (Enter then makes a new line, which suits long text). */
export type SendKey = 'enter' | 'ctrl-enter'

export interface Prefs { sendKey: SendKey }

export const DEFAULT_PREFS: Prefs = { sendKey: 'enter' }

/** What was saved (anything: the file may be old, edited or empty) as a complete, valid set of choices. */
export function normalizePrefs(raw: unknown): Prefs {
  const o = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {}
  return { sendKey: o.sendKey === 'ctrl-enter' ? 'ctrl-enter' : DEFAULT_PREFS.sendKey }
}

/** The parts of a keyboard event this module looks at (a plain object in tests). */
export interface KeyPress {
  key: string
  shiftKey: boolean
  ctrlKey: boolean
  metaKey: boolean
  altKey: boolean
  isComposing?: boolean
  keyCode?: number
}

/** Whether this key press sends the message. Enter that only confirms an input-method candidate never does. */
export function sendsMessage(e: KeyPress, mode: SendKey): boolean {
  if (e.isComposing || e.keyCode === 229) return false
  if (e.key !== 'Enter' || e.altKey || e.shiftKey) return false
  const withCtrl = e.ctrlKey || e.metaKey
  return mode === 'ctrl-enter' ? withCtrl : !withCtrl
}

/** The reminder shown in the input box. */
export function sendHint(mode: SendKey): string {
  return mode === 'ctrl-enter' ? 'Ctrl+Enter 发送，Enter 换行' : 'Enter 发送，Shift+Enter 换行'
}

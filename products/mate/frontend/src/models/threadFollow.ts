// Whether the conversation view keeps itself pinned to the newest content.
//
// Streaming and growing cards are followed by the ResizeObserver, but only while the reader is "following"
// (near the bottom). A whole reply can also land in one piece without streaming (a hand-off finished in the
// background, the manager's report after a task graph ends): it is taller than the follow distance, and any
// scroll event the page itself caused before it (clicking an approval card) can have cleared "following".
// Such a reply is brought into view unless the reader deliberately scrolled up.

/** Closer than this to the bottom counts as "following along": new content keeps the view pinned. */
export const FOLLOW_PX = 120

export interface ThreadEl {
  scrollHeight: number
  scrollTop: number
  clientHeight: number
  scrollTo(options: { top: number; behavior?: 'auto' | 'smooth' }): void
}

export function createThreadFollow(
  getEl: () => ThreadEl | null | undefined,
  nextFrame: (run: () => void) => void,
  onChange: (following: boolean) => void,
) {
  let following = true
  let heldUp = false

  const set = (value: boolean) => {
    if (value === following) return
    following = value
    onChange(value)
  }
  const nearBottom = () => {
    const el = getEl()
    return !el || el.scrollHeight - el.scrollTop - el.clientHeight < FOLLOW_PX
  }
  const toBottom = (smooth = false) => {
    const el = getEl()
    if (el) el.scrollTo({ top: el.scrollHeight, behavior: smooth ? 'smooth' : 'auto' })
  }

  return {
    get following() { return following },
    toBottom,
    /** The view scrolled: following iff near the bottom; reaching the bottom ends a deliberate hold. */
    onScroll() {
      const near = nearBottom()
      if (near) heldUp = false
      set(near)
    },
    /** The reader scrolled up by hand (wheel, dragging the scrollbar): do not pull them back down. */
    holdUp() { heldUp = true },
    /** Opening a task, sending a message, "回到最新": always follow from here. */
    pin() {
      heldUp = false
      set(true)
    },
    /** The content got taller: follow it only while following. */
    onGrow() { if (following) toBottom() },
    /** A whole reply landed in one piece: follow it on the next frame unless the reader is holding up. */
    landed() {
      if (heldUp) return
      set(true)
      nextFrame(() => toBottom())
    },
  }
}

/** True when the transcript's newest message changed while no run is streaming into it. */
export function replyLanded(
  prev: { key: string; count: number } | undefined,
  next: { key: string; count: number },
  sending: boolean,
): boolean {
  if (sending || !prev || !next.key) return false
  return next.key !== prev.key && next.count > prev.count
}

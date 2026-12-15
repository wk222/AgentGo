// Right panel, "浏览器": the page the agent is working on, shown as a picture that refreshes about once a second.
// The person can work in it too: clicks, typing, paste and the wheel go to the page (SendBrowserInput), which is how
// they sign in to a system the agent then uses. The address bar (OpenBrowserPage) lets them open a page themselves and
// then ask the agent about it. Looking never starts a browser (GetBrowserFrame).
// It asks only while this tab is on screen and the window is visible.
import { computed, defineComponent, onBeforeUnmount, onMounted, ref } from 'vue'
import { ArrowRight, Globe, TriangleAlert } from 'lucide-vue-next'
import { wailsCall } from '@agentgo/shared/wails'
import { applyFrame, emptyFrame, nextDelay, pageKey, pageName, pointOnPicture, viewportFor, viewportMoved, wheelPixels, type FrameState, type Viewport } from '../models/browserPanel'

/** After the person did something the page is looked at often for a few seconds, so it answers quickly. */
const BOOST_MS = 4000
const BOOST_DELAY = 350

export default defineComponent({
  name: 'MateBrowserTab',
  setup() {
    const state = ref<FrameState>(emptyFrame())
    const asked = ref(false)
    const sink = ref<HTMLTextAreaElement>()
    let timer = 0
    let alive = true
    let unchanged = 0
    let boostUntil = 0

    const schedule = (ms: number) => {
      if (timer) window.clearTimeout(timer)
      if (alive) timer = window.setTimeout(look, ms)
    }
    const look = async () => {
      timer = 0
      if (!alive) return
      if (!document.hidden) {
        try {
          const before = state.value.key
          state.value = applyFrame(state.value, await wailsCall('GetBrowserFrame', before))
          unchanged = state.value.key === before ? unchanged + 1 : 0
        } catch (e) {
          state.value = applyFrame(state.value, { success: false, error: String((e as Error)?.message || e) })
        }
        asked.value = true
      }
      schedule(Date.now() < boostUntil ? BOOST_DELAY : nextDelay(state.value, unchanged))
    }
    const wake = () => {
      if (!document.hidden && alive && !timer) void look()
    }
    // The browser lays the page out as wide as this column draws it, so it is shown 1:1 and readable (a wider page
    // shrunk into the column is not). Sent when the column's size settles; the browser keeps the last size.
    const root = ref<HTMLElement>()
    let sentView: Viewport | null = null
    let viewTimer = 0
    let observer: ResizeObserver | undefined
    const sendViewport = async () => {
      viewTimer = 0
      const box = root.value?.clientWidth || 0
      if (!alive || box <= 0) return
      // Room for the picture: down to the bottom of the window, less the address bar, title and the note under it.
      const top = root.value?.getBoundingClientRect().top || 0
      const next = viewportFor(box, window.innerHeight - top - 190)
      if (!viewportMoved(sentView, next)) return
      sentView = next
      try {
        await wailsCall('SetBrowserViewport', next.width, next.height)
        boostUntil = Date.now() + BOOST_MS
        unchanged = 0
        schedule(150)
      } catch { /* the picture is still shown, just at the old size */ }
    }
    const sizeChanged = () => {
      if (viewTimer) window.clearTimeout(viewTimer)
      viewTimer = window.setTimeout(() => void sendViewport(), 300)
    }
    onMounted(() => {
      void look()
      document.addEventListener('visibilitychange', wake)
      window.addEventListener('resize', sizeChanged)
      if (typeof ResizeObserver === 'function' && root.value) {
        observer = new ResizeObserver(sizeChanged)
        observer.observe(root.value)
      } else {
        sizeChanged()
      }
    })
    onBeforeUnmount(() => {
      alive = false
      if (timer) window.clearTimeout(timer)
      if (viewTimer) window.clearTimeout(viewTimer)
      observer?.disconnect()
      document.removeEventListener('visibilitychange', wake)
      window.removeEventListener('resize', sizeChanged)
    })

    // What the person did goes to the page in order; the picture is refreshed soon after.
    const send = async (kind: string, x = 0, y = 0, deltaY = 0, text = '') => {
      try {
        const r = await wailsCall('SendBrowserInput', kind, x, y, deltaY, text)
        if (r?.success === false) state.value = { ...state.value, problem: String(r.error || '操作没有送到网页') }
        else if (state.value.problem) state.value = { ...state.value, problem: '' }
      } catch (e) {
        state.value = { ...state.value, problem: String((e as Error)?.message || e) }
      }
      boostUntil = Date.now() + BOOST_MS
      unchanged = 0
      schedule(120)
    }

    const focusSink = () => sink.value?.focus({ preventScroll: true })
    const onPicClick = (e: MouseEvent) => {
      const p = pointOnPicture(e.clientX, e.clientY, (e.currentTarget as HTMLElement).getBoundingClientRect())
      focusSink()
      void send('click', p.x, p.y)
    }

    // The wheel is sent in small batches: a turn of the wheel is many events.
    let wheelSum = 0
    let wheelAt: { x: number; y: number } = { x: 0.5, y: 0.5 }
    let wheelTimer = 0
    const onWheel = (e: WheelEvent) => {
      e.preventDefault()
      wheelAt = pointOnPicture(e.clientX, e.clientY, (e.currentTarget as HTMLElement).getBoundingClientRect())
      wheelSum += wheelPixels(e.deltaY, e.deltaMode)
      if (wheelTimer) return
      wheelTimer = window.setTimeout(() => {
        wheelTimer = 0
        const d = wheelSum
        wheelSum = 0
        if (d !== 0) void send('wheel', wheelAt.x, wheelAt.y, d)
      }, 90)
    }

    // Keys and text come through a hidden text box that holds the focus after a click. Control keys go as keys;
    // characters (and Chinese typed through an input method) arrive as text once they are final; paste is text.
    const onKeydown = (e: KeyboardEvent) => {
      const k = pageKey(e)
      if (k === null) return
      e.preventDefault()
      void send('key', 0, 0, 0, k)
    }
    const flushText = (el: HTMLTextAreaElement) => {
      const text = el.value
      el.value = ''
      if (text) void send('text', 0, 0, 0, text)
    }
    const onInput = (e: Event) => {
      if ((e as InputEvent).isComposing) return
      flushText(e.target as HTMLTextAreaElement)
    }
    const onCompositionEnd = (e: Event) => flushText(e.target as HTMLTextAreaElement)
    const onPaste = (e: ClipboardEvent) => {
      const text = e.clipboardData?.getData('text/plain') || ''
      e.preventDefault()
      if (text) void send('text', 0, 0, 0, text)
    }

    const name = computed(() => pageName(state.value))

    // The address bar: shows the page's address until the person types their own.
    const typed = ref<string | null>(null)
    const opening = ref(false)
    const address = computed(() => typed.value ?? state.value.url)
    const openTyped = async () => {
      const text = (typed.value ?? '').trim()
      if (!text || opening.value) return
      opening.value = true
      try {
        const r = await wailsCall('OpenBrowserPage', text)
        if (r?.success === false) state.value = { ...state.value, problem: String(r.error || '打不开这个网址') }
        else {
          typed.value = null
          if (state.value.problem) state.value = { ...state.value, problem: '' }
        }
      } catch (e) {
        state.value = { ...state.value, problem: String((e as Error)?.message || e) }
      }
      opening.value = false
      boostUntil = Date.now() + BOOST_MS
      unchanged = 0
      schedule(100)
    }
    const addressBar = () => (
      <form class="mt-browser-address" onSubmit={(e: Event) => { e.preventDefault(); void openTyped() }}>
        <input
          class="mt-browser-input" type="text" value={address.value} placeholder="输入网址，例如 oa.company.com 或 192.168.1.8:8080"
          aria-label="网址" spellcheck={false} autocomplete="off" disabled={opening.value}
          onInput={(e: Event) => { typed.value = (e.target as HTMLInputElement).value }}
          onFocus={(e: Event) => (e.target as HTMLInputElement).select()}
          onBlur={() => { if (!(typed.value ?? '').trim()) typed.value = null }}
        />
        <button class="mt-browser-go" type="submit" disabled={opening.value || !(typed.value ?? '').trim()} title="打开" aria-label="打开">
          <ArrowRight size={15} />
        </button>
      </form>
    )
    const warning = (text: string) => <p class="mt-browser-warn"><TriangleAlert size={13} />{text}</p>

    const view = () => {
      const s = state.value
      if (s.kind === 'none') {
        return (
          <div class="mt-empty">
            <Globe size={28} />
            <p>这个版本没有浏览器功能</p>
            <span>需要在电脑上装有 Chrome 或 Edge，或者在“设置 → 浏览器”里指定浏览器程序。</span>
          </div>
        )
      }
      if (s.kind === 'closed') {
        return (
          <div class="mt-browser">
            {addressBar()}
            {opening.value && <div class="mt-browser-wait">正在打开…</div>}
            {s.problem && warning(s.problem)}
            <div class="mt-empty">
              <Globe size={28} />
              <p>{asked.value ? '还没有打开网页' : '正在读取…'}</p>
              <span>在上面输入网址自己打开，再让 AI 看着这页帮你办事；也可以让 AI 去网页上办事，它操作的页面会显示在这里。你随时可以自己点击和输入。</span>
            </div>
          </div>
        )
      }
      return (
        <div class="mt-browser">
          {addressBar()}
          <div class="mt-browser-bar" title={s.url}>
            <Globe size={14} />
            <span class="mt-browser-title">{name.value}</span>
          </div>
          {s.image
            ? (
              <div class="mt-browser-stage">
                <img
                  class="mt-browser-shot" src={s.image} alt={`网页画面：${name.value}`} draggable={false}
                  onClick={onPicClick} onWheel={onWheel} onContextmenu={(e: Event) => e.preventDefault()}
                />
                <textarea
                  ref={sink} class="mt-browser-sink" aria-label="向网页输入文字" spellcheck={false} autocomplete="off"
                  onKeydown={onKeydown} onInput={onInput} onCompositionend={onCompositionEnd} onPaste={onPaste}
                />
              </div>
            )
            : <div class="mt-browser-wait">页面正在加载…</div>}
          {s.problem && warning(s.problem)}
          <p class="mt-browser-note">在画面上点击后就可以输入文字、滚动，和平时用浏览器一样；需要登录时直接在这里登录，登录状态会保存下来。打开页面后，直接对 AI 说“看一下当前这个网页”就行。</p>
        </div>
      )
    }

    // The wrapper is what is measured: it is as wide as the picture is drawn.
    return () => <div class="mt-browser-root" ref={root}>{view()}</div>
  },
})

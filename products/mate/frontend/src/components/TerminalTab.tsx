// Interactive Terminal tab for Mate's Context Dock: lazy-loaded @xterm/xterm,
// synced with the active Workspace directory and Mate's light/dark warm-paper theme.
import { defineComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { Eraser, Plus, X } from 'lucide-vue-next'
import { wailsCall, waitForWailsEvents } from '@agentgo/shared/wails'
import { useWorkspace } from '@agentgo/stores/useWorkspace'
import { useMate, type Theme } from '../state/useMate'

interface TermSession {
  id: string
  title: string
  term?: Terminal
  fitAddon?: FitAddon
  container?: HTMLDivElement
  exited?: boolean
}

function xtermTheme(mode: Theme) {
  if (mode === 'dark') {
    return {
      background: '#191714',
      foreground: '#eae5dc',
      cursor: '#df8666',
      selectionBackground: 'rgba(223, 134, 102, 0.28)',
      black: '#1c1a17',
      red: '#eb6f6f',
      green: '#4cc38a',
      yellow: '#e5a247',
      blue: '#7fa7dc',
      magenta: '#b896dc',
      cyan: '#6abcb4',
      white: '#eae5dc',
      brightBlack: '#857e73',
      brightWhite: '#f8f5ef',
    }
  }
  return {
    background: '#f7f4ed',
    foreground: '#2b2723',
    cursor: '#b85a3a',
    selectionBackground: 'rgba(184, 90, 58, 0.18)',
    black: '#2b2723',
    red: '#b93838',
    green: '#1f7a52',
    yellow: '#a15e0c',
    blue: '#2d5b9c',
    magenta: '#7a4ca3',
    cyan: '#1e6e68',
    white: '#f4f1ea',
    brightBlack: '#787066',
    brightWhite: '#ffffff',
  }
}

export default defineComponent({
  name: 'MateTerminalTab',
  props: {
    active: { type: Boolean, default: true },
  },
  setup(props) {
    const ws = useWorkspace()
    const mate = useMate()

    const tabs = ref<TermSession[]>([])
    const activeId = ref('')
    const hostRef = ref<HTMLDivElement | null>(null)
    const error = ref('')

    let resizeObserver: ResizeObserver | null = null
    let cleanupData: (() => void) | null = null
    let cleanupExit: (() => void) | null = null

    const fitActive = () => {
      if (!props.active) return
      const tab = tabs.value.find(t => t.id === activeId.value)
      if (!tab?.term || !tab.fitAddon || !tab.container) return
      try {
        tab.fitAddon.fit()
        const { cols, rows } = tab.term
        if (cols > 0 && rows > 0) void wailsCall('TerminalResize', tab.id, cols, rows)
      } catch { /* ignore layout mid-transition */ }
    }

    const mountTerm = (tab: TermSession) => {
      if (!tab.container || tab.term) return
      const term = new Terminal({
        cursorBlink: true,
        cursorStyle: 'bar',
        fontSize: 12.5,
        fontFamily: "'Cascadia Mono', 'JetBrains Mono', Consolas, monospace",
        lineHeight: 1.35,
        scrollback: 4000,
        theme: xtermTheme(mate.ui.theme),
      })
      const fitAddon = new FitAddon()
      term.loadAddon(fitAddon)
      term.open(tab.container)
      tab.term = term
      tab.fitAddon = fitAddon

      term.onData(data => {
        void wailsCall('TerminalWrite', tab.id, data)
      })

      void nextTick(() => fitActive())
    }

    const switchTab = (id: string) => {
      activeId.value = id
      void nextTick(() => {
        const tab = tabs.value.find(t => t.id === id)
        if (tab?.term) {
          tab.term.focus()
          fitActive()
        }
      })
    }

    const createTab = async () => {
      error.value = ''
      const termId = `mate-term-${Date.now()}-${Math.floor(Math.random() * 1000)}`
      try {
        const info = await wailsCall('TerminalCreate', termId, '', ws.info.value?.root || '', 100, 28)
        const id = info?.id || termId
        const title = info?.title ? info.title.split(/[\\/]/).pop() || `终端 ${tabs.value.length + 1}` : `终端 ${tabs.value.length + 1}`
        const tab: TermSession = { id, title, exited: false }
        tabs.value.push(tab)
        activeId.value = id
        void nextTick(() => {
          mountTerm(tab)
          tab.term?.focus()
        })
      } catch (e: any) {
        error.value = `无法启动终端：${e?.message || e}`
      }
    }

    const closeTab = async (id: string, e?: Event) => {
      e?.stopPropagation()
      try { await wailsCall('TerminalClose', id) } catch { /* best effort */ }
      const idx = tabs.value.findIndex(t => t.id === id)
      if (idx === -1) return
      tabs.value[idx].term?.dispose()
      tabs.value.splice(idx, 1)
      if (activeId.value === id) {
        if (tabs.value.length > 0) switchTab(tabs.value[Math.max(0, idx - 1)].id)
        else void createTab()
      }
    }

    const clearActive = () => {
      const tab = tabs.value.find(t => t.id === activeId.value)
      tab?.term?.clear()
      tab?.term?.focus()
    }

    watch(() => mate.ui.theme, theme => {
      const th = xtermTheme(theme)
      for (const tab of tabs.value) {
        if (tab.term) tab.term.options.theme = th
      }
    })

    watch(() => props.active, isOn => {
      if (isOn) void nextTick(() => fitActive())
    })

    onMounted(async () => {
      if (hostRef.value && typeof ResizeObserver !== 'undefined') {
        resizeObserver = new ResizeObserver(() => fitActive())
        resizeObserver.observe(hostRef.value)
      }

      const evts = await waitForWailsEvents(2500)
      if (evts?.On) {
        cleanupData = evts.On('terminal:data', (raw: any) => {
          const p = raw && typeof raw.data === 'object' && raw.data !== null ? raw.data : raw
          const termId = p?.term_id || p?.id
          const chunk = p?.data
          if (!termId || chunk == null) return
          tabs.value.find(t => t.id === termId)?.term?.write(chunk)
        })
        cleanupExit = evts.On('terminal:exit', (raw: any) => {
          const p = raw && typeof raw.data === 'object' && raw.data !== null ? raw.data : raw
          const termId = p?.term_id || p?.id
          const tab = tabs.value.find(t => t.id === termId)
          if (tab?.term) {
            tab.term.write(`\r\n\x1b[90m[进程已退出，状态码 ${p?.exit_code ?? 0}]\x1b[0m\r\n`)
            tab.exited = true
          }
        })
      }

      try {
        const list = await wailsCall('TerminalList')
        if (Array.isArray(list) && list.length > 0) {
          for (const item of list) {
            const title = item.title ? item.title.split(/[\\/]/).pop() || '终端' : '终端'
            tabs.value.push({ id: item.id, title, exited: false })
          }
          activeId.value = tabs.value[0].id
          void nextTick(() => {
            for (const tab of tabs.value) mountTerm(tab)
          })
          return
        }
      } catch { /* fall back to creating a tab */ }

      await createTab()
    })

    onBeforeUnmount(() => {
      resizeObserver?.disconnect()
      cleanupData?.()
      cleanupExit?.()
      for (const tab of tabs.value) tab.term?.dispose()
    })

    return () => (
      <div class="mt-term">
        <div class="mt-term-bar">
          <div class="mt-term-tabs" role="tablist" aria-label="终端会话">
            {tabs.value.map(t => (
              <button
                key={t.id}
                type="button"
                role="tab"
                aria-selected={activeId.value === t.id}
                class={['mt-term-tab', activeId.value === t.id && 'active']}
                onClick={() => switchTab(t.id)}
              >
                <span>{t.title}</span>
                <span
                  role="button"
                  tabindex={-1}
                  class="mt-term-x"
                  title="关闭终端"
                  aria-label="关闭终端"
                  onClick={(e: Event) => { void closeTab(t.id, e) }}
                >
                  <X size={11} />
                </span>
              </button>
            ))}
          </div>
          <div class="mt-term-tools">
            <button type="button" class="mt-icon-btn" title="清屏" aria-label="清屏" onClick={clearActive}>
              <Eraser size={14} />
            </button>
            <button type="button" class="mt-icon-btn" title="新建终端" aria-label="新建终端" onClick={() => { void createTab() }}>
              <Plus size={15} />
            </button>
          </div>
        </div>
        {error.value && <p class="mt-files-err" role="alert">{error.value}</p>}
        <div class="mt-term-stage" ref={hostRef}>
          {tabs.value.map(t => (
            <div
              key={t.id}
              v-show={activeId.value === t.id}
              class="mt-term-pane"
              ref={(el: any) => {
                if (el && t.container !== el) {
                  t.container = el
                  mountTerm(t)
                }
              }}
            />
          ))}
        </div>
      </div>
    )
  },
})

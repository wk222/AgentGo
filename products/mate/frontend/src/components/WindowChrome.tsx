// Slim frameless window chrome rendered only inside the Wails desktop shell.
// Provides a seamless drag strip matching var(--bg) and minimal Minimize / Maximize / Close buttons.
import { defineComponent } from 'vue'
import { Copy, Minus, Sparkles, Square, X } from 'lucide-vue-next'
import { wailsCallUrgent } from '@agentgo/shared/wails'

export default defineComponent({
  name: 'WindowChrome',
  props: {
    maximized: { type: Boolean, required: true },
    onToggleMaximize: { type: Function as unknown as () => () => void, required: true },
  },
  setup(props) {
    const onDblclick = (e: MouseEvent) => {
      if ((e.target as HTMLElement | null)?.closest('.mt-winbar-actions')) return
      props.onToggleMaximize()
    }

    return () => (
      <header class="mt-winbar" aria-label="窗口控制" onDblclick={onDblclick}>
        <div class="mt-winbar-drag" aria-hidden="true" />
        <div class="mt-winbar-actions">
          <button
            type="button"
            class="mt-win-btn"
            title="快速胶囊 (Alt+Space)"
            aria-label="快速胶囊"
            onClick={() => { void wailsCallUrgent('ToggleSpotlightWindow', 3000) }}
          >
            <Sparkles size={13} strokeWidth={1.8} />
          </button>
          <button
            type="button"
            class="mt-win-btn"
            title="最小化"
            aria-label="最小化"
            onClick={() => { void wailsCallUrgent('WindowMinimize', 3000) }}
          >
            <Minus size={14} strokeWidth={1.8} />
          </button>
          <button
            type="button"
            class="mt-win-btn"
            title={props.maximized ? '还原' : '最大化'}
            aria-label={props.maximized ? '还原' : '最大化'}
            onClick={() => props.onToggleMaximize()}
          >
            {props.maximized ? <Copy size={12} strokeWidth={1.8} /> : <Square size={12} strokeWidth={1.8} />}
          </button>
          <button
            type="button"
            class="mt-win-btn close"
            title="关闭"
            aria-label="关闭"
            onClick={() => { void wailsCallUrgent('WindowClose', 3000) }}
          >
            <X size={14} strokeWidth={1.8} />
          </button>
        </div>
      </header>
    )
  },
})

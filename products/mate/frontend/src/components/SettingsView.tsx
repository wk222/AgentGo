// Settings, as a dialog over whichever page is showing. For now the body is AgentGo's own settings page
// (models, connections, memory ...), loaded on demand so it stays out of the first paint; a trimmed,
// office-friendly version is a later step.
import { defineAsyncComponent, defineComponent, onBeforeUnmount, onMounted } from 'vue'
import { LoaderCircle, X } from 'lucide-vue-next'
import { useLlmSettings } from '@agentgo/stores/useLlmSettings'
import { useSessionMode } from '@agentgo/stores/useSessionMode'
import { product } from '../product'
import { useMate } from '../state/useMate'
import { useMateChat } from '../state/mateChat'

const Loading = () => (
  <div class="mt-modal-loading"><LoaderCircle class="mt-spin" size={18} />正在打开设置…</div>
)

const SettingsPanel = defineAsyncComponent({
  loader: () => import('@agentgo/features/settings/SettingsPanel').then(m => m.SettingsPanel),
  loadingComponent: Loading,
  delay: 0,
})

export default defineComponent({
  name: 'MateSettings',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const mode = useSessionMode()
    const llm = useLlmSettings()

    // Escape closes it, unless something on top of it (a menu, a confirm box) already used the key.
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) mate.closeSettings()
    }
    onMounted(() => document.addEventListener('keydown', onKey))
    onBeforeUnmount(() => document.removeEventListener('keydown', onKey))

    return () => (
      <div
        class="mt-modal-backdrop"
        onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget) mate.closeSettings() }}
      >
        <div class="mt-modal mt-settings" role="dialog" aria-modal="true" aria-label="设置">
          <button type="button" class="mt-modal-close" title="关闭 (Esc)" aria-label="关闭设置" onClick={mate.closeSettings}>
            <X size={17} />
          </button>
          <SettingsPanel
            theme={mate.ui.theme}
            onToggleTheme={mate.toggleTheme}
            modeProfile={mode.profile.value}
            executionCanvas={mode.canvas.value}
            onModeChange={(p: string, c: string) => { void mode.change(chat.sessionId.value, p, c) }}
            onSaved={llm.load}
            onClose={mate.closeSettings}
            brandName={product.productName}
            brandTagline={product.tagline}
            brandMark={product.brand.mark}
          />
        </div>
      </div>
    )
  },
})

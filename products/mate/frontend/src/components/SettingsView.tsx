// Settings. For now this is AgentGo's own settings page (models, connections, memory ...), loaded on
// demand so it stays out of the first paint; a trimmed, office-friendly version is a later step.
import { defineAsyncComponent, defineComponent } from 'vue'
import { useLlmSettings } from '@agentgo/stores/useLlmSettings'
import { useSessionMode } from '@agentgo/stores/useSessionMode'
import { product } from '../product'
import { useMate } from '../state/useMate'
import { useMateChat } from '../state/mateChat'

const SettingsPanel = defineAsyncComponent(() => import('@agentgo/features/settings/SettingsPanel').then(m => m.SettingsPanel))

export default defineComponent({
  name: 'MateSettings',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const mode = useSessionMode()
    const llm = useLlmSettings()

    return () => (
      <div class="mt-settings">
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
    )
  },
})

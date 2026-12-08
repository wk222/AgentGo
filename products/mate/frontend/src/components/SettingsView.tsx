// Settings, as a dialog over whichever page is showing: a list of sections on the left, the chosen one on the right.
// Each section is its own component under settings/. The dialog itself loads on first use (SettingsLazy.tsx).
import { computed, defineComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Activity, BellRing, Brain, Cpu, Globe, Info, ShieldCheck, SlidersHorizontal, UserRound, X } from 'lucide-vue-next'
import { hasPrivateAccountCards } from '@agentgo/features/settings/privateExtensions'
import { resolveSection, visibleSections, type SectionId } from '../models/settingsModel'
import { useMate } from '../state/useMate'
import '../theme/settings.css'
import AboutSection from './settings/AboutSection'
import AccountSection from './settings/AccountSection'
import BrowserSection from './settings/BrowserSection'
import GeneralSection from './settings/GeneralSection'
import MemorySection from './settings/MemorySection'
import ModelSection from './settings/ModelSection'
import ProactiveSection from './settings/ProactiveSection'
import SecuritySection from './settings/SecuritySection'
import UsageSection from './settings/UsageSection'

const ICONS = {
  general: SlidersHorizontal, account: UserRound, model: Cpu, memory: Brain, proactive: BellRing, security: ShieldCheck, browser: Globe, usage: Activity, about: Info,
} as const

export default defineComponent({
  name: 'MateSettings',
  setup() {
    const mate = useMate()
    const { ui } = mate
    // The account cards are local extensions: without any there is no 账号 section.
    const hasAccount = hasPrivateAccountCards
    const sections = visibleSections(hasAccount)
    const current = computed(() => resolveSection(ui.settingsSection, hasAccount))
    const def = computed(() => sections.find(s => s.id === current.value) ?? sections[0])
    const go = (id: SectionId) => { ui.settingsSection = id }
    const body = ref<HTMLElement>()

    // Escape closes it, unless something on top of it (a menu, a confirm box) already used the key.
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) mate.closeSettings()
    }
    onMounted(() => document.addEventListener('keydown', onKey))
    onBeforeUnmount(() => document.removeEventListener('keydown', onKey))

    watch(current, () => { void nextTick(() => { if (body.value) body.value.scrollTop = 0 }) })

    // Up and down move through the sections, like the list they look like.
    const onNavKey = (e: KeyboardEvent) => {
      if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
      e.preventDefault()
      const at = sections.findIndex(s => s.id === current.value)
      const next = sections[(at + (e.key === 'ArrowDown' ? 1 : sections.length - 1)) % sections.length]
      go(next.id)
      void nextTick(() => document.querySelector<HTMLElement>('.mt-set-item.active')?.focus())
    }

    const page = () => {
      switch (current.value) {
        case 'account': return <AccountSection go={go} />
        case 'model': return <ModelSection go={go} />
        case 'memory': return <MemorySection />
        case 'proactive': return <ProactiveSection />
        case 'security': return <SecuritySection />
        case 'browser': return <BrowserSection />
        case 'usage': return <UsageSection />
        case 'about': return <AboutSection go={go} />
        default: return <GeneralSection />
      }
    }

    return () => (
      <div
        class="mt-modal-backdrop"
        onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget) mate.closeSettings() }}
      >
        <div class="mt-modal mt-settings" role="dialog" aria-modal="true" aria-label="设置">
          <nav class="mt-set-nav" aria-label="设置分区" onKeydown={onNavKey}>
            <h2>设置</h2>
            {sections.map(s => {
              const Icon = ICONS[s.id]
              const on = s.id === current.value
              return (
                <button key={s.id} type="button" class={['mt-set-item', on && 'active']} aria-current={on ? 'page' : undefined} tabindex={on ? 0 : -1} onClick={() => go(s.id)}>
                  <Icon size={16} />{s.label}
                </button>
              )
            })}
          </nav>
          <div class="mt-set-main">
            <button type="button" class="mt-modal-close" title="关闭 (Esc)" aria-label="关闭设置" onClick={mate.closeSettings}>
              <X size={17} />
            </button>
            <header class="mt-set-head">
              <h2>{def.value.title}</h2>
              <p>{def.value.hint}</p>
            </header>
            <div class="mt-set-body" ref={body}>{page()}</div>
          </div>
        </div>
      </div>
    )
  },
})

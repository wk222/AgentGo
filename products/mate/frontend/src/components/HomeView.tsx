// The home screen: a greeting, the scene chips, the big input with its folder / permission row, and a few
// starter tasks underneath. A starter does not send anything: it fills the input (and says what the task
// needs) so the person can adjust the wording and add their file first.
import { computed, defineComponent } from 'vue'
import { ArrowUpRight, BellRing, FolderOpen, Globe, PanelLeft, SquareTerminal } from 'lucide-vue-next'
import { useProactive } from '@agentgo/stores/useProactive'
import { panelTabsFor } from '../models/browserPanel'
import { featureOn, product, sceneById } from '../product'
import { useComposer } from '../state/useComposer'
import { panelTabs, useMate, type PanelTab } from '../state/useMate'
import BrandMark from './BrandMark'
import Composer from './Composer'

const HOME_DOCK_TABS: Array<{ id: PanelTab; label: string; Icon: typeof FolderOpen }> = [
  { id: 'files', label: '文件', Icon: FolderOpen },
  { id: 'browser', label: '浏览器', Icon: Globe },
  { id: 'terminal', label: '终端', Icon: SquareTerminal },
]

export default defineComponent({
  name: 'MateHome',
  setup() {
    const mate = useMate()
    const composer = useComposer()
    const proactive = useProactive()
    const scene = computed(() => sceneById(mate.ui.scene))

    // Under the input: the scene's starter tasks, or, once an expert is picked, that expert's own examples.
    const suggestions = computed(() => {
      const expert = mate.ui.expert
      if (expert && expert.starters.length > 0) {
        return expert.starters.map((text, i) => ({ id: `starter-${i}`, title: text, desc: text, run: () => composer.fillText(text) }))
      }
      return scene.value.cases.map(c => ({ id: c.id, title: c.title, desc: c.desc, run: () => composer.fillCase(c) }))
    })

    const homeDock = computed(() => {
      const allow = new Set(panelTabsFor(panelTabs, true))
      return HOME_DOCK_TABS.filter(t => allow.has(t.id))
    })

    const toggleDock = (tab: PanelTab) => {
      if (mate.ui.panelOpen && mate.ui.panelTab === tab) mate.togglePanel()
      else mate.showPanel(tab)
    }

    return () => (
      <section class="mt-home">
        <div class="mt-home-art" aria-hidden="true" />
        <div class="mt-home-scroll">
          <div class="mt-home-top">
            {!mate.ui.sidebarOpen && (
              <button type="button" class="mt-icon-btn" title="展开侧栏 (Ctrl+B)" aria-label="展开侧栏" onClick={mate.toggleSidebar}>
                <PanelLeft size={17} />
              </button>
            )}
            {homeDock.value.length > 0 && (
              <div class="mt-home-dock-btns" role="group" aria-label="右侧工具栏">
                {homeDock.value.map(({ id, label, Icon }) => {
                  const active = mate.ui.panelOpen && mate.ui.panelTab === id
                  return (
                    <button
                      key={id}
                      type="button"
                      class={['mt-home-dock-btn', active && 'on']}
                      title={`${label} (Ctrl+J)`}
                      aria-pressed={active}
                      onClick={() => toggleDock(id)}
                    >
                      <Icon size={14} />
                      <span>{label}</span>
                    </button>
                  )
                })}
              </div>
            )}
          </div>

          <div class="mt-home-inner">
            <header class="mt-home-head">
              <BrandMark size="lg" />
              <h1>{product.home.greeting}</h1>
              <p>{product.tagline}</p>
              {featureOn('proactive') && (proactive.unread.value > 0 || (proactive.enabled.value && proactive.paused.value)) && (
                <button type="button" class="mt-proactive-pill" onClick={() => mate.openPage('proactive')}>
                  <BellRing size={14} />
                  <span>
                    {proactive.unread.value > 0
                      ? `你有 ${proactive.unread.value} 条主动提醒待查看`
                      : '主动搭档已暂停，点此恢复或查看'}
                  </span>
                  <ArrowUpRight size={14} />
                </button>
              )}
            </header>

            <div class="mt-scenes" role="tablist" aria-label="场景">
              {product.scenes.map(s => (
                <button
                  key={s.id}
                  type="button"
                  role="tab"
                  title={s.subtitle}
                  aria-selected={mate.ui.scene === s.id}
                  class={['mt-scene', mate.ui.scene === s.id && 'active']}
                  onClick={() => { mate.ui.scene = s.id }}
                >
                  {s.label}
                </button>
              ))}
            </div>

            <Composer variant="home" />

            <div class="mt-suggest" role="tabpanel" aria-label="可以这样开始">
              {suggestions.value.map(s => (
                <button key={s.id} type="button" class="mt-suggest-item" title={s.desc} onClick={s.run}>
                  <span>{s.title}</span>
                  <ArrowUpRight size={14} />
                </button>
              ))}
            </div>
          </div>

          <footer class="mt-fineprint home">{product.home.disclaimer}</footer>
        </div>
      </section>
    )
  },
})

// The home screen: a greeting, the scene chips, the big input with its folder / permission row, and a few
// starter tasks underneath. A starter does not send anything: it fills the input (and says what the task
// needs) so the person can adjust the wording and add their file first.
import { computed, defineComponent } from 'vue'
import { ArrowUpRight, PanelLeft, PanelRight, PanelRightClose } from 'lucide-vue-next'
import { panelTabsFor } from '../models/browserPanel'
import { product, sceneById } from '../product'
import { useComposer } from '../state/useComposer'
import { panelTabs, useMate } from '../state/useMate'
import Composer from './Composer'

export default defineComponent({
  name: 'MateHome',
  setup() {
    const mate = useMate()
    const composer = useComposer()
    const scene = computed(() => sceneById(mate.ui.scene))

    // Under the input: the scene's starter tasks, or, once an expert is picked, that expert's own examples.
    const suggestions = computed(() => {
      const expert = mate.ui.expert
      if (expert && expert.starters.length > 0) {
        return expert.starters.map((text, i) => ({ id: `starter-${i}`, title: text, desc: text, run: () => composer.fillText(text) }))
      }
      return scene.value.cases.map(c => ({ id: c.id, title: c.title, desc: c.desc, run: () => composer.fillCase(c) }))
    })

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
            {panelTabsFor(panelTabs, true).length > 0 && (
              <button
                type="button"
                class={['mt-icon-btn', 'mt-home-panel-btn', mate.ui.panelOpen && 'on']}
                title="网页浏览器 (Ctrl+J)"
                aria-label="网页浏览器"
                aria-pressed={mate.ui.panelOpen}
                onClick={() => (mate.ui.panelOpen ? mate.togglePanel() : mate.showPanel('browser'))}
              >
                {mate.ui.panelOpen ? <PanelRightClose size={17} /> : <PanelRight size={17} />}
              </button>
            )}
          </div>

          <div class="mt-home-inner">
            <header class="mt-home-head">
              <span class="mt-mark lg">{product.brand.mark}</span>
              <h1>{product.home.greeting}</h1>
              <p>{product.tagline}</p>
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

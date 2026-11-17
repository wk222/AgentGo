// The home screen: a greeting, the big input, and scene tabs with starter cases underneath. A case
// card does not send anything: it fills the input (and says what the task needs) so the person
// can adjust the wording and add their file first.
import { computed, defineComponent } from 'vue'
import { PanelLeft } from 'lucide-vue-next'
import { caseIcon } from '../icons'
import { product, sceneById } from '../product'
import { useComposer } from '../state/useComposer'
import { useMate } from '../state/useMate'
import Composer from './Composer'

const NEEDS = { file: '需要文件', folder: '需要文件夹' } as const

export default defineComponent({
  name: 'MateHome',
  setup() {
    const mate = useMate()
    const composer = useComposer()
    const scene = computed(() => sceneById(mate.ui.scene))

    return () => (
      <section class="mt-home">
        <div class="mt-home-top">
          {!mate.ui.sidebarOpen && (
            <button type="button" class="mt-icon-btn" title="展开侧栏 (Ctrl+B)" aria-label="展开侧栏" onClick={mate.toggleSidebar}>
              <PanelLeft size={17} />
            </button>
          )}
        </div>

        <div class="mt-home-inner">
          <header class="mt-home-head">
            <span class="mt-mark lg">{product.brand.mark}</span>
            <h1>{product.home.greeting}</h1>
            <p>{product.tagline}</p>
          </header>

          <Composer variant="home" />

          <div class="mt-scenes" role="tablist" aria-label="场景">
            {product.scenes.map(s => (
              <button
                key={s.id}
                type="button"
                role="tab"
                aria-selected={mate.ui.scene === s.id}
                class={['mt-scene', mate.ui.scene === s.id && 'active']}
                onClick={() => { mate.ui.scene = s.id }}
              >
                {s.label}
              </button>
            ))}
          </div>

          <p class="mt-scene-intro">
            <strong>{scene.value.title}</strong>
            <span>{scene.value.subtitle}</span>
          </p>

          <div class="mt-cases" role="tabpanel">
            {scene.value.cases.map(c => {
              const Icon = caseIcon(c.icon)
              return (
                <button key={c.id} type="button" class="mt-case" onClick={() => composer.fillCase(c)}>
                  <span class="mt-case-icon"><Icon size={18} /></span>
                  <span class="mt-case-body">
                    <span class="mt-case-head">
                      <span class="mt-case-title">{c.title}</span>
                      {c.needs && <span class="mt-case-need">{NEEDS[c.needs]}</span>}
                    </span>
                    <span class="mt-case-desc">{c.desc}</span>
                  </span>
                </button>
              )
            })}
          </div>
        </div>

        <footer class="mt-fineprint home">{product.home.disclaimer}</footer>
      </section>
    )
  },
})

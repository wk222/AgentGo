// The home screen of Work Team: the input is a conversation with the management agent. Whatever is sent
// here starts a task that runs as it (App.tsx binds the pick on the task's first message).
import { defineComponent, onMounted, watch } from 'vue'
import { ArrowUpRight, Crown, PanelLeft, PanelRight, PanelRightClose } from 'lucide-vue-next'
import { useComposer } from '../state/useComposer'
import { useMate } from '../state/useMate'
import { MANAGER_STARTERS, useTeam } from '../state/useTeam'
import Composer from './Composer'

export default defineComponent({
  name: 'MateTeamHome',
  setup() {
    const mate = useMate()
    const team = useTeam()
    const composer = useComposer()
    const { ui } = mate

    // The new task runs as the management agent; the style is in its name, so a change of style renames the pick.
    const pick = () => { ui.expert = team.managerPick() }
    onMounted(() => { void team.load(); pick() })
    watch(() => team.style.value.name, pick)

    return () => (
      <section class="mt-home mt-team-home">
        <div class="mt-home-art" aria-hidden="true" />
        <div class="mt-home-scroll">
          <div class="mt-home-top">
            {!ui.sidebarOpen && (
              <button type="button" class="mt-icon-btn" title="展开侧栏 (Ctrl+B)" aria-label="展开侧栏" onClick={mate.toggleSidebar}>
                <PanelLeft size={17} />
              </button>
            )}
            <div class="mt-home-dock-btns">
              <button
                type="button"
                class={['mt-home-dock-btn', ui.panelOpen && 'on']}
                title="AGENT MATRIX (Ctrl+J)"
                aria-pressed={ui.panelOpen}
                onClick={mate.togglePanel}
              >
                {ui.panelOpen ? <PanelRightClose size={14} /> : <PanelRight size={14} />}
                <span>AGENT MATRIX</span>
              </button>
            </div>
          </div>

          <div class="mt-home-inner">
            <header class="mt-home-head">
              <span class="mt-avatar manager lg" aria-hidden="true"><Crown size={22} /></span>
              <h1>把任务交给团队</h1>
              <p>团队助理会拆解任务，分给 {team.members.value.length} 位成员，再汇总并核对 · 风格：{team.style.value.name}</p>
            </header>

            <Composer variant="home" />

            <div class="mt-suggest" role="tabpanel" aria-label="可以这样开始">
              {MANAGER_STARTERS.map((text, i) => (
                <button key={i} type="button" class="mt-suggest-item" title={text} onClick={() => composer.fillText(text)}>
                  <span>{text}</span>
                  <ArrowUpRight size={14} />
                </button>
              ))}
            </div>
          </div>
        </div>
      </section>
    )
  },
})

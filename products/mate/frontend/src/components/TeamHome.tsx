// The home screen of Work Team for an agent that has no conversation yet: the input starts its one conversation
// (App.tsx binds the pick on the first message). It is the management agent's by default, or a member's.
import { computed, defineComponent, onMounted, watch } from 'vue'
import { ArrowUpRight, Crown, PanelLeft, PanelRight, PanelRightClose } from 'lucide-vue-next'
import { MANAGER_KEY, initialOf, memberBlurb, tintOf } from '../models/teamModel'
import { useComposer } from '../state/useComposer'
import { useMate } from '../state/useMate'
import { useTeam } from '../state/useTeam'
import Composer from './Composer'

export default defineComponent({
  name: 'MateTeamHome',
  setup() {
    const mate = useMate()
    const team = useTeam()
    const composer = useComposer()
    const { ui } = mate

    // The first message runs as the open agent; the management agent's style is in its name, so a change of style renames the pick.
    const pick = () => { ui.expert = team.pickFor(team.state.focus) }
    onMounted(() => { void team.load(); pick() })
    watch(() => [team.state.focus, team.style.value.name] as const, pick)

    const manager = computed(() => team.state.focus === MANAGER_KEY)

    return () => {
      const m = team.focused.value
      return (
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
                {manager.value || !m
                  ? <span class="mt-avatar manager lg" aria-hidden="true"><Crown size={22} /></span>
                  : <span class={['mt-avatar lg', `t${tintOf(m.id)}`]} aria-hidden="true">{initialOf(m.name)}</span>}
                <h1>{manager.value || !m ? '把任务交给团队' : `和${m.name}聊聊`}</h1>
                <p>
                  {manager.value || !m
                    ? `团队助理会拆解任务，分给 ${team.members.value.length} 位成员，再汇总并核对 · 风格：${team.style.value.name}`
                    : `${memberBlurb(m.role, m.system_prompt)} · 直接交给${m.name}做，不经过团队助理`}
                </p>
              </header>

              <Composer variant="home" />

              <div class="mt-suggest" role="tabpanel" aria-label="可以这样开始">
                {(ui.expert?.starters ?? []).map((text, i) => (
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
    }
  },
})

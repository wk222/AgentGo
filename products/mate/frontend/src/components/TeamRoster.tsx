// Work Team's part of the sidebar: new task, the management agent (pinned) and the team's members.
// Choosing an agent points the right-hand AGENT MATRIX panel at it; the conversation is always with the management agent.
import { computed, defineComponent, onMounted } from 'vue'
import { Crown, Plus, SquarePen } from 'lucide-vue-next'
import { memberBlurb, initialOf, memberWork, tintOf } from '../models/teamModel'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import { useTeam } from '../state/useTeam'
import { hasConversation } from '../models/transcript'

export default defineComponent({
  name: 'MateTeamRoster',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const team = useTeam()
    const actions = useTaskActions(chat)
    const { ui } = mate

    onMounted(() => { void team.load() })
    const work = computed(() => memberWork(chat.messages.value, team.members.value))

    const onHome = () => ui.page === 'main' && !hasConversation(chat.messages.value, chat.sessionLoading.value)
    const pick = (id: string) => {
      team.focus(id)
      ui.panelOpen = true
    }

    return () => {
      const focus = team.state.focus
      return (
        <div class="mt-team-roster">
          <nav class="mt-nav" aria-label="团队导航">
            <button type="button" class={['mt-nav-item', onHome() && 'active']} aria-current={onHome() ? 'page' : undefined} onClick={actions.startNew}>
              <SquarePen size={17} strokeWidth={1.8} />
              <span>新建任务</span>
              <kbd>Ctrl N</kbd>
            </button>
          </nav>

          <section class="mt-team-group" aria-label="团队助理">
            <h2>置顶</h2>
            <button
              type="button"
              class={['mt-agent', focus === 'manager' && 'active']}
              aria-pressed={focus === 'manager'}
              title="团队助理：拆任务、派给成员、汇总并核对"
              onClick={() => pick('manager')}
            >
              <span class="mt-avatar manager" aria-hidden="true"><Crown size={14} /></span>
              <span class="mt-agent-text">
                <b>团队助理</b>
                <em>{team.style.value.name}</em>
              </span>
              <span class="mt-tag">Super</span>
            </button>
          </section>

          <section class="mt-team-group" aria-label="团队成员">
            <h2>
              <span>Agent 团队</span>
              <button type="button" class="mt-team-add" title="添加成员" aria-label="添加成员" onClick={() => team.openMemberForm()}>
                <Plus size={14} />
              </button>
            </h2>
            {team.members.value.map(m => {
              const busy = (work.value.get(m.id)?.running ?? 0) > 0
              return (
                <button
                  key={m.id}
                  type="button"
                  class={['mt-agent', focus === m.id && 'active']}
                  aria-pressed={focus === m.id}
                  title={memberBlurb(m.role, m.system_prompt)}
                  onClick={() => pick(m.id)}
                >
                  <span class={['mt-avatar', `t${tintOf(m.id)}`]} aria-hidden="true">{initialOf(m.name)}</span>
                  <span class="mt-agent-text">
                    <b>{m.name}</b>
                    <em>{busy ? '工作中…' : memberBlurb(m.role, m.system_prompt)}</em>
                  </span>
                  {busy && <span class="mt-busy-dot" role="img" aria-label="工作中" />}
                </button>
              )
            })}
            {team.state.loaded && team.members.value.length === 0 && (
              <p class="mt-team-empty">还没有成员。点右上的 + 添加；没有成员时，团队助理会自己完成任务。</p>
            )}
          </section>
        </div>
      )
    }
  },
})

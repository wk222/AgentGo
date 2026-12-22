// Work Team's part of the sidebar. There are no tasks and no sessions here, only agents: the management agent
// (pinned) and the members, each row with the last thing said in its conversation and when. Choosing one opens its
// conversation; "…" has what can be done to an agent. Above them, the two pages that look across the team.
import { computed, defineComponent, onMounted, ref } from 'vue'
import { Ellipsis, FolderOpen, LayoutGrid, LoaderCircle, Pencil, Plus, Eraser, UserMinus } from 'lucide-vue-next'
import { mergeBadges } from '@agentgo/stores/runningWorkModel'
import { useRunningWork } from '@agentgo/stores/useRunningWork'
import { confirmDialog } from '@agentgo/shared/ui/notify'
import { MANAGER_KEY, busyMembers, isScriptedMember, memberBlurb } from '../models/teamModel'
import { sessionTime, whenLabel } from '../models/sessionGroups'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import { useTeam } from '../state/useTeam'
import AgentAvatar from './AgentAvatar'
import TaskMenu, { type TaskMenuEntry } from './TaskMenu'

const MENU_WIDTH = 184

export default defineComponent({
  name: 'MateTeamRoster',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const team = useTeam()
    const running = useRunningWork()
    const actions = useTaskActions(chat)
    const { ui } = mate

    onMounted(() => { void team.load() })
    const badges = computed(() => mergeBadges(chat.runBadges.value, running.badges.value))
    const busy = computed(() => busyMembers(team.state.handoffs))

    const menu = ref<null | { key: string; x: number; y: number }>(null)
    const openMenuAt = (key: string, x: number, y: number) => { menu.value = { key, x, y } }
    const openMenuFrom = (key: string, e: Event) => {
      e.stopPropagation()
      const box = (e.currentTarget as HTMLElement).getBoundingClientRect()
      openMenuAt(key, box.right - MENU_WIDTH, box.bottom + 4)
    }

    const removeMember = async (id: string, name: string) => {
      const ok = await confirmDialog(`把「${name}」移出团队？它仍保留在「专家与技能 → 子智能体」里，团队助理以后不会再派活给它。`, {
        title: '移出团队', okText: '移出', danger: true,
      })
      if (ok) await team.removeMember(id)
    }

    const menuEntries = (key: string): TaskMenuEntry[] => {
      const clear: TaskMenuEntry = {
        key: 'clear',
        label: '清空上下文',
        Icon: Eraser,
        hint: team.threadOf(key) ? '' : '还没有对话',
        disabled: !team.threadOf(key),
        run: () => { void actions.clearContext(key) },
      }
      if (key === MANAGER_KEY) return [clear]
      const m = team.members.value.find(x => x.id === key)
      if (!m) return [clear]
      // An app member has no conversation and no role text to edit: all that can be done to it is to take it off the team.
      if (isScriptedMember(m)) return [{ key: 'remove', label: '移出团队', Icon: UserMinus, danger: true, run: () => { void removeMember(m.id, m.name) } }]
      return [
        clear,
        { key: 'edit', label: '编辑角色设定', Icon: Pencil, run: () => team.openMemberForm({ id: m.id, name: m.name, role: m.role || '', prompt: m.system_prompt }) },
        'divider',
        { key: 'remove', label: '移出团队', Icon: UserMinus, danger: true, run: () => { void removeMember(m.id, m.name) } },
      ]
    }

    const isOpen = (key: string) => ui.page === 'main' && team.state.focus === key

    const renderAgent = (key: string) => {
      const thread = team.threadOf(key)
      const m = key === MANAGER_KEY ? null : team.members.value.find(x => x.id === key)
      const name = key === MANAGER_KEY ? '团队助理' : m?.name ?? ''
      const badge = thread ? badges.value[thread.session_id] : undefined
      const working = badge === 'running' || (key !== MANAGER_KEY && busy.value.has(key))
      const when = thread ? whenLabel(sessionTime({ updated_at: thread.updated_at })) : ''
      const line = working
        ? '工作中…'
        : thread?.preview || (key === MANAGER_KEY ? `拆任务、派给成员、汇总 · ${team.style.value.name}` : memberBlurb(m?.role, m?.system_prompt))
      const active = isOpen(key)
      const isApp = m ? isScriptedMember(m) : false
      const open = () => { if (!isApp) void actions.openAgent(key) }
      return (
        <div
          key={key}
          class={['mt-agent', active && 'active', isApp && 'app', menu.value?.key === key && 'menu-open']}
          role="button"
          tabindex={0}
          aria-current={active ? 'true' : undefined}
          aria-disabled={isApp ? 'true' : undefined}
          title={key === MANAGER_KEY ? '团队助理：拆任务、派给成员、汇总并核对' : isApp ? '应用和工具成员由团队助理自动调度，不能直接对话' : memberBlurb(m?.role, m?.system_prompt)}
          onClick={open}
          onContextmenu={(e: MouseEvent) => { e.preventDefault(); openMenuAt(key, e.clientX, e.clientY) }}
          onKeydown={(e: KeyboardEvent) => {
            if (e.target !== e.currentTarget) return
            if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); open() }
          }}
        >
          <AgentAvatar agentKey={key} name={name} />
          <span class="mt-agent-text">
            <b>{name}</b>
            <em class={working && 'working'}>{line}</em>
          </span>
          {badge === 'awaiting'
            ? <span class="mt-task-state mt-dot" title="等你确认" />
            : working
              ? <LoaderCircle class="mt-task-state mt-spin" size={14} aria-label="工作中" />
              : when && <span class="mt-task-when">{when}</span>}
          <span class="mt-task-actions">
            <button type="button" title="更多" aria-label="更多操作" aria-haspopup="menu" aria-expanded={menu.value?.key === key} onClick={(e: Event) => openMenuFrom(key, e)}>
              <Ellipsis size={15} />
            </button>
          </span>
        </div>
      )
    }

    return () => (
      <div class="mt-team-roster">
        <nav class="mt-nav" aria-label="团队导航">
          <button type="button" class={['mt-nav-item', ui.page === 'teamTasks' && 'active']} aria-current={ui.page === 'teamTasks' ? 'page' : undefined} onClick={() => mate.openPage('teamTasks')}>
            <LayoutGrid size={17} strokeWidth={1.8} />
            <span>任务总览</span>
          </button>
          <button type="button" class={['mt-nav-item', ui.page === 'teamOutputs' && 'active']} aria-current={ui.page === 'teamOutputs' ? 'page' : undefined} onClick={() => mate.openPage('teamOutputs')}>
            <FolderOpen size={17} strokeWidth={1.8} />
            <span>产物空间</span>
          </button>
        </nav>

        <section class="mt-team-group" aria-label="团队助理">
          <h2>置顶</h2>
          {renderAgent(MANAGER_KEY)}
        </section>

        <section class="mt-team-group" aria-label="团队成员">
          <h2>
            <span>Agent 团队</span>
            <button type="button" class="mt-team-add" title="添加成员" aria-label="添加成员" onClick={() => team.openMemberForm()}>
              <Plus size={14} />
            </button>
          </h2>
          {team.members.value.map(m => renderAgent(m.id))}
          {team.state.loaded && team.members.value.length === 0 && (
            <p class="mt-team-empty">还没有成员。点右上的 + 添加；没有成员时，团队助理会自己完成任务。</p>
          )}
        </section>

        {menu.value && (
          <TaskMenu x={menu.value.x} y={menu.value.y} label="智能体" items={menuEntries(menu.value.key)} onClose={() => { menu.value = null }} />
        )}
      </div>
    )
  },
})

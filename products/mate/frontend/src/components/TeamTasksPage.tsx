// Work Team's 任务总览: every task the management agent handed to a member, as a board by state. The cards carry
// the member's avatar; opening one shows what it was asked and what came back. The record is the engine's (it
// outlives a restart), read again while anything is running.
import { computed, defineComponent, onMounted, ref } from 'vue'
import { PanelLeft } from 'lucide-vue-next'
import {
  GRAPH_LABEL, GRAPH_TASK_LABEL, HANDOFF_LABEL, canCancelGraph, canStopHandoff, graphDependsLine, graphProgress, graphTaskState, handoffColumns, handoffState,
  type GraphRow, type GraphState, type HandoffRow,
} from '../models/teamModel'
import { sessionTime, whenLabel } from '../models/sessionGroups'
import { useMate } from '../state/useMate'
import { useTeam } from '../state/useTeam'
import AgentAvatar from './AgentAvatar'

export default defineComponent({
  name: 'MateTeamTasksPage',
  setup() {
    const mate = useMate()
    const team = useTeam()
    const open = ref('')
    const openTask = ref('')

    onMounted(() => { void team.load().then(() => Promise.all([team.refreshHandoffs(), team.refreshGraphs()])) })
    const columns = computed(() => handoffColumns(team.state.handoffs))
    const total = computed(() => team.state.handoffs.length)

    const renderCard = (h: HandoffRow) => {
      const state = handoffState(h.status)
      const expanded = open.value === h.id
      const when = whenLabel(sessionTime({ updated_at: h.created_at }))
      return (
        <li key={h.id}>
          <button type="button" class={['mt-board-card', state, expanded && 'open']} aria-expanded={expanded} onClick={() => { open.value = expanded ? '' : h.id }}>
            <span class="mt-board-title">{h.title || '（没有写任务说明）'}</span>
            <span class="mt-board-meta">
              <AgentAvatar agentKey={h.agent_id} name={h.agent_name} size="sm" />
              <span class="mt-board-who">{h.agent_name || '成员'}</span>
              {when && <em>{when}</em>}
            </span>
          </button>
          {expanded && (
            <div class="mt-board-detail">
              <h4>交给它的任务</h4>
              <p>{h.task}</p>
              <h4>{state === 'running' || state === 'waiting' ? '进展' : '它交回的'}</h4>
              <p>{h.result || (state === 'running' ? '还在做，做完这里会出现它的汇报。' : state === 'waiting' ? '停在需要你批准的地方，批准后它会接着做。' : '（没有文字汇报）')}</p>
              {canStopHandoff(h.status) && (
                <div class="mt-board-actions">
                  <button type="button" class="member-tool-delete" onClick={() => { void team.stopHandoff(h) }}>停止这项任务</button>
                </div>
              )}
            </div>
          )}
        </li>
      )
    }

    const renderGraph = (g: GraphRow) => (
      <li key={g.run.id} class={['mt-graph', g.run.status]}>
        <div class="mt-graph-head">
          <span class="mt-graph-title">{g.run.goal || '任务图'}</span>
          <span class={['mt-graph-state', g.run.status]}>{GRAPH_LABEL[g.run.status as GraphState] ?? g.run.status}</span>
          <em>{graphProgress(g)}</em>
          {canCancelGraph(g.run.status) && (
            <button type="button" class="member-tool-delete" onClick={() => { void team.cancelGraph(g) }}>取消任务图</button>
          )}
        </div>
        <ol class="mt-graph-tasks">
          {g.tasks.map(t => {
            const st = graphTaskState(t.status)
            const key = `${g.run.id}:${t.local_id}`
            const expanded = openTask.value === key
            const deps = graphDependsLine(t)
            return (
              <li key={key}>
                <button type="button" class={['mt-graph-task', st, expanded && 'open']} aria-expanded={expanded} onClick={() => { openTask.value = expanded ? '' : key }}>
                  <span class={['mt-graph-dot', st]} aria-hidden="true" />
                  <span class="mt-graph-name">{t.title || t.local_id}</span>
                  <AgentAvatar agentKey={t.agent_id} name={t.agent_name} size="sm" />
                  <span class="mt-board-who">{t.agent_name || '成员'}</span>
                  {deps && <em>{deps}</em>}
                  <span class="mt-graph-status">{GRAPH_TASK_LABEL[st]}</span>
                </button>
                {expanded && (
                  <div class="mt-board-detail">
                    <h4>交给它的任务</h4>
                    <p>{t.task}</p>
                    <h4>{st === 'done' ? '它交回的' : '进展'}</h4>
                    <p>{t.result || (st === 'pending' ? '还在等它依赖的任务做完。' : st === 'running' ? '还在做，做完这里会出现它的汇报。' : st === 'waiting' ? '停在需要你批准的地方，批准后它会接着做。' : '（没有文字汇报）')}</p>
                    {canStopHandoff(t.status) && t.handoff_id && (
                      <div class="mt-board-actions">
                        <button type="button" class="member-tool-delete" onClick={() => { void team.stopHandoff({ id: t.handoff_id, title: t.title, agent_name: t.agent_name, status: t.status } as HandoffRow) }}>停止这项任务</button>
                      </div>
                    )}
                  </div>
                )}
              </li>
            )
          })}
        </ol>
      </li>
    )

    return () => (
      <section class="mt-board-page" aria-label="任务总览">
        <header class="mt-board-head">
          {!mate.ui.sidebarOpen && (
            <button type="button" class="mt-icon-btn" title="展开侧栏 (Ctrl+B)" aria-label="展开侧栏" onClick={mate.toggleSidebar}>
              <PanelLeft size={17} />
            </button>
          )}
          <div>
            <h1>任务总览</h1>
            <p>团队助理派给成员的所有任务，共 {total.value} 项。</p>
          </div>
        </header>
        {team.state.graphs.length > 0 && (
          <section class="mt-graphs" aria-label="任务图">
            <h2>任务图 <em>{team.state.graphs.length}</em></h2>
            <ul>{team.state.graphs.map(renderGraph)}</ul>
          </section>
        )}
        {total.value === 0 && team.state.graphs.length === 0 ? (
          <p class="mt-board-empty">还没有派过活。把事情交给团队助理，它分给成员的每一项都会出现在这里。</p>
        ) : (
          <div class="mt-board" role="list">
            {columns.value.map(c => (
              <div key={c.id} class={['mt-board-col', c.id]} role="listitem" aria-label={HANDOFF_LABEL[c.id]}>
                <h2><span>{c.label}</span><em>{c.items.length}</em></h2>
                <ul>
                  {c.items.map(renderCard)}
                  {c.items.length === 0 && <li class="mt-board-none">没有</li>}
                </ul>
              </div>
            ))}
          </div>
        )}
      </section>
    )
  },
})

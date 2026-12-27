// Work Team's 任务总览. The shape comes from watching a real team run for weeks: work arrives in rounds —
// the management agent dispatches a burst, members go in parallel, drafts come back and go out again as
// revisions. So the page is a timeline of rounds, not a flat pile of cards: what needs attention right now
// (running, waiting for approval) floats to the top; below it each round collapses to one line, and inside
// a round the revisions of one piece of work collapse into one entry. The record is the engine's (it outlives
// a restart), read again while anything is running.
import { computed, defineComponent, onMounted, ref } from 'vue'
import { PanelLeft } from 'lucide-vue-next'
import {
  GRAPH_LABEL, GRAPH_TASK_LABEL, HANDOFF_LABEL, canCancelGraph, canStopHandoff, graphDependsLine, graphProgress, graphTaskState,
  handoffRounds, handoffState, resultSections, roundCounts, roundEntries, roundMembers,
  type GraphRow, type GraphState, type HandoffRow, type HandoffRound,
} from '../models/teamModel'
import { sessionTime, whenLabel } from '../models/sessionGroups'
import { useMate } from '../state/useMate'
import { useTeam } from '../state/useTeam'
import AgentAvatar from './AgentAvatar'

const pad = (n: number) => String(n).padStart(2, '0')

/** 「12月26日 14:20–16:05」, the day dropped when it is today. */
function roundWhen(round: HandoffRound, now = Date.now()): string {
  const a = new Date(round.start)
  const b = new Date(round.end)
  const sameDay = a.toDateString() === b.toDateString()
  const span = sameDay
    ? `${pad(a.getHours())}:${pad(a.getMinutes())}–${pad(b.getHours())}:${pad(b.getMinutes())}`
    : `${pad(a.getHours())}:${pad(a.getMinutes())} – ${b.getMonth() + 1}月${b.getDate()}日 ${pad(b.getHours())}:${pad(b.getMinutes())}`
  const today = new Date(now)
  const day = a.toDateString() === today.toDateString() ? '' : `${a.getMonth() + 1}月${a.getDate()}日 `
  return `${day}${span}`
}

export default defineComponent({
  name: 'MateTeamTasksPage',
  setup() {
    const mate = useMate()
    const team = useTeam()
    const open = ref('')
    const openTask = ref('')
    const openRound = ref(0) // the newest round starts expanded; -1 for none
    const openEntry = ref('')

    onMounted(() => { void team.load().then(() => Promise.all([team.refreshHandoffs(), team.refreshGraphs()])) })
    const rounds = computed(() => handoffRounds(team.state.handoffs))
    const active = computed(() => team.state.handoffs.filter(h => canStopHandoff(h.status)).sort((a, b) => b.created_at - a.created_at))
    const total = computed(() => team.state.handoffs.length)

    /** What a member handed back, structured when it followed the four-section report-back. */
    const renderResult = (h: Pick<HandoffRow, 'result' | 'status'>) => {
      const state = handoffState(h.status)
      if (!h.result) {
        return <p>{state === 'running' ? '还在做，做完这里会出现它的汇报。' : state === 'waiting' ? '停在需要你批准的地方，批准后它会接着做。' : '（没有文字汇报）'}</p>
      }
      const sections = resultSections(h.result)
      if (!sections) return <p>{h.result}</p>
      return sections.map(s => (
        <div class="mt-result-section">
          <h4>{s.key === '开头' ? '它交回的' : s.key}</h4>
          <p>{s.text || '（空）'}</p>
        </div>
      ))
    }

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
              <em class={['mt-state-chip', state]}>{HANDOFF_LABEL[state]}</em>
              {when && <em>{when}</em>}
            </span>
          </button>
          {expanded && (
            <div class="mt-board-detail">
              <h4>交给它的任务</h4>
              <p>{h.task}</p>
              {renderResult(h)}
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

    /** One piece of work inside a round: a single hand-off, or every revision of it newest last. */
    const renderEntry = (roundIndex: number, entry: ReturnType<typeof roundEntries>[number]) => {
      const key = `${roundIndex}:${entry.base}`
      const expanded = openEntry.value === key
      const latest = entry.items[entry.items.length - 1]
      const latestState = handoffState(latest.status)
      const who = [...new Map(entry.items.map(i => [i.agent_id, i.agent_name])).entries()]
      return (
        <li key={key} class="mt-entry">
          <button type="button" class={['mt-entry-head', latestState, expanded && 'open']} aria-expanded={expanded} onClick={() => { openEntry.value = expanded ? '' : key }}>
            <span class={['mt-graph-dot', latestState]} aria-hidden="true" />
            <span class="mt-entry-title">{entry.base}</span>
            {entry.items.length > 1 && <em class="mt-entry-revisions">{entry.items.length} 次迭代</em>}
            <span class="mt-entry-who">
              {who.slice(0, 3).map(([id, name]) => <AgentAvatar key={id} agentKey={id} name={name} size="sm" />)}
            </span>
            <em class={['mt-state-chip', latestState]}>{HANDOFF_LABEL[latestState]}</em>
          </button>
          {expanded && (
            <ol class="mt-entry-versions">
              {entry.items.map((it, n) => {
                const st = handoffState(it.status)
                const when = whenLabel(sessionTime({ updated_at: it.created_at }))
                return (
                  <li key={it.id} class="mt-entry-version">
                    <div class="mt-version-head">
                      {entry.items.length > 1 && <em class="mt-version-no">第 {n + 1} 次</em>}
                      <AgentAvatar agentKey={it.agent_id} name={it.agent_name} size="sm" />
                      <span class="mt-board-who">{it.agent_name || '成员'}</span>
                      <em class={['mt-state-chip', st]}>{HANDOFF_LABEL[st]}</em>
                      {when && <em class="mt-version-when">{when}</em>}
                    </div>
                    {it.title !== entry.base && <p class="mt-version-title">派活标题：{it.title}</p>}
                    <div class="mt-board-detail">
                      <h4>交给它的任务</h4>
                      <p>{it.task}</p>
                      {renderResult(it)}
                      {canStopHandoff(it.status) && (
                        <div class="mt-board-actions">
                          <button type="button" class="member-tool-delete" onClick={() => { void team.stopHandoff(it) }}>停止这项任务</button>
                        </div>
                      )}
                    </div>
                  </li>
                )
              })}
            </ol>
          )}
        </li>
      )
    }

    const renderRound = (round: HandoffRound, index: number) => {
      const expanded = openRound.value === index
      const counts = roundCounts(round)
      const members = roundMembers(round)
      const entries = roundEntries(round.items)
      const badges = (Object.keys(HANDOFF_LABEL) as Array<keyof typeof HANDOFF_LABEL>).filter(s => counts[s] > 0)
      return (
        <li key={round.start} class={['mt-round', expanded && 'open']}>
          <button type="button" class="mt-round-head" aria-expanded={expanded} onClick={() => { openRound.value = expanded ? -1 : index }}>
            <span class="mt-round-when">{roundWhen(round)}</span>
            <span class="mt-round-members">
              {members.slice(0, 6).map(mb => <AgentAvatar key={mb.id} agentKey={mb.id} name={mb.name} size="sm" />)}
              {members.length > 6 && <em>+{members.length - 6}</em>}
            </span>
            <span class="mt-round-counts">
              {badges.map(s => <em key={s} class={['mt-state-chip', s]}>{HANDOFF_LABEL[s]} {counts[s]}</em>)}
            </span>
          </button>
          {expanded && <ol class="mt-round-entries">{entries.map(e => renderEntry(index, e))}</ol>}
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
            <p>团队助理派给成员的所有任务，共 {total.value} 项；按一轮一轮的工作排列。</p>
          </div>
        </header>
        {active.value.length > 0 && (
          <section class="mt-active" aria-label="现在">
            <h2>现在 <em>{active.value.length}</em></h2>
            <ul>{active.value.map(renderCard)}</ul>
          </section>
        )}
        {team.state.graphs.length > 0 && (
          <section class="mt-graphs" aria-label="任务图">
            <h2>任务图 <em>{team.state.graphs.length}</em></h2>
            <ul>{team.state.graphs.map(renderGraph)}</ul>
          </section>
        )}
        {total.value === 0 && team.state.graphs.length === 0 ? (
          <p class="mt-board-empty">还没有派过活。把事情交给团队助理，它分给成员的每一项都会出现在这里。</p>
        ) : (
          <section class="mt-rounds" aria-label="每一轮">
            <h2>每一轮 <em>{rounds.value.length}</em></h2>
            <ol>{rounds.value.map(renderRound)}</ol>
          </section>
        )}
      </section>
    )
  },
})

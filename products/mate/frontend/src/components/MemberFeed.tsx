// A member's work feed: every task the management agent handed it, newest first, with the task text and what it delivered.
// It reads the hand-off records the team page already keeps fresh, so a member's page shows what it is doing without opening a chat.
import { computed, defineComponent } from 'vue'
import { HANDOFF_LABEL, canStopHandoff, handoffState, type HandoffRow } from '../models/teamModel'
import { whenLabel } from '../models/sessionGroups'
import { useTeam } from '../state/useTeam'

const FEED_MAX = 20
const RESULT_MAX = 1600

const toMillis = (n: number): number => (n < 1e11 ? n * 1000 : n)
const clip = (s: string, max: number): string => (s.length > max ? `${s.slice(0, max)}…` : s)

export default defineComponent({
  name: 'MateMemberFeed',
  props: {
    agentId: { type: String, required: true },
    compact: { type: Boolean, default: false },
  },
  setup(props) {
    const team = useTeam()
    const rows = computed<HandoffRow[]>(() => team.state.handoffs
      .filter(h => h.agent_id === props.agentId)
      .sort((a, b) => b.created_at - a.created_at)
      .slice(0, FEED_MAX))

    const card = (h: HandoffRow) => {
      const state = handoffState(h.status)
      const result = h.result.trim()
      return (
        <li key={h.id} class={['mt-feed-item', state]}>
          <div class="mt-feed-head">
            <span class="mt-feed-time">{whenLabel(toMillis(h.created_at))}</span>
            <b class="mt-feed-title" title={h.task}>{h.title || '（没有写任务说明）'}</b>
            <em class={['mt-job-flag', state]}>{HANDOFF_LABEL[state]}</em>
            {canStopHandoff(h.status) && (
              <button type="button" class="member-tool-delete" title="停止这项任务" onClick={() => { void team.stopHandoff(h) }}>停止</button>
            )}
          </div>
          {state === 'running' && <p class="mt-feed-live"><span class="mt-busy-dot" aria-hidden="true" />正在做，做完会在这里出交付</p>}
          {state === 'waiting' && <p class="mt-feed-live">在等你批准，去团队助理那里点批准后才会继续</p>}
          {h.task.trim() && (
            <details class="mt-feed-more">
              <summary>收到的任务</summary>
              <p class="mt-feed-text">{h.task.trim()}</p>
            </details>
          )}
          {result && (
            <details class="mt-feed-more" open={!props.compact && state !== 'done'}>
              <summary>{state === 'failed' ? '失败原因' : '交付结果'}</summary>
              <p class="mt-feed-text">{clip(result, RESULT_MAX)}</p>
            </details>
          )}
        </li>
      )
    }

    return () => (
      <section class={['mt-feed', props.compact && 'compact']} aria-label="工作记录">
        {rows.value.length === 0
          ? <p class="mt-matrix-empty">还没有人派过活给它。你可以直接在输入框里交代，或让团队助理派。</p>
          : <ul class="mt-feed-list">{rows.value.map(card)}</ul>}
      </section>
    )
  },
})

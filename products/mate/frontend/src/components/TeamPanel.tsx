// Work Team's right column: AGENT MATRIX. A card for the agent whose conversation is open, then two tabs:
// "工作详情" (the tasks it was given or gave out, and what its conversation delivered) and "能力配置"
// (the management agent's style, or a member's role).
import { computed, defineComponent, ref, watch } from 'vue'
import {
  Check, Crown, Eraser, FileText, LayoutGrid, PanelRightClose, Pencil, Plus, Trash2, UserMinus,
} from 'lucide-vue-next'
import { confirmDialog } from '@agentgo/shared/ui/notify'
import { fileKind } from '../models/artifactsModel'
import { sessionTime, whenLabel } from '../models/sessionGroups'
import {
  HANDOFF_LABEL, busyMembers, handoffState, initialOf, memberBlurb, tintOf, type HandoffRow, type TeamStyle,
} from '../models/teamModel'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import { useOutputs } from '../state/useOutputs'
import { useTeam } from '../state/useTeam'
import PreviewPane from './PreviewPane'

type Tab = 'work' | 'config'

const RECENT = 6

export default defineComponent({
  name: 'MateTeamPanel',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const team = useTeam()
    const actions = useTaskActions(chat)
    const outputs = useOutputs()
    const tab = ref<Tab>('work')

    // A different agent starts on its work again; so does a task that delivers a file you are looking at.
    watch(() => team.state.focus, () => { tab.value = 'work'; mate.closePreview() })

    const delivered = computed(() => outputs.artifacts.value.filter(a => a.status !== 'removed').slice(0, RECENT))
    const busy = computed(() => busyMembers(team.state.handoffs))
    const working = computed(() => chat.sending.value)

    const handoffsOf = (agentId: string | null): HandoffRow[] => (agentId === null
      ? team.state.handoffs
      : team.state.handoffs.filter(h => h.agent_id === agentId)).slice(0, RECENT)

    const handoffList = (rows: HandoffRow[], withWho: boolean) => (
      <ul class="mt-matrix-list">
        {rows.map(h => (
          <li key={h.id}>
            <button type="button" class="mt-matrix-row" title={h.task} onClick={() => mate.openPage('teamTasks')}>
              {withWho
                ? <span class={['mt-avatar sm', `t${tintOf(h.agent_id)}`]} aria-hidden="true">{initialOf(h.agent_name || '?')}</span>
                : null}
              <span>{h.title || '（没有写任务说明）'}</span>
              <em class={['mt-job-flag', handoffState(h.status)]}>{HANDOFF_LABEL[handoffState(h.status)]}</em>
            </button>
          </li>
        ))}
      </ul>
    )

    const removeMember = async (id: string, name: string) => {
      const ok = await confirmDialog(`把「${name}」移出团队？它仍保留在「专家与技能 → 子智能体」里，团队助理以后不会再派活给它。`, {
        title: '移出团队', okText: '移出', danger: true,
      })
      if (ok) await team.removeMember(id)
    }
    const removeStyle = async (s: TeamStyle) => {
      const ok = await confirmDialog(`删除风格「${s.name}」？`, { title: '删除风格', okText: '删除', danger: true })
      if (ok) await team.removeStyle(s.id)
    }

    const renderCard = () => {
      const m = team.focused.value
      if (!m) {
        return (
          <div class="mt-matrix-card">
            <span class="mt-avatar manager lg" aria-hidden="true"><Crown size={22} /></span>
            <div class="mt-matrix-id">
              <b>团队助理</b>
              <span>拆任务、派给成员、汇总并核对</span>
            </div>
            <span class={['mt-state', working.value && 'busy']}>{working.value ? '工作中' : '待命'}</span>
          </div>
        )
      }
      const on = busy.value.has(m.id) || (working.value && team.threadOf(m.id)?.session_id === chat.sessionId.value)
      return (
        <div class="mt-matrix-card">
          <span class={['mt-avatar lg', `t${tintOf(m.id)}`]} aria-hidden="true">{initialOf(m.name)}</span>
          <div class="mt-matrix-id">
            <b>{m.name}</b>
            <span>{memberBlurb(m.role, m.system_prompt)}</span>
          </div>
          <span class={['mt-state', on && 'busy']}>{on ? '工作中' : '待命'}</span>
        </div>
      )
    }

    const renderDelivered = () => (
      <section class="mt-matrix-sec">
        <h3>最近产物</h3>
        {delivered.value.length === 0 && <p class="mt-matrix-empty">这段对话还没有交付文件。</p>}
        <ul class="mt-matrix-list">
          {delivered.value.map(a => (
            <li key={a.id}>
              <button type="button" class="mt-matrix-row" title={a.path} onClick={() => mate.openPreview(a)}>
                <FileText size={14} />
                <span>{a.title || a.name}</span>
                <em>{fileKind(a.name).label}</em>
              </button>
            </li>
          ))}
        </ul>
        <button type="button" class="mt-btn" onClick={() => mate.openPage('teamOutputs')}>全部产物</button>
      </section>
    )

    const renderWork = () => {
      const m = team.focused.value
      if (m) {
        const mine = handoffsOf(m.id)
        return (
          <>
            <section class="mt-matrix-sec">
              <h3>最近任务</h3>
              {mine.length === 0
                ? <p class="mt-matrix-empty">团队助理还没有派活给{m.name}。你也可以直接在这里和它说。</p>
                : handoffList(mine, false)}
              {mine.length > 0 && <button type="button" class="mt-btn" onClick={() => mate.openPage('teamTasks')}>任务总览</button>}
            </section>
            {renderDelivered()}
          </>
        )
      }
      const all = handoffsOf(null)
      return (
        <>
          <section class="mt-matrix-sec">
            <h3>成员进度</h3>
            <ul class="mt-matrix-list">
              {team.members.value.map(x => {
                const mine = team.state.handoffs.filter(h => h.agent_id === x.id)
                const running = mine.filter(h => h.status === 'running').length
                const done = mine.filter(h => handoffState(h.status) === 'done').length
                const failed = mine.filter(h => h.status === 'failed').length
                return (
                  <li key={x.id}>
                    <button type="button" class="mt-matrix-row" onClick={() => { void actions.openAgent(x.id) }}>
                      <span class={['mt-avatar sm', `t${tintOf(x.id)}`]} aria-hidden="true">{initialOf(x.name)}</span>
                      <span>{x.name}</span>
                      <em>{running > 0 ? `进行中 ${running}` : mine.length === 0 ? '待命' : `已完成 ${done}${failed > 0 ? ` · 失败 ${failed}` : ''}`}</em>
                    </button>
                  </li>
                )
              })}
            </ul>
            {team.members.value.length === 0 && <p class="mt-matrix-empty">还没有成员。</p>}
          </section>
          <section class="mt-matrix-sec">
            <h3>最近任务</h3>
            {all.length === 0 ? <p class="mt-matrix-empty">还没有派过活。</p> : handoffList(all, true)}
            {all.length > 0 && <button type="button" class="mt-btn" onClick={() => mate.openPage('teamTasks')}>任务总览</button>}
          </section>
          {renderDelivered()}
        </>
      )
    }

    const renderConfig = () => {
      const m = team.focused.value
      if (m) {
        return (
          <section class="mt-matrix-sec">
            <h3>角色设定</h3>
            <p class="mt-matrix-text">{m.system_prompt}</p>
            <div class="mt-matrix-actions">
              <button type="button" class="mt-btn" onClick={() => team.openMemberForm({ id: m.id, name: m.name, role: m.role || '', prompt: m.system_prompt })}>
                <Pencil size={14} />编辑
              </button>
              <button type="button" class="mt-btn" disabled={!team.threadOf(m.id)} onClick={() => { void actions.clearContext(m.id) }}>
                <Eraser size={14} />清空上下文
              </button>
              <button type="button" class="mt-btn danger" onClick={() => { void removeMember(m.id, m.name) }}>
                <UserMinus size={14} />移出团队
              </button>
            </div>
          </section>
        )
      }
      return (
        <section class="mt-matrix-sec">
          <h3>管理风格</h3>
          <p class="mt-matrix-note">风格决定团队助理怎么拆任务、怎么派活、怎么验收。换风格对之后的每条消息生效。</p>
          <ul class="mt-style-list" role="radiogroup" aria-label="管理风格">
            {team.styles.value.map(s => {
              const on = s.id === team.style.value.id
              return (
                <li key={s.id}>
                  <div class={['mt-style', on && 'on']}>
                    <button type="button" class="mt-style-main" role="radio" aria-checked={on} onClick={() => { void team.setStyle(s.id) }}>
                      <span class="mt-style-text">
                        <b>{s.name}</b>
                        <em>{s.tagline || (s.builtin ? '' : '自定义风格')}</em>
                      </span>
                      {on && <Check size={15} class="mt-style-check" />}
                    </button>
                    {!s.builtin && (
                      <span class="mt-style-tools">
                        <button type="button" title="编辑风格" aria-label="编辑风格" onClick={() => team.openStyleForm({ id: s.id, name: s.name, tagline: s.tagline, rules: s.rules })}><Pencil size={13} /></button>
                        <button type="button" title="删除风格" aria-label="删除风格" onClick={() => { void removeStyle(s) }}><Trash2 size={13} /></button>
                      </span>
                    )}
                  </div>
                </li>
              )
            })}
          </ul>
          <button type="button" class="mt-btn" onClick={() => team.openStyleForm()}><Plus size={14} />新建风格</button>
          {team.state.problem && <p class="mt-field-error" role="alert">{team.state.problem}</p>}
        </section>
      )
    }

    return () => {
      const previewing = mate.ui.preview !== null
      return (
        <aside class={['mt-panel mt-team-panel', previewing && 'previewing']} aria-label="AGENT MATRIX">
          <div class="mt-panel-head">
            <div class="mt-matrix-title"><LayoutGrid size={15} /><span>AGENT MATRIX</span></div>
            <div class="mt-panel-actions">
              <button type="button" class="mt-icon-btn" title="收起面板 (Ctrl+J)" aria-label="收起面板" onClick={mate.togglePanel}>
                <PanelRightClose size={17} />
              </button>
            </div>
          </div>
          {previewing ? (
            <div class="mt-panel-body flush" role="region" aria-label="文件预览">
              <PreviewPane record={mate.ui.preview!} />
            </div>
          ) : (
            <div class="mt-panel-body" role="region">
              {renderCard()}
              <div class="mt-tabs mt-matrix-tabs" role="tablist">
                <button type="button" role="tab" aria-selected={tab.value === 'work'} class={['mt-tab', tab.value === 'work' && 'active']} onClick={() => { tab.value = 'work' }}>工作详情</button>
                <button type="button" role="tab" aria-selected={tab.value === 'config'} class={['mt-tab', tab.value === 'config' && 'active']} onClick={() => { tab.value = 'config' }}>能力配置</button>
              </div>
              {tab.value === 'work' ? renderWork() : renderConfig()}
            </div>
          )}
        </aside>
      )
    }
  },
})

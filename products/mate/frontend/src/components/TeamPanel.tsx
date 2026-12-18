// Work Team's right column: AGENT MATRIX. A card for the agent chosen in the sidebar, then two tabs:
// "工作详情" (recent tasks and what the open task delivered) and "能力配置" (the management agent's style,
// or a member's role and prompt).
import { computed, defineComponent, ref, watch } from 'vue'
import {
  Check, Crown, FileText, LayoutGrid, MessageSquare, PanelRightClose, Pencil, Plus, Trash2, UserMinus,
} from 'lucide-vue-next'
import { sessionIdOf, sessionTitle, type Session } from '@agentgo/stores/useChat'
import { confirmDialog } from '@agentgo/shared/ui/notify'
import { fileKind } from '../models/artifactsModel'
import { sessionTime, whenLabel } from '../models/sessionGroups'
import { MANAGER_ID, initialOf, memberBlurb, memberWork, tintOf, type JobState, type MemberWork, type TeamStyle } from '../models/teamModel'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import { useOutputs } from '../state/useOutputs'
import { useTeam } from '../state/useTeam'
import PreviewPane from './PreviewPane'

type Tab = 'work' | 'config'

const RECENT = 6
const JOB_LABEL: Record<JobState, string> = { running: '进行中', done: '已完成', failed: '失败' }
const NO_WORK: MemberWork = { jobs: [], running: 0, done: 0, failed: 0 }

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

    const recent = computed(() => chat.sessions.value
      .filter((s: Session) => String(s.expert_id || '') === MANAGER_ID && Number(s.message_count ?? s.messageCount ?? 1) > 0)
      .sort((a: Session, b: Session) => sessionTime(b) - sessionTime(a))
      .slice(0, RECENT))
    const delivered = computed(() => outputs.artifacts.value.filter(a => a.status !== 'removed').slice(0, RECENT))
    // In Work Team the open task is the management agent's.
    const working = computed(() => chat.sending.value)
    // What each member did in the open task, read from the hand-offs in its transcript.
    const work = computed(() => memberWork(chat.messages.value, team.members.value))
    const workOf = (id: string): MemberWork => work.value.get(id) ?? NO_WORK
    const jobList = (jobs: MemberWork['jobs']) => (
      <ul class="mt-matrix-list">
        {jobs.map(j => (
          <li key={j.key} class={['mt-job', j.state]}>
            <span class="mt-job-state">{JOB_LABEL[j.state]}</span>
            <span class="mt-job-task" title={j.task}>{j.task || '（没有写任务说明）'}</span>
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
      return (
        <div class="mt-matrix-card">
          <span class={['mt-avatar lg', `t${tintOf(m.id)}`]} aria-hidden="true">{initialOf(m.name)}</span>
          <div class="mt-matrix-id">
            <b>{m.name}</b>
            <span>{memberBlurb(m.role, m.system_prompt)}</span>
          </div>
          <span class={['mt-state', workOf(m.id).running > 0 && 'busy']}>{workOf(m.id).running > 0 ? '工作中' : '待命'}</span>
        </div>
      )
    }

    const renderWork = () => {
      const m = team.focused.value
      return (
        <>
          {m ? (
            <section class="mt-matrix-sec">
              <h3>这个任务里的工作</h3>
              {workOf(m.id).jobs.length === 0
                ? <p class="mt-matrix-empty">这个任务还没有派活给{m.name}。</p>
                : jobList(workOf(m.id).jobs)}
              <p class="mt-matrix-note">成员的过程和结果会出现在团队助理的对话里。</p>
              <h3>职责</h3>
              <p class="mt-matrix-text">{m.system_prompt}</p>
            </section>
          ) : (
            <>
              {team.members.value.some(x => workOf(x.id).jobs.length > 0) && (
                <section class="mt-matrix-sec">
                  <h3>成员进度</h3>
                  <ul class="mt-matrix-list">
                    {team.members.value.filter(x => workOf(x.id).jobs.length > 0).map(x => {
                      const w = workOf(x.id)
                      return (
                        <li key={x.id}>
                          <button type="button" class="mt-matrix-row" onClick={() => team.focus(x.id)}>
                            <span class={['mt-avatar sm', `t${tintOf(x.id)}`]} aria-hidden="true">{initialOf(x.name)}</span>
                            <span>{x.name}</span>
                            <em>{w.running > 0 ? `进行中 ${w.running}` : `已完成 ${w.done}${w.failed > 0 ? ` · 失败 ${w.failed}` : ''}`}</em>
                          </button>
                        </li>
                      )
                    })}
                  </ul>
                </section>
              )}
              <section class="mt-matrix-sec">
                <h3>最近任务</h3>
                {recent.value.length === 0 && <p class="mt-matrix-empty">还没有团队任务。</p>}
                <ul class="mt-matrix-list">
                  {recent.value.map((s: Session) => {
                    const id = sessionIdOf(s)
                    return (
                      <li key={id}>
                        <button type="button" class={['mt-matrix-row', id === chat.sessionId.value && 'active']} onClick={() => { void actions.open(id) }}>
                          <MessageSquare size={14} />
                          <span>{sessionTitle(s)}</span>
                          <em>{whenLabel(sessionTime(s))}</em>
                        </button>
                      </li>
                    )
                  })}
                </ul>
              </section>
              <section class="mt-matrix-sec">
                <h3>最近产物</h3>
                {delivered.value.length === 0 && <p class="mt-matrix-empty">这个任务还没有交付文件。</p>}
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
              </section>
            </>
          )}
        </>
      )
    }

    const renderConfig = () => {
      const m = team.focused.value
      if (m) {
        return (
          <section class="mt-matrix-sec">
            <h3>系统提示</h3>
            <p class="mt-matrix-text">{m.system_prompt}</p>
            <div class="mt-matrix-actions">
              <button type="button" class="mt-btn" onClick={() => team.openMemberForm({ id: m.id, name: m.name, role: m.role || '', prompt: m.system_prompt })}>
                <Pencil size={14} />编辑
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

// Work Team's right column: AGENT MATRIX. A card for the agent whose conversation is open, then two tabs:
// "工作详情" (the tasks it was given or gave out, and what its conversation delivered) and "能力配置"
// (the management agent's style, or a member's role).
import { computed, defineComponent, onMounted, ref, watch } from 'vue'
import {
  Check, Eraser, FileText, LayoutGrid, PanelRightClose, Pencil, Plus, Trash2, UserMinus,
} from 'lucide-vue-next'
import { confirmDialog } from '@agentgo/shared/ui/notify'
import { MemberToolDeleteButton } from '@agentgo/features/chat/MemberToolDelete'
import { memberTools, refreshMemberTools } from '@agentgo/features/chat/memberTools'
import { fileKind } from '../models/artifactsModel'
import { sessionTime, whenLabel } from '../models/sessionGroups'
import {
  HANDOFF_LABEL, MANAGER_KEY, MAX_BRIEF_RUNES, MAX_NOTE_RUNES, busyMembers, canStopHandoff, handoffState, memberBlurb, type HandoffRow, type TeamStyle,
} from '../models/teamModel'
import { useProjects } from '@agentgo/stores/useProjects'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import { useOutputs } from '../state/useOutputs'
import { useTeam } from '../state/useTeam'
import AgentAvatar from './AgentAvatar'
import AgentKnowledge from './AgentKnowledge'
import AgentToolbox from './AgentToolbox'
import MemberFeed from './MemberFeed'
import PreviewPane from './PreviewPane'
import TeamLoungeTab from './TeamLoungeTab'
import { ensureLoungeProbe, loungeAvailable } from '../models/loungeProbe'

type Tab = 'work' | 'config' | 'lounge'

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
    const projects = useProjects()
    // What the person is typing for the project brief or a member's note; null = not editing, the saved text shows.
    const draft = ref<string | null>(null)
    const draftError = ref('')
    const savingDraft = ref(false)
    const projectName = computed(() => projects.projects.value.find(p => p.id === projects.activeId.value)?.name || '当前项目')

    // A different agent starts on its work again; so does a task that delivers a file you are looking at.
    watch(() => team.state.focus, () => { tab.value = 'work'; draft.value = null; draftError.value = ''; mate.closePreview() })
    watch(() => team.state.projectId, () => { draft.value = null; draftError.value = '' })

    onMounted(() => { void refreshMemberTools(); ensureLoungeProbe() })
    // 扩展被停用时若正停在茶水间，退回工作详情——留着只会看到永远的错误页
    watch(loungeAvailable, (v) => { if (v === false && tab.value === 'lounge') tab.value = 'work' })
    watch(tab, t => { if (t === 'config') void refreshMemberTools() })

    const delivered = computed(() => outputs.artifacts.value.filter(a => a.status !== 'removed').slice(0, RECENT))
    const busy = computed(() => busyMembers(team.state.handoffs))
    const working = computed(() => chat.sending.value)

    const handoffsOf = (agentId: string | null): HandoffRow[] => (agentId === null
      ? team.state.handoffs
      : team.state.handoffs.filter(h => h.agent_id === agentId)).slice(0, RECENT)

    const handoffList = (rows: HandoffRow[], withWho: boolean) => (
      <ul class="mt-matrix-list">
        {rows.map(h => (
          <li key={h.id} class="mt-matrix-item">
            <button type="button" class="mt-matrix-row" title={h.task} onClick={() => mate.openPage('teamTasks')}>
              {withWho
                ? <AgentAvatar agentKey={h.agent_id} name={h.agent_name} size="sm" />
                : null}
              <span>{h.title || '（没有写任务说明）'}</span>
              <em class={['mt-job-flag', handoffState(h.status)]}>{HANDOFF_LABEL[handoffState(h.status)]}</em>
            </button>
            {canStopHandoff(h.status) && (
              <button type="button" class="member-tool-delete" title="停止这项任务" onClick={() => { void team.stopHandoff(h) }}>停止</button>
            )}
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

    const saveDraft = async (run: (text: string) => Promise<string>) => {
      if (draft.value === null || savingDraft.value) return
      savingDraft.value = true
      draftError.value = ''
      try {
        const problem = await run(draft.value)
        if (problem) draftError.value = problem
        else draft.value = null
      } finally {
        savingDraft.value = false
      }
    }

    /** A text the project owns (its brief, a member's note): shown as text, edited in place, saved on demand. */
    const renderProjectText = (title: string, hint: string, saved: string, limit: number, empty: string, save: (text: string) => Promise<string>) => (
      <section class="mt-matrix-sec">
        <h3>{title}</h3>
        <p class="mt-matrix-note">{hint}</p>
        {draft.value === null ? (
          <>
            <p class="mt-matrix-text">{saved || empty}</p>
            <div class="mt-matrix-actions">
              <button type="button" class="mt-btn" onClick={() => { draft.value = saved }}><Pencil size={14} />编辑</button>
            </div>
          </>
        ) : (
          <>
            <textarea
              class="mt-matrix-edit"
              rows={6}
              maxlength={limit}
              value={draft.value}
              aria-label={title}
              onInput={(e: Event) => { draft.value = (e.target as HTMLTextAreaElement).value }}
            />
            {draftError.value && <p class="mt-field-error" role="alert">{draftError.value}</p>}
            <div class="mt-matrix-actions">
              <button type="button" class="mt-btn" disabled={savingDraft.value} onClick={() => { draft.value = null; draftError.value = '' }}>取消</button>
              <button type="button" class="mt-btn primary" disabled={savingDraft.value} onClick={() => { void saveDraft(save) }}>保存</button>
            </div>
          </>
        )}
      </section>
    )

    /** The tools members made for themselves, with a way to delete each. member: only that member's. */
    const renderMemberTools = (member?: string) => {
      const mine = memberTools.list.filter(t => !member || t.created_by === member)
      return (
        <section class="mt-matrix-sec">
          <h3>{member ? '自制工具' : '成员自制工具'}</h3>
          <p class="mt-matrix-note">成员批准后给自己造的工具。不需要了可以删掉，删除后谁都不能再调用，需要时让成员重新造。</p>
          {mine.length === 0 && <p class="mt-matrix-empty">还没有。</p>}
          <ul class="mt-matrix-list">
            {mine.map(t => (
              <li key={t.name} class="mt-tool-row">
                <div class="mt-tool-main" title={t.description}>
                  <b>{t.name}</b>
                  <em>{member ? t.description : `${t.created_by} · ${t.description}`}</em>
                  {t.env_vars.length > 0 && <em class="mt-tool-env">读取 {t.env_vars.join('、')}</em>}
                </div>
                <MemberToolDeleteButton tool={t} />
              </li>
            ))}
          </ul>
        </section>
      )
    }

    const renderCard = () => {
      const m = team.focused.value
      if (!m) {
        return (
          <div class="mt-matrix-card">
            <AgentAvatar agentKey={MANAGER_KEY} size="lg" />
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
          <AgentAvatar agentKey={m.id} name={m.name} size="lg" />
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
              <MemberFeed agentId={m.id} compact />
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
                const waiting = mine.filter(h => h.status === 'waiting').length
                const done = mine.filter(h => handoffState(h.status) === 'done').length
                const failed = mine.filter(h => h.status === 'failed').length
                return (
                  <li key={x.id}>
                    <button type="button" class="mt-matrix-row" onClick={() => { void actions.openAgent(x.id) }}>
                      <AgentAvatar agentKey={x.id} name={x.name} size="sm" />
                      <span>{x.name}</span>
                      <em>{waiting > 0 ? `等你批准 ${waiting}` : running > 0 ? `进行中 ${running}` : mine.length === 0 ? '待命' : `已完成 ${done}${failed > 0 ? ` · 失败 ${failed}` : ''}`}</em>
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
          <>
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
          {renderProjectText(
            `在「${projectName.value}」里的备注`,
            '只对这个项目生效：这位成员在这里要注意什么、该用哪些资料。',
            team.state.saved.memberNotes[m.id] ?? '',
            MAX_NOTE_RUNES,
            '还没有备注。',
            text => team.setMemberNote(m.id, text),
          )}
          <AgentKnowledge agentKey={m.id} />
          <AgentToolbox />
          {renderMemberTools(m.name)}
          </>
        )
      }
      return (
        <>
        {renderProjectText(
          `项目设定 · ${projectName.value}`,
          '这个项目是做什么的、目标和约定。团队助理和成员每次工作都会读到；换项目时这里和团队名册、对话、任务记录一起换。',
          team.state.saved.brief,
          MAX_BRIEF_RUNES,
          '还没有设定。',
          text => team.setBrief(text),
        )}
        <AgentKnowledge agentKey={MANAGER_KEY} />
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
        <AgentToolbox />
        {renderMemberTools()}
        </>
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
                {loungeAvailable.value !== false && (
                  <button type="button" role="tab" aria-selected={tab.value === 'lounge'} class={['mt-tab', tab.value === 'lounge' && 'active']} onClick={() => { tab.value = 'lounge' }}>茶水间</button>
                )}
              </div>
              {tab.value === 'work' ? renderWork() : tab.value === 'config' ? renderConfig() : <TeamLoungeTab />}
            </div>
          )}
        </aside>
      )
    }
  },
})

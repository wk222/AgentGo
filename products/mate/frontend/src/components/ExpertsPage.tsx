// 专家、技能与子智能体: three tabs uniting persona experts, reusable skills, and multi-agent swarm collaboration.
import { computed, defineComponent, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import {
  ArrowUpRight, BarChart3, BookOpen, BookOpenCheck, Bot, Briefcase, Bug, Calculator, Code2,
  Compass, Feather, FileSearch, FileText, GitPullRequest, Globe, GraduationCap, Languages,
  Layers, LayoutDashboard, Mail, Microscope, MousePointerClick, NotebookPen, PenTool, Plug,
  Plus, Presentation, Search, Sparkles, Table2, Terminal, Trash2, UserCheck, UserRound,
  Users, Wand2, Workflow, X, Zap,
} from 'lucide-vue-next'
import type { SubagentDef } from '@agentgo/features/extensions/subagentsModel'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import { categoriesOf, filterExperts, filterSkills, type ExpertCard, type SkillCard } from '../models/expertsModel'
import { skillAsk } from '../models/plusModel'
import { useExperts } from '../state/useExperts'
import { useComposer } from '../state/useComposer'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import PageTop from './PageTop'

type Tab = 'experts' | 'skills' | 'subagents'
type LucideIcon = typeof Sparkles

const ICON_MAP: Record<string, LucideIcon> = {
  BarChart3,
  BookOpen,
  BookOpenCheck,
  Briefcase,
  Bug,
  Calculator,
  Code2,
  Compass,
  Feather,
  FileSearch,
  FileText,
  GitPullRequest,
  Globe,
  GraduationCap,
  Languages,
  Layers,
  LayoutDashboard,
  Mail,
  Microscope,
  MousePointerClick,
  NotebookPen,
  PenTool,
  Plug,
  Presentation,
  Search,
  Sparkles,
  Table2,
  Terminal,
  UserCheck,
  Wand2,
  Workflow,
  Zap,
}

const TABS: Array<{ id: Tab; label: string; Icon: typeof Sparkles }> = [
  { id: 'experts', label: '专家', Icon: Sparkles },
  { id: 'skills', label: '技能', Icon: Wand2 },
  { id: 'subagents', label: '子智能体', Icon: Bot },
]

const BLURB: Record<Tab, string> = {
  experts: '专家是一种固定的工作方式，技能是一份写好的做法。选一个，让任务从一个更好的起点开始。',
  skills: '技能是一份写好的做法：任务需要的时候，我会自己按它来做。点一个，可以把它指定给下一个任务。',
  subagents: '子智能体是可独立委派或编排协同（Swarm）的专项角色，支持自定义提示词并发起多智能体协作讨论。',
}

export default defineComponent({
  name: 'MateExperts',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const composer = useComposer()
    const actions = useTaskActions(chat)
    const data = useExperts()

    const tab = ref<Tab>('experts')
    const category = ref('')
    const query = ref('')
    const subagents = ref<SubagentDef[]>([])
    const subLoaded = ref(false)
    const busySub = ref('')

    const subDlg = reactive({
      open: false,
      name: '',
      role: '',
      system_prompt: '',
      busy: false,
      error: '',
    })

    const swarmDlg = reactive({
      open: false,
      topic: '',
      selectedIds: [] as string[],
      busy: false,
      error: '',
    })

    const loadSubagents = async () => {
      try {
        const list = await wailsCall('ListSubagents', 100)
        subagents.value = Array.isArray(list) ? list : []
      } catch {
        subagents.value = []
      } finally {
        subLoaded.value = true
      }
    }

    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (subDlg.open && !subDlg.busy) subDlg.open = false
        if (swarmDlg.open && !swarmDlg.busy) swarmDlg.open = false
      }
    }

    onMounted(() => {
      void data.load()
      void loadSubagents()
      document.addEventListener('keydown', onKey)
    })
    onBeforeUnmount(() => document.removeEventListener('keydown', onKey))

    const tabs = computed(() => TABS)
    const counts = computed<Record<Tab, number>>(() => ({
      experts: data.state.experts.length,
      skills: data.state.skills.length,
      subagents: subagents.value.length,
    }))

    const chips = computed(() => categoriesOf(data.state.experts))
    const experts = computed(() => filterExperts(data.state.experts, category.value, query.value))
    const skills = computed(() => filterSkills(data.state.skills, query.value))
    const filteredSubagents = computed(() => {
      const q = query.value.trim().toLowerCase()
      if (!q) return subagents.value
      return subagents.value.filter(s =>
        s.name.toLowerCase().includes(q) ||
        (s.role || '').toLowerCase().includes(q) ||
        s.system_prompt.toLowerCase().includes(q),
      )
    })

    // Both go to the home screen: a task starts there, with the pick shown next to the input.
    const startWith = (e: ExpertCard) => {
      actions.startNew()
      mate.ui.expert = { id: e.id, name: e.name, starters: e.starters }
    }
    const useSkill = (s: SkillCard) => {
      actions.startNew()
      composer.fillText(skillAsk(s.ref, s.name))
    }

    const saveSubagent = async () => {
      if (subDlg.busy) return
      const name = subDlg.name.trim()
      const prompt = subDlg.system_prompt.trim()
      if (!name || !prompt) {
        subDlg.error = '请填写名称与角色系统提示词'
        return
      }
      if (subagents.value.some(s => s.name === name)) {
        subDlg.error = `子智能体「${name}」已存在`
        return
      }
      subDlg.busy = true
      subDlg.error = ''
      try {
        const res = await wailsCall('UpsertSubagent', JSON.stringify({
          name,
          role: subDlg.role.trim() || name,
          system_prompt: prompt,
          enabled: true,
        }))
        if (res?.success === false) {
          subDlg.error = String(res.error || '创建失败')
          return
        }
        subDlg.open = false
        notify.success(`已创建子智能体「${name}」`)
        await loadSubagents()
      } catch (e: any) {
        subDlg.error = String(e?.message || e)
      } finally {
        subDlg.busy = false
      }
    }

    const removeSubagent = async (s: SubagentDef) => {
      if (busySub.value) return
      const ok = await confirmDialog(`删除子智能体「${s.name}」？`, { title: `删除 ${s.name}`, okText: '删除', danger: true })
      if (!ok) return
      busySub.value = s.id
      try {
        const res = await wailsCall('DeleteSubagent', s.id)
        if (res?.success === false) notify.error(String(res.error || '删除失败'))
        else notify.success(`已删除「${s.name}」`)
        await loadSubagents()
      } catch (e: any) {
        notify.error(`删除失败：${e?.message || e}`)
      } finally {
        busySub.value = ''
      }
    }

    const openSwarm = () => {
      Object.assign(swarmDlg, {
        open: true,
        topic: '',
        selectedIds: subagents.value.filter(s => s.enabled).slice(0, 3).map(s => s.id),
        busy: false,
        error: '',
      })
    }

    const launchSwarm = async () => {
      if (swarmDlg.busy) return
      const topic = swarmDlg.topic.trim()
      if (!topic) {
        swarmDlg.error = '请输入需要多智能体协同讨论的议题或任务'
        return
      }
      if (swarmDlg.selectedIds.length === 0) {
        swarmDlg.error = '请至少选择 1 位参与协同的子智能体'
        return
      }
      swarmDlg.busy = true
      swarmDlg.error = ''
      try {
        const created = await wailsCall('NewSession', `协同：${topic.slice(0, 24)}`) as Record<string, any>
        const sid = String(created?.id || created?.session?.id || '')
        if (!sid) {
          swarmDlg.error = '无法创建协同会话'
          return
        }
        const res = await wailsCall('StartSwarmTask', sid, topic, JSON.stringify(swarmDlg.selectedIds))
        if (res?.success === false) {
          swarmDlg.error = String(res.error || '启动协同任务失败')
          return
        }
        swarmDlg.open = false
        await chat.loadSessions()
        await actions.open(sid)
        notify.success('多智能体协同任务已启动')
      } catch (e: any) {
        swarmDlg.error = String(e?.message || e)
      } finally {
        swarmDlg.busy = false
      }
    }

    const renderExpert = (e: ExpertCard) => {
      const Icon = ICON_MAP[e.icon] || Sparkles
      return (
        <button key={e.id} type="button" class="mt-expert" title={`用「${e.name}」开始一个新任务`} onClick={() => startWith(e)}>
          <span class={['mt-avatar', `t${e.tint}`]} aria-hidden="true">
            <Icon size={20} strokeWidth={1.85} />
          </span>
          <span class="mt-expert-body">
            <span class="mt-expert-name">
              <span class="mt-expert-title">{e.name}</span>
              {e.sourceLabel && <em class="mt-tag">{e.sourceLabel}</em>}
              <ArrowUpRight size={15} class="mt-expert-arrow" aria-hidden="true" />
            </span>
            <span class="mt-expert-sum">{e.summary}</span>
            <span class="mt-expert-meta">
              <span class="mt-tag soft">{e.categoryLabel}</span>
              {e.skillCount > 0 && (
                <span class="mt-expert-skills">
                  <Wand2 size={11} />
                  {e.skillCount} 项技能
                </span>
              )}
            </span>
          </span>
        </button>
      )
    }

    const renderSkill = (s: SkillCard) => {
      const Icon = ICON_MAP[s.icon] || Wand2
      return (
        <button key={s.id} type="button" class="mt-expert skill" title={`在新任务里用「${s.name}」`} onClick={() => useSkill(s)}>
          <span class={['mt-avatar', `t${s.tint}`]} aria-hidden="true">
            <Icon size={20} strokeWidth={1.85} />
          </span>
          <span class="mt-expert-body">
            <span class="mt-expert-name">
              <span class="mt-expert-title">{s.name}</span>
              {s.scopeLabel && <em class="mt-tag">{s.scopeLabel}</em>}
              <ArrowUpRight size={15} class="mt-expert-arrow" aria-hidden="true" />
            </span>
            <span class="mt-expert-sum">{s.description || '没有说明'}</span>
          </span>
        </button>
      )
    }

    const renderSubagent = (s: SubagentDef, idx: number) => (
      <article key={s.id} class="mt-ext-card">
        <div class="mt-ext-card-head">
          <div class="mt-ext-card-title">
            <span class={['mt-avatar', `t${idx % 6}`]} aria-hidden="true">
              <Bot size={19} strokeWidth={1.85} />
            </span>
            <div>
              <strong>{s.name}</strong>
              {s.role && <span class="mt-tag soft" style={{ marginLeft: '6px' }}>{s.role}</span>}
            </div>
          </div>
          <span class={['mt-pro-badge', s.enabled ? 'ok' : '']}>{s.enabled ? '就绪' : '停用'}</span>
        </div>
        <p class="mt-ext-desc">{s.system_prompt}</p>
        <div class="mt-ext-foot">
          <code class="mt-ext-id">{s.model_hint || '默认模型'}</code>
          <button
            type="button"
            class="mt-icon-btn danger"
            title="删除子智能体"
            aria-label={`删除 ${s.name}`}
            disabled={busySub.value === s.id}
            onClick={() => void removeSubagent(s)}
          >
            <Trash2 size={14} />
          </button>
        </div>
      </article>
    )

    const renderBody = () => {
      if (tab.value === 'subagents') {
        if (!subLoaded.value) return null
        return (
          <>
            <div class="mt-sub-actions">
              <button type="button" class="mt-btn lg" onClick={() => { Object.assign(subDlg, { open: true, name: '', role: '', system_prompt: '', error: '', busy: false }) }}>
                <Plus size={14} />新建子智能体
              </button>
              <button type="button" class="mt-btn primary lg" disabled={subagents.value.length === 0} onClick={openSwarm}>
                <Users size={14} />发起多智能体协同 (Swarm)
              </button>
            </div>
            {filteredSubagents.value.length === 0 ? (
              <div class="mt-empty wide"><Bot size={30} strokeWidth={1.5} /><p>还没有子智能体</p><span>点击上方「新建子智能体」定制专职智能体角色，或发起多智能体协同讨论。</span></div>
            ) : (
              <div class="mt-ext-grid">
                {filteredSubagents.value.map(renderSubagent)}
              </div>
            )}
          </>
        )
      }

      if (!data.state.loaded) return null
      if (data.state.failed) return <div class="mt-empty wide"><p>没能读取</p><span>专家和技能列表暂时读不出来，稍后再打开这个页面试试。</span></div>
      if (tab.value === 'experts') {
        if (data.state.experts.length === 0) return <div class="mt-empty wide"><UserRound size={30} strokeWidth={1.5} /><p>还没有专家</p><span>专家是一份写好的工作方式。放到专家文件夹里，这里就会出现。</span></div>
        return (
          <>
            <div class="mt-chips">
              {chips.value.map(c => (
                <button key={c.id || 'all'} type="button" class={['mt-chip', category.value === c.id && 'on']} onClick={() => { category.value = c.id }}>
                  {c.label}<em>{c.count}</em>
                </button>
              ))}
            </div>
            {experts.value.length === 0
              ? <div class="mt-empty wide"><span>没有找到相关的专家。</span></div>
              : <div class="mt-cards">{experts.value.map(renderExpert)}</div>}
            {data.state.warnings.length > 0 && <p class="mt-field-note">有 {data.state.warnings.length} 个专家文件没能读取，已跳过。</p>}
          </>
        )
      }
      if (data.state.skills.length === 0) return <div class="mt-empty wide"><Wand2 size={30} strokeWidth={1.5} /><p>还没有技能</p><span>技能是一份写好的做法，任务需要时我会自己用上。</span></div>
      return skills.value.length === 0
        ? <div class="mt-empty wide"><span>没有找到相关的技能。</span></div>
        : <div class="mt-cards">{skills.value.map(renderSkill)}</div>
    }

    const searchHint = computed(() =>
      tab.value === 'experts' ? '搜索专家' : tab.value === 'skills' ? '搜索技能' : '搜索子智能体',
    )

    return () => (
      <section class="mt-page">
        <PageTop />
        <div class="mt-page-scroll">
          <div class="mt-page-inner">
            <header class="mt-page-head">
              <div class="mt-page-title">
                <h1>专家、技能与协同</h1>
                <p>{BLURB[tab.value]}</p>
              </div>
            </header>

            <div class="mt-toolbar">
              <div class="mt-tabs" role="tablist">
                {tabs.value.map(({ id, label, Icon }) => (
                  <button key={id} type="button" role="tab" aria-selected={tab.value === id} class={['mt-tab', tab.value === id && 'active']} onClick={() => { tab.value = id }}>
                    <Icon size={14} />{label}<em>{counts.value[id]}</em>
                  </button>
                ))}
              </div>
              {/* The connectors panel has its own bar with a count and an add button, so no search sits up here. */}
              <label class="mt-page-search">
                <Search size={14} />
                <input value={query.value} placeholder={searchHint.value} aria-label="搜索" onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }} />
              </label>
            </div>

            {renderBody()}
          </div>
        </div>

        {/* Create Subagent Modal */}
        {subDlg.open && (
          <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget && !subDlg.busy) subDlg.open = false }}>
            <div class="mt-modal sm" role="dialog" aria-modal="true" aria-label="新建子智能体">
              <div class="mt-dlg-head">
                <h2>新建子智能体</h2>
                <button type="button" class="mt-modal-close" aria-label="关闭" disabled={subDlg.busy} onClick={() => { subDlg.open = false }}>
                  <X size={16} />
                </button>
              </div>
              <div class="mt-dlg-body">
                <label class="mt-field">
                  <span>名称</span>
                  <input value={subDlg.name} placeholder="例如：security_auditor" onInput={(e: Event) => { subDlg.name = (e.target as HTMLInputElement).value }} />
                </label>
                <label class="mt-field">
                  <span>职能头衔</span>
                  <input value={subDlg.role} placeholder="例如：安全审计员" onInput={(e: Event) => { subDlg.role = (e.target as HTMLInputElement).value }} />
                </label>
                <label class="mt-field">
                  <span>系统提示词</span>
                  <textarea rows={4} value={subDlg.system_prompt} placeholder="描述该子智能体的专长、分工与回答规范…" onInput={(e: Event) => { subDlg.system_prompt = (e.target as HTMLTextAreaElement).value }} />
                </label>
                {subDlg.error && <p class="mt-field-error">{subDlg.error}</p>}
              </div>
              <div class="mt-dlg-foot">
                <button type="button" class="mt-btn" disabled={subDlg.busy} onClick={() => { subDlg.open = false }}>取消</button>
                <button type="button" class="mt-btn primary" disabled={subDlg.busy} onClick={() => void saveSubagent()}>{subDlg.busy ? '保存中…' : '创建'}</button>
              </div>
            </div>
          </div>
        )}

        {/* Launch Swarm Modal */}
        {swarmDlg.open && (
          <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget && !swarmDlg.busy) swarmDlg.open = false }}>
            <div class="mt-modal sm" role="dialog" aria-modal="true" aria-label="发起多智能体协同">
              <div class="mt-dlg-head">
                <h2>发起多智能体协同 (Swarm)</h2>
                <button type="button" class="mt-modal-close" aria-label="关闭" disabled={swarmDlg.busy} onClick={() => { swarmDlg.open = false }}>
                  <X size={16} />
                </button>
              </div>
              <div class="mt-dlg-body">
                <label class="mt-field">
                  <span>协同议题 / 复杂目标</span>
                  <textarea rows={3} value={swarmDlg.topic} placeholder="例如：请从架构、安全与产品视角评估当前扩展体系的后续演进优先级" onInput={(e: Event) => { swarmDlg.topic = (e.target as HTMLTextAreaElement).value }} />
                </label>
                <div class="mt-export-pickers">
                  <div class="mt-export-group">
                    <span>选择参与角色（{swarmDlg.selectedIds.length} 已选）</span>
                    <div class="mt-chips">
                      {subagents.value.map(s => {
                        const on = swarmDlg.selectedIds.includes(s.id)
                        return (
                          <button
                            key={s.id}
                            type="button"
                            class={['mt-chip', on && 'on']}
                            onClick={() => {
                              const i = swarmDlg.selectedIds.indexOf(s.id)
                              if (i >= 0) swarmDlg.selectedIds.splice(i, 1)
                              else swarmDlg.selectedIds.push(s.id)
                            }}
                          >
                            {s.role || s.name}
                          </button>
                        )
                      })}
                    </div>
                  </div>
                </div>
                {swarmDlg.error && <p class="mt-field-error">{swarmDlg.error}</p>}
              </div>
              <div class="mt-dlg-foot">
                <button type="button" class="mt-btn" disabled={swarmDlg.busy} onClick={() => { swarmDlg.open = false }}>取消</button>
                <button type="button" class="mt-btn primary" disabled={swarmDlg.busy} onClick={() => void launchSwarm()}>{swarmDlg.busy ? '调度中…' : '立即发起协同'}</button>
              </div>
            </div>
          </div>
        )}
      </section>
    )
  },
})

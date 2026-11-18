// 专家与技能: two tabs. An expert is a way of working (rules plus skills) a task can start with; picking one opens
// the home screen with it chosen, and the first message binds it to the new task. A skill card only starts a sentence
// in the input: skills are used by the agent when a task calls for them. What connects the assistant to other software
// (MCP servers, chat apps) lives on the 连接器 page instead.
import { computed, defineComponent, onMounted, ref } from 'vue'
import { Search, Sparkles, UserRound, Wand2 } from 'lucide-vue-next'
import { categoriesOf, filterExperts, filterSkills, type ExpertCard, type SkillCard } from '../models/expertsModel'
import { skillAsk } from '../models/plusModel'
import { useExperts } from '../state/useExperts'
import { useComposer } from '../state/useComposer'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import PageTop from './PageTop'

type Tab = 'experts' | 'skills'

const TABS: Array<{ id: Tab; label: string; Icon: typeof Sparkles }> = [
  { id: 'experts', label: '专家', Icon: Sparkles },
  { id: 'skills', label: '技能', Icon: Wand2 },
]

const BLURB: Record<Tab, string> = {
  experts: '专家是一种固定的工作方式，技能是一份写好的做法。选一个，让任务从一个更好的起点开始。',
  skills: '技能是一份写好的做法：任务需要的时候，我会自己按它来做。点一个，可以把它指定给下一个任务。',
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

    onMounted(() => { void data.load() })

    const tabs = computed(() => TABS)
    const counts = computed<Record<Tab, number>>(() => ({
      experts: data.state.experts.length,
      skills: data.state.skills.length,
    }))

    const chips = computed(() => categoriesOf(data.state.experts))
    const experts = computed(() => filterExperts(data.state.experts, category.value, query.value))
    const skills = computed(() => filterSkills(data.state.skills, query.value))

    // Both go to the home screen: a task starts there, with the pick shown next to the input.
    const startWith = (e: ExpertCard) => {
      actions.startNew()
      mate.ui.expert = { id: e.id, name: e.name, starters: e.starters }
    }
    const useSkill = (s: SkillCard) => {
      actions.startNew()
      composer.fillText(skillAsk(s.ref, s.name))
    }

    const renderExpert = (e: ExpertCard) => (
      <button key={e.id} type="button" class="mt-expert" title={`用「${e.name}」开始一个新任务`} onClick={() => startWith(e)}>
        <span class={['mt-avatar', `t${e.tint}`]} aria-hidden="true">{e.initial}</span>
        <span class="mt-expert-body">
          <span class="mt-expert-name">
            <span class="mt-expert-title">{e.name}</span>
            {e.sourceLabel && <em class="mt-tag">{e.sourceLabel}</em>}
          </span>
          <span class="mt-expert-sum">{e.summary}</span>
          <span class="mt-expert-meta">
            <span class="mt-tag soft">{e.categoryLabel}</span>
            {e.skillCount > 0 && <span>{e.skillCount} 项技能</span>}
          </span>
        </span>
      </button>
    )

    const renderSkill = (s: SkillCard) => (
      <button key={s.id} type="button" class="mt-expert skill" title={`在新任务里用「${s.name}」`} onClick={() => useSkill(s)}>
        <span class="mt-avatar t0" aria-hidden="true"><Wand2 size={19} /></span>
        <span class="mt-expert-body">
          <span class="mt-expert-name">
            <span class="mt-expert-title">{s.name}</span>
            {s.scopeLabel && <em class="mt-tag">{s.scopeLabel}</em>}
          </span>
          <span class="mt-expert-sum">{s.description || '没有说明'}</span>
        </span>
      </button>
    )

    const renderBody = () => {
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

    const searchHint = computed(() => (tab.value === 'experts' ? '搜索专家' : '搜索技能'))

    return () => (
      <section class="mt-page">
        <PageTop />
        <div class="mt-page-scroll">
          <div class="mt-page-inner">
            <header class="mt-page-head">
              <div class="mt-page-title">
                <h1>专家与技能</h1>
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
      </section>
    )
  },
})

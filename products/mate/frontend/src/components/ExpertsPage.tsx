// 专家与技能: three tabs. An expert is a way of working (rules plus skills) a task can start with; picking one opens
// the home screen with it chosen, and the first message binds it to the new task. A skill card only starts a sentence
// in the input: skills are used by the agent when a task calls for them. 应用 (connectors, MCP servers) is the third
// tab: they have their own cards and dialog, and no separate page of their own, so everything an assistant can be
// given lives in one place.
import { computed, defineComponent, onMounted, ref } from 'vue'
import { Plug, Search, Sparkles, UserRound, Wand2 } from 'lucide-vue-next'
import { categoriesOf, filterExperts, filterSkills, type ExpertCard, type SkillCard } from '../models/expertsModel'
import { skillAsk } from '../models/plusModel'
import { featureOn } from '../product'
import { useConnectors } from '../state/useConnectors'
import { useExperts } from '../state/useExperts'
import { useComposer } from '../state/useComposer'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import ConnectorsPanel from './ConnectorsPanel'
import PageTop from './PageTop'

type Tab = 'experts' | 'skills' | 'apps'

const TABS: Array<{ id: Tab; label: string; Icon: typeof Sparkles }> = [
  { id: 'experts', label: '专家', Icon: Sparkles },
  { id: 'skills', label: '技能', Icon: Wand2 },
  { id: 'apps', label: '应用', Icon: Plug },
]

const BLURB: Record<Tab, string> = {
  experts: '专家是一种固定的工作方式，技能是一份写好的做法，应用是别的软件和服务的功能。选一个，让任务从一个更好的起点开始。',
  skills: '技能是一份写好的做法：任务需要的时候，我会自己按它来做。点一个，可以把它指定给下一个任务。',
  apps: '接上别的软件或服务（笔记、日程、数据库……），我在任务里就能用上它的功能。',
}

export default defineComponent({
  name: 'MateExperts',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const composer = useComposer()
    const actions = useTaskActions(chat)
    const data = useExperts()
    const connectors = useConnectors()

    const tab = ref<Tab>('experts')
    const category = ref('')
    const query = ref('')

    onMounted(() => {
      void data.load()
      // The tab shows how many are connected, so the list is fetched even while another tab is open.
      if (featureOn('connectors')) void connectors.load()
    })

    const tabs = computed(() => TABS.filter(t => t.id !== 'apps' || featureOn('connectors')))
    const counts = computed<Record<Tab, number>>(() => ({
      experts: data.state.experts.length,
      skills: data.state.skills.length,
      apps: connectors.state.list?.connectors.length ?? 0,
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
      if (tab.value === 'apps') return <ConnectorsPanel />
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

    const searchHint = computed(() => (tab.value === 'experts' ? '搜索专家' : tab.value === 'skills' ? '搜索技能' : '搜索应用'))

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
              {/* 应用 has its own search and its own 添加 button under the banner: the list, its counts and the switch
                  all come from the connectors store, so its search lives with them instead of up here. */}
              {tab.value !== 'apps' && (
                <label class="mt-page-search">
                  <Search size={14} />
                  <input value={query.value} placeholder={searchHint.value} aria-label="搜索" onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }} />
                </label>
              )}
            </div>

            {renderBody()}
          </div>
        </div>
      </section>
    )
  },
})

// 连接器: everything that connects the assistant to software outside this window, in three tabs.
//   应用      other programs and services through MCP: notes, calendars, databases, …
//   聊天软件   the assistant inside WeChat, WeCom, DingTalk, Feishu, Telegram, Discord
//   自建程序   small programs the assistant wrote for you and keeps running on this computer
// They are kept apart because they answer different questions — 应用 adds abilities, 聊天软件 changes where you
// talk to it, 自建程序 is what the assistant made for you — but they belong on one page: each is "something
// outside the chat, plugged in here".
import { computed, defineComponent, onMounted, ref } from 'vue'
import { Blocks, MessagesSquare, Plug } from 'lucide-vue-next'
import { featureOn } from '../product'
import { useChannels } from '../state/useChannels'
import { useConnectors } from '../state/useConnectors'
import { usePrograms } from '../state/usePrograms'
import ChannelsPanel from './ChannelsPanel'
import ConnectorsPanel from './ConnectorsPanel'
import PageTop from './PageTop'
import ProgramsPanel from './ProgramsPanel'

type Tab = 'apps' | 'chat' | 'programs'

const TABS: Array<{ id: Tab; label: string; Icon: typeof Plug; blurb: string; feature: string }> = [
  {
    id: 'apps', label: '应用', Icon: Plug, feature: 'connectors',
    blurb: '接上别的软件或服务（笔记、日程、数据库……），我在任务里就能用上它的功能。',
  },
  {
    id: 'chat', label: '聊天软件', Icon: MessagesSquare, feature: 'channels',
    blurb: '把助手接进微信、企业微信、钉钉、飞书：在手机上直接发消息给它，需要你确认的操作也在聊天里批准。',
  },
  {
    id: 'programs', label: '自建程序', Icon: Blocks, feature: 'programs',
    blurb: '助理为你写的本地小程序。它们在这台电脑上运行，启动前会先让你看清它要运行什么。',
  },
]

export default defineComponent({
  name: 'MateConnectors',
  setup() {
    const connectors = useConnectors()
    const channels = useChannels()
    const programs = usePrograms()
    const tab = ref<Tab>('apps')

    // The counts are shown on the tab bar, so every list is fetched as soon as the page opens.
    onMounted(() => {
      if (featureOn('connectors')) void connectors.load()
      if (featureOn('channels')) void channels.load()
      if (featureOn('programs')) void programs.load()
    })

    const tabs = computed(() => TABS.filter(t => featureOn(t.feature)))
    const counts = computed<Record<Tab, number>>(() => ({
      apps: connectors.state.list?.connectors.length ?? 0,
      chat: channels.state.status?.channels?.length ?? 0,
      programs: programs.state.list.length,
    }))

    // A page with one tab on is just that page: do not show a tab bar with a single choice.
    const shown = computed<Tab>(() => {
      if (tabs.value.length <= 1) return tabs.value[0]?.id ?? 'apps'
      return tabs.value.some(t => t.id === tab.value) ? tab.value : tabs.value[0].id
    })
    const current = computed(() => TABS.find(t => t.id === shown.value) ?? TABS[0])

    return () => (
      <section class="mt-page">
        <PageTop />
        <div class="mt-page-scroll">
          <div class="mt-page-inner">
            <header class="mt-page-head">
              <div class="mt-page-title">
                <h1>连接器</h1>
                <p>{current.value.blurb}</p>
              </div>
            </header>

            {tabs.value.length > 1 && (
              <div class="mt-toolbar">
                <div class="mt-tabs" role="tablist" aria-label="连接器的分类">
                  {tabs.value.map(({ id, label, Icon }) => (
                    <button key={id} type="button" role="tab" aria-selected={shown.value === id} class={['mt-tab', shown.value === id && 'active']} onClick={() => { tab.value = id }}>
                      <Icon size={14} />{label}<em>{counts.value[id]}</em>
                    </button>
                  ))}
                </div>
              </div>
            )}

            {shown.value === 'chat' ? <ChannelsPanel /> : shown.value === 'programs' ? <ProgramsPanel /> : <ConnectorsPanel />}
          </div>
        </div>
      </section>
    )
  },
})

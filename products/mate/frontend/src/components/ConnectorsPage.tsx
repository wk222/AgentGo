// 连接器: everything that connects the assistant to software outside this window, in two tabs.
//   应用      other programs and services through MCP: notes, calendars, databases, …
//   聊天软件   the assistant inside WeChat, WeCom, DingTalk, Feishu, Telegram, Discord
// The two are kept apart because they answer different questions — 应用 adds abilities, 聊天软件 changes where you
// talk to it — but they belong on one page: both are "something outside, plugged in here".
import { computed, defineComponent, onMounted, ref } from 'vue'
import { MessagesSquare, Plug } from 'lucide-vue-next'
import { featureOn } from '../product'
import { useChannels } from '../state/useChannels'
import { useConnectors } from '../state/useConnectors'
import ChannelsPanel from './ChannelsPanel'
import ConnectorsPanel from './ConnectorsPanel'
import PageTop from './PageTop'

type Tab = 'apps' | 'chat'

const TABS: Array<{ id: Tab; label: string; Icon: typeof Plug; blurb: string }> = [
  {
    id: 'apps', label: '应用', Icon: Plug,
    blurb: '接上别的软件或服务（笔记、日程、数据库……），我在任务里就能用上它的功能。',
  },
  {
    id: 'chat', label: '聊天软件', Icon: MessagesSquare,
    blurb: '把助手接进微信、企业微信、钉钉、飞书：在手机上直接发消息给它，需要你确认的操作也在聊天里批准。',
  },
]

export default defineComponent({
  name: 'MateConnectors',
  setup() {
    const connectors = useConnectors()
    const channels = useChannels()
    const tab = ref<Tab>('apps')

    // Both counts are shown on the tab bar, so both lists are fetched as soon as the page opens.
    onMounted(() => {
      if (featureOn('connectors')) void connectors.load()
      if (featureOn('channels')) void channels.load()
    })

    const tabs = computed(() => TABS.filter(t => (t.id === 'apps' ? featureOn('connectors') : featureOn('channels'))))
    const counts = computed<Record<Tab, number>>(() => ({
      apps: connectors.state.list?.connectors.length ?? 0,
      chat: channels.state.status?.channels?.length ?? 0,
    }))
    const current = computed(() => TABS.find(t => t.id === tab.value) ?? TABS[0])

    // A page with one tab off is just the other page: do not show a tab bar with a single choice.
    const shown = computed<Tab>(() => (tabs.value.length <= 1 ? (tabs.value[0]?.id ?? 'apps') : tab.value))

    return () => (
      <section class="mt-page">
        <PageTop />
        <div class="mt-page-scroll">
          <div class="mt-page-inner">
            <header class="mt-page-head">
              <div class="mt-page-title">
                <h1>连接器</h1>
                <p>{(TABS.find(t => t.id === shown.value) ?? current.value).blurb}</p>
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

            {shown.value === 'chat' ? <ChannelsPanel /> : <ConnectorsPanel />}
          </div>
        </div>
      </section>
    )
  },
})

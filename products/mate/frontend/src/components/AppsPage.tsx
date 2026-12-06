// 微应用 (Agent Application): gallery of AI-built interactive micro-apps & local app tools,
// with sidebar pinning, quick non-UI invoke modal, and inline full-pane InnerAppHost runner.
import { computed, defineAsyncComponent, defineComponent, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import {
  ArrowLeft, ExternalLink, LayoutGrid, PanelLeft, Pin, PinOff, Play, RefreshCw, Search, Sparkles, X,
} from 'lucide-vue-next'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import { loadGeneratedPages, pinnedPages, togglePinnedPage } from '@agentgo/stores/generatedPages'
import {
  APP_IDEAS, appKindLabel, countAppTabs, filterApps, normalizeApps, type AgentAppCard, type AppTab,
} from '../models/appsModel'
import { useComposer } from '../state/useComposer'
import { useMateChat, useTaskActions } from '../state/mateChat'
import { useMate } from '../state/useMate'
import PageTop from './PageTop'

const LazyInnerAppHost = defineAsyncComponent(() => import('@agentgo/features/extensions/InnerAppHost'))

const TABS: Array<{ id: AppTab; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'ui', label: '交互界面' },
  { id: 'pinned', label: '已固定' },
]

function formatInvokeOutput(res: any): string {
  if (!res || typeof res !== 'object') return ''
  const out = res.output ?? res.result ?? res
  if (typeof out === 'string') return out
  try {
    return JSON.stringify(out, null, 2)
  } catch {
    return String(out)
  }
}

export default defineComponent({
  name: 'MateAppsPage',
  setup() {
    const mate = useMate()
    const chat = useMateChat()
    const actions = useTaskActions(chat)
    const composer = useComposer()

    const list = ref<AgentAppCard[]>([])
    const loaded = ref(false)
    const tab = ref<AppTab>('all')
    const query = ref('')
    const refreshToken = ref(0)

    const invokeDlg = reactive({
      open: false,
      app: null as AgentAppCard | null,
      input: '',
      running: false,
      output: '',
      error: '',
    })

    const load = async () => {
      try {
        const raw = await wailsCall('ListInnerApps', 200)
        list.value = normalizeApps(raw)
        void loadGeneratedPages()
      } catch (e: any) {
        notify.error(`读取微应用失败：${e?.message || e}`)
      } finally {
        loaded.value = true
      }
    }

    onMounted(() => {
      void load()
      document.addEventListener('keydown', onKey)
    })
    onBeforeUnmount(() => document.removeEventListener('keydown', onKey))

    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape' && invokeDlg.open && !e.defaultPrevented) invokeDlg.open = false
    }

    const activeName = computed(() => mate.ui.activeApp)
    const activeApp = computed(() => list.value.find(a => a.name === activeName.value) || null)
    const counts = computed(() => countAppTabs(list.value, pinnedPages.value))
    const shown = computed(() => filterApps(list.value, tab.value, pinnedPages.value, query.value))

    const askPartnerBuild = (promptText?: string) => {
      actions.startNew()
      composer.fillText(
        promptText || '请帮我做一个交互式微应用（Inner App）：告诉我需要哪几项功能、页面有哪些操作区，确认后直接生成并注册给我试用。',
      )
    }

    const sendFromApp = (text: string) => {
      actions.startNew()
      composer.fillText(text)
    }

    const openWindow = async (name: string) => {
      try {
        await wailsCall('OpenInnerAppWindow', name)
      } catch (e: any) {
        notify.error(`无法打开独立窗口：${e?.message || e}`)
      }
    }

    const openInvoke = (app: AgentAppCard) => {
      Object.assign(invokeDlg, { open: true, app, input: '', running: false, output: '', error: '' })
    }

    const submitInvoke = async () => {
      if (!invokeDlg.app || invokeDlg.running) return
      invokeDlg.running = true
      invokeDlg.error = ''
      invokeDlg.output = ''
      try {
        const res = await wailsCall('InvokeInnerApp', invokeDlg.app.name, invokeDlg.input, '')
        if (res?.success === false) {
          invokeDlg.error = String(res.error || '运行失败')
        } else {
          invokeDlg.output = formatInvokeOutput(res) || '运行完成'
        }
      } catch (e: any) {
        invokeDlg.error = `运行失败：${e?.message || e}`
      } finally {
        invokeDlg.running = false
      }
    }

    const renderCard = (app: AgentAppCard, idx: number) => {
      const pinned = pinnedPages.value.includes(app.name)
      const tint = idx % 6
      return (
        <article key={app.name} class={['mt-app-card', !app.enabled && 'off']}>
          <div class="mt-app-card-top">
            <span class={['mt-avatar', `t${tint}`]} aria-hidden="true">{app.displayName.slice(0, 1).toUpperCase()}</span>
            <div class="mt-app-card-title">
              <h3 title={app.displayName}>{app.displayName}</h3>
              <div class="mt-app-card-tags">
                <span class={['mt-tag', !app.hasUI && 'soft']}>{appKindLabel(app)}</span>
                {app.actionCount > 0 && <span class="mt-tag soft">{app.actionCount} 个能力</span>}
                {!app.enabled && <span class="mt-tag soft">已停用</span>}
              </div>
            </div>
            <button
              type="button"
              class={['mt-icon-btn', pinned && 'on']}
              title={pinned ? '取消固定到侧栏' : '固定到侧栏'}
              aria-label={pinned ? '取消固定到侧栏' : '固定到侧栏'}
              aria-pressed={pinned}
              onClick={() => togglePinnedPage(app.name)}
            >
              {pinned ? <PinOff size={14} /> : <Pin size={14} />}
            </button>
          </div>
          <p class="mt-app-card-desc" title={app.description}>{app.description || '搭档生成的本地小应用，点击即可打开或运行。'}</p>
          <footer class="mt-app-card-foot">
            {app.hasUI ? (
              <button type="button" class="mt-btn primary" disabled={!app.enabled} onClick={() => mate.openApp(app.name)}>
                <Play size={12} />打开应用
              </button>
            ) : (
              <button type="button" class="mt-btn primary" disabled={!app.enabled} onClick={() => openInvoke(app)}>
                <Play size={12} />运行
              </button>
            )}
            {app.hasUI && (
              <button type="button" class="mt-link-btn" onClick={() => void openWindow(app.name)}>
                <ExternalLink size={12} />独立窗口
              </button>
            )}
          </footer>
        </article>
      )
    }

    const renderEmpty = () => (
      <div class="mt-empty wide">
        <LayoutGrid size={30} strokeWidth={1.5} />
        <p>{tab.value === 'all' ? '还没有微应用' : tab.value === 'pinned' ? '还没有固定到侧栏的微应用' : '还没有带界面的交互微应用'}</p>
        <span>把常用工具做成一个交互小页面（看板、核对表、收集表单……），做完以后随点随用。你可以从下面挑一个让搭档帮你做：</span>
        <div class="mt-chips center">
          {APP_IDEAS.map(idea => (
            <button key={idea.id} type="button" class="mt-chip" title={idea.desc} onClick={() => askPartnerBuild(idea.prompt)}>
              {idea.title}
            </button>
          ))}
        </div>
      </div>
    )

    const renderInvokeDialog = () => (
      <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget) invokeDlg.open = false }}>
        <div class="mt-modal sm" role="dialog" aria-modal="true" aria-label="运行微应用">
          <header class="mt-dlg-head">
            <h2>运行「{invokeDlg.app?.displayName}」</h2>
            <button type="button" class="mt-icon-btn" title="关闭 (Esc)" aria-label="关闭" onClick={() => { invokeDlg.open = false }}>
              <X size={17} />
            </button>
          </header>
          <div class="mt-dlg-body">
            <label class="mt-field">
              <span>输入参数（可选）</span>
              <textarea
                rows={4}
                value={invokeDlg.input}
                placeholder="填写要传给应用处理的内容"
                onInput={(e: Event) => { invokeDlg.input = (e.target as HTMLTextAreaElement).value }}
              />
            </label>
            {invokeDlg.error && <p class="mt-field-error" role="alert">{invokeDlg.error}</p>}
            {invokeDlg.output && <pre class="mt-wf-output">{invokeDlg.output}</pre>}
          </div>
          <footer class="mt-dlg-foot">
            <button type="button" class="mt-btn lg" onClick={() => { invokeDlg.open = false }}>关闭</button>
            <button type="button" class="mt-btn primary lg" disabled={invokeDlg.running} onClick={() => void submitInvoke()}>
              {invokeDlg.running ? '运行中…' : '执行'}
            </button>
          </footer>
        </div>
      </div>
    )

    return () => {
      if (activeName.value) {
        const name = activeName.value
        const title = activeApp.value?.displayName || name
        const pinned = pinnedPages.value.includes(name)
        return (
          <section class="mt-page">
            <header class="mt-app-bar">
              {!mate.ui.sidebarOpen && (
                <button type="button" class="mt-icon-btn" title="展开侧栏 (Ctrl+B)" aria-label="展开侧栏" onClick={mate.toggleSidebar}>
                  <PanelLeft size={17} />
                </button>
              )}
              <button type="button" class="mt-btn" onClick={mate.closeApp}>
                <ArrowLeft size={13} />返回微应用
              </button>
              <strong title={activeApp.value?.description || title}>{title}</strong>
              <div class="mt-app-bar-actions">
                <button
                  type="button"
                  class={['mt-icon-btn', pinned && 'on']}
                  title={pinned ? '取消固定到侧栏' : '固定到侧栏'}
                  aria-label={pinned ? '取消固定到侧栏' : '固定到侧栏'}
                  onClick={() => togglePinnedPage(name)}
                >
                  {pinned ? <PinOff size={15} /> : <Pin size={15} />}
                </button>
                <button
                  type="button"
                  class="mt-icon-btn"
                  title="重新加载"
                  aria-label="重新加载"
                  onClick={() => { refreshToken.value += 1 }}
                >
                  <RefreshCw size={15} />
                </button>
                <button type="button" class="mt-btn" onClick={() => void openWindow(name)}>
                  <ExternalLink size={13} />独立窗口
                </button>
              </div>
            </header>
            <div class="mt-app-host">
              <LazyInnerAppHost
                appName={name}
                title={title}
                refreshToken={refreshToken.value}
                onSendToAgent={sendFromApp}
              />
            </div>
          </section>
        )
      }

      return (
        <section class="mt-page">
          <PageTop />
          <div class="mt-page-scroll">
            <div class="mt-page-inner">
              <header class="mt-page-head">
                <div class="mt-page-title">
                  <h1>微应用</h1>
                  <p>助理为你定制的交互式小应用，做好后随时点开直接用，也能固定到左侧边栏。</p>
                </div>
                <div class="mt-page-actions">
                  <button type="button" class="mt-btn lg" onClick={() => void load()}>
                    <RefreshCw size={14} />刷新
                  </button>
                  <button type="button" class="mt-btn primary lg" onClick={() => askPartnerBuild()}>
                    <Sparkles size={14} />让搭档做一个
                  </button>
                </div>
              </header>

              {list.value.length > 0 && (
                <div class="mt-toolbar">
                  <div class="mt-tabs" role="tablist" aria-label="微应用分类">
                    {TABS.map(t => (
                      <button
                        key={t.id}
                        type="button"
                        role="tab"
                        aria-selected={tab.value === t.id}
                        class={['mt-tab', tab.value === t.id && 'active']}
                        onClick={() => { tab.value = t.id }}
                      >
                        {t.label}<em>{counts.value[t.id]}</em>
                      </button>
                    ))}
                  </div>
                  <label class="mt-page-search">
                    <Search size={14} />
                    <input
                      value={query.value}
                      placeholder="搜索微应用"
                      aria-label="搜索微应用"
                      onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }}
                    />
                  </label>
                </div>
              )}

              {!loaded.value ? null : shown.value.length === 0 ? renderEmpty() : (
                <div class="mt-cards">{shown.value.map(renderCard)}</div>
              )}
            </div>
          </div>
          {invokeDlg.open && renderInvokeDialog()}
        </section>
      )
    }
  },
})

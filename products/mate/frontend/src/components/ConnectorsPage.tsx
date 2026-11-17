// Connectors: other programs and services the assistant can use (notes, calendars, databases, ...), through MCP.
// A card per connector says whether it is connected and what it offers; a switch pauses it; a dialog adds and edits.
// The ones added here are saved on this computer and reconnect at every start. Ones that came from a workspace file or
// from the assistant itself are listed too, read-only. What a connector's actions may do is up to the confirmation
// style chosen in settings, so the page says so plainly instead of promising more.
import { computed, defineComponent, onMounted, ref } from 'vue'
import { Copy, LoaderCircle, Plug, Plus, RefreshCw, Search, ShieldAlert, TriangleAlert } from 'lucide-vue-next'
import { copyToClipboard } from '@agentgo/shared/clipboard'
import { notify } from '@agentgo/shared/ui/notify'
import type { MCPConnector } from '@agentgo/shared/ipc/types'
import {
  BANNER_NOTE, KIND_LABEL, OTHER_SOURCE_NOTE, configProblem, connectedCount, filterConnectors, friendlyError, startHint, statusOf, toolPreview, transportLabel,
  whereOf,
} from '../models/connectorsModel'
import { useConnectors } from '../state/useConnectors'
import ConnectorDialog from './ConnectorDialog'
import PageTop from './PageTop'

export default defineComponent({
  name: 'MateConnectors',
  setup() {
    const connectors = useConnectors()
    const { state } = connectors
    /** The dialog: null = shut, '' = adding a new one, otherwise the name of the one being edited. */
    const dialog = ref<string | null>(null)
    const query = ref('')

    onMounted(() => { void connectors.load() })

    const all = computed(() => state.list?.connectors ?? [])
    const shown = computed(() => filterConnectors(all.value, query.value))
    const connected = computed(() => connectedCount(all.value))
    const editing = computed(() => (dialog.value ? all.value.find(c => c.name === dialog.value && c.source === 'user') : undefined))
    const readOnly = computed(() => Boolean(state.list?.problem))

    const flip = async (c: MCPConnector) => {
      const problem = await connectors.toggle(c)
      if (problem) notify.error(`${c.name}：${friendlyError(problem, c.kind)}`)
      else notify.success(c.enabled ? `${c.name} 已停用` : `${c.name} 已连接`)
    }

    const retry = async (c: MCPConnector) => {
      const problem = await connectors.retry(c)
      if (problem) notify.error(`${c.name}：${friendlyError(problem, c.kind)}`)
      else notify.success(`${c.name} 已连接`)
    }

    const copyPath = async (path: string) => {
      if (await copyToClipboard(path)) notify.success('已复制配置文件位置')
      else notify.error('无法写入剪贴板，请手动选中后复制')
    }

    const renderCard = (c: MCPConnector) => {
      const st = statusOf(c)
      const mine = c.source === 'user'
      const tools = toolPreview(c.tools)
      const transport = transportLabel(c)
      return (
        <article key={c.name} class={['mt-chan', 'mt-conn', mine && !c.enabled && 'off']}>
          <div class="mt-chan-top">
            <span class="mt-chan-mark" aria-hidden="true">{c.name.slice(0, 1).toUpperCase()}</span>
            <div class="mt-chan-title">
              <h3>{c.name}</h3>
              {c.description && <p>{c.description}</p>}
            </div>
            {mine && (
              <button
                type="button"
                role="switch"
                aria-checked={c.enabled}
                aria-label={c.enabled ? `停用${c.name}` : `启用${c.name}`}
                class={['mt-switch', c.enabled && 'on']}
                disabled={state.busy !== '' || readOnly.value}
                onClick={() => { void flip(c) }}
              >
                <span />
              </button>
            )}
          </div>
          <p class="mt-conn-where">
            <em class="mt-tag soft">{KIND_LABEL[c.kind]}</em>
            {transport && <em class="mt-tag soft">{transport}</em>}
            <code title={c.kind === 'local' ? '运行的程序' : '服务地址'}>{whereOf(c) || '—'}</code>
          </p>
          <p class={['mt-chan-state', st.tone]}>
            <i class="mt-chan-dot" aria-hidden="true" />
            <span>{st.text}</span>
          </p>
          {c.error && <p class="mt-conn-reason" role="status">{friendlyError(c.error, c.kind)}</p>}
          {startHint(c) && <p class="mt-conn-hint">{startHint(c)}</p>}
          {tools.shown.length > 0 && (
            <ul class="mt-conn-tools" aria-label="它提供的工具">
              {tools.shown.map(t => <li key={t}><code>{t}</code></li>)}
              {tools.more > 0 && <li class="more">还有 {tools.more} 个</li>}
            </ul>
          )}
          <footer class="mt-chan-foot">
            {mine ? (
              <>
                {c.enabled && !c.connected && (
                  <button type="button" class="mt-btn" disabled={state.busy !== '' || readOnly.value} onClick={() => { void retry(c) }}>
                    {state.busy === `toggle:${c.name}` ? <LoaderCircle size={14} class="mt-spin" /> : <RefreshCw size={14} />}重新连接
                  </button>
                )}
                <button type="button" class="mt-btn" disabled={readOnly.value} onClick={() => { dialog.value = c.name }}>设置</button>
              </>
            ) : (
              <span class="mt-conn-ro">{OTHER_SOURCE_NOTE}</span>
            )}
          </footer>
        </article>
      )
    }

    const renderEmpty = () => (
      <div class="mt-empty wide">
        <Plug size={30} strokeWidth={1.5} />
        <p>还没有连接器</p>
        <span>连接器像一个“功能插座”：接上别的软件或服务，我在任务里就能用上它的功能。</span>
        <button type="button" class="mt-btn primary lg" disabled={readOnly.value} onClick={() => { dialog.value = '' }}><Plus size={15} />添加连接器</button>
      </div>
    )

    const renderBody = () => {
      const list = state.list
      if (!state.loaded) {
        return <div class="mt-empty wide"><LoaderCircle class="mt-spin" size={22} /><span>正在读取……</span></div>
      }
      if (!list) {
        return (
          <div class="mt-empty wide">
            <Plug size={30} strokeWidth={1.5} />
            <p>没能读到连接器的设置</p>
            <span>{state.error}</span>
            <button type="button" class="mt-btn lg" onClick={() => { void connectors.load() }}>重试</button>
          </div>
        )
      }
      return (
        <>
          {list.problem && (
            <div class="mt-chan-banner bad" role="alert">
              <TriangleAlert size={16} />
              <p>连接器的配置文件读不了：{configProblem(list.problem)}为免覆盖它，这里暂时不能修改；请先处理这个文件（位置在页面下方）。</p>
            </div>
          )}
          <div class="mt-chan-banner">
            <ShieldAlert size={16} />
            <p>{BANNER_NOTE}</p>
          </div>
          {all.value.length === 0 ? renderEmpty() : shown.value.length === 0
            ? <div class="mt-empty wide"><span>没有找到相关的连接器。</span></div>
            : <div class="mt-cards first">{shown.value.map(renderCard)}</div>}
          {list.config_path && (
            <p class="mt-chan-path mt-conn-path">
              在这里添加的连接器保存在 <code>{list.config_path}</code>
              <button type="button" class="mt-icon-btn" title="复制位置" aria-label="复制配置文件位置" onClick={() => { void copyPath(list.config_path) }}><Copy size={13} /></button>
              。访问口令和环境变量的值只存在这台电脑上，界面不会再显示。
            </p>
          )}
        </>
      )
    }

    return () => (
      <section class="mt-page">
        <PageTop />
        <div class="mt-page-scroll">
          <div class="mt-page-inner">
            <header class="mt-page-head">
              <div class="mt-page-title">
                <h1>连接器</h1>
                <p>
                  让我用上其他软件和服务里的功能，比如查笔记、读日程、查数据库。
                  {connected.value > 0 && <em class="mt-chan-count">已连接 {connected.value} 个</em>}
                </p>
              </div>
              <div class="mt-page-actions">
                <button type="button" class="mt-btn primary lg" disabled={!state.loaded || !state.list || readOnly.value} onClick={() => { dialog.value = '' }}>
                  <Plus size={15} />添加连接器
                </button>
              </div>
            </header>
            {all.value.length > 3 && (
              <label class="mt-page-search mt-conn-search">
                <Search size={14} />
                <input value={query.value} placeholder="搜索连接器" aria-label="搜索连接器" onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }} />
              </label>
            )}
            {renderBody()}
          </div>
        </div>
        {dialog.value !== null && (dialog.value === '' || editing.value) && (
          <ConnectorDialog
            key={dialog.value || 'new'}
            connector={dialog.value === '' ? undefined : editing.value}
            taken={all.value.map(c => c.name)}
            onClose={() => { dialog.value = null }}
          />
        )}
      </section>
    )
  },
})

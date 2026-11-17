// Chat apps: a card per platform (WeChat, WeCom, DingTalk, Feishu, ...) saying whether the bot is connected and who may
// use it, a switch to pause it, and a dialog to set it up. The engine side is internal/im (channels.yml); a bot lets
// people in a chat app ask this computer's assistant to work, so the page leads with who is allowed, never the reverse.
import { computed, defineComponent, onBeforeUnmount, onMounted, ref } from 'vue'
import { Copy, LoaderCircle, MessagesSquare, RefreshCw, ShieldAlert, TriangleAlert } from 'lucide-vue-next'
import { copyToClipboard } from '@agentgo/shared/clipboard'
import { notify } from '@agentgo/shared/ui/notify'
import type { IMPlatform } from '@agentgo/shared/ipc/types'
import {
  COMMANDS, SAFETY_NOTE, blurbOf, channelOf, connectedCount, friendlyProblem, labelOf, markOf, orderPlatforms, statusOf,
} from '../models/channelsModel'
import { useChannels } from '../state/useChannels'
import ChannelDialog from './ChannelDialog'
import PageTop from './PageTop'

export default defineComponent({
  name: 'MateChannels',
  setup() {
    const channels = useChannels()
    const { state } = channels
    const open = ref('')

    onMounted(() => { void channels.load() })
    onBeforeUnmount(channels.stopPolling)

    const platforms = computed(() => orderPlatforms(state.status?.platforms))
    const connected = computed(() => connectedCount(platforms.value, state.status?.channels))
    const opened = computed(() => platforms.value.find(p => p.id === open.value))

    const flip = async (p: IMPlatform) => {
      const c = channelOf(state.status?.channels, p.id)
      if (!c) return
      const problem = await channels.toggle(c)
      if (problem) notify.error(`${labelOf(p)}：${friendlyProblem(p, problem)}`)
      else notify.success(c.enabled ? `${labelOf(p)} 已暂停` : `${labelOf(p)} 已启用`)
    }

    const reconnect = async () => {
      const problem = await channels.reload()
      if (problem) notify.error(problem)
      else notify.success('已重新连接')
    }

    const copyPath = async (path: string) => {
      if (await copyToClipboard(path)) notify.success('已复制配置文件位置')
      else notify.error('无法写入剪贴板，请手动选中后复制')
    }

    const renderCard = (p: IMPlatform) => {
      const c = channelOf(state.status?.channels, p.id)
      const st = statusOf(p, c)
      return (
        <article key={p.id} class={['mt-chan', c && !c.enabled && 'off']}>
          <div class="mt-chan-top">
            <span class="mt-chan-mark" aria-hidden="true">{markOf(p)}</span>
            <div class="mt-chan-title">
              <h3>{labelOf(p)}</h3>
              <p>{blurbOf(p)}</p>
            </div>
            {c && (
              <button
                type="button"
                role="switch"
                aria-checked={c.enabled}
                aria-label={c.enabled ? `暂停${labelOf(p)}` : `启用${labelOf(p)}`}
                class={['mt-switch', c.enabled && 'on']}
                disabled={state.busy !== ''}
                onClick={() => { void flip(p) }}
              >
                <span />
              </button>
            )}
          </div>
          <p class={['mt-chan-state', st.tone]}>
            <i class="mt-chan-dot" aria-hidden="true" />
            <span>{st.text}</span>
          </p>
          <footer class="mt-chan-foot">
            <button type="button" class={['mt-btn', !c && 'primary']} onClick={() => { open.value = p.id }}>{c ? '设置' : '去连接'}</button>
          </footer>
        </article>
      )
    }

    const renderBody = () => {
      const status = state.status
      if (!state.loaded) {
        return <div class="mt-empty wide"><LoaderCircle class="mt-spin" size={22} /><span>正在读取……</span></div>
      }
      if (!status) {
        return (
          <div class="mt-empty wide">
            <MessagesSquare size={30} strokeWidth={1.5} />
            <p>没能读到聊天软件的设置</p>
            <span>{state.error}</span>
            <button type="button" class="mt-btn lg" onClick={() => { void channels.load() }}>重试</button>
          </div>
        )
      }
      return (
        <>
          {status.disabled && (
            <div class="mt-chan-banner warn" role="status">
              <TriangleAlert size={16} />
              <p>{status.disabled_reason}</p>
            </div>
          )}
          {status.error && (
            <div class="mt-chan-banner bad" role="alert">
              <TriangleAlert size={16} />
              <p>{status.error}</p>
            </div>
          )}
          <div class="mt-chan-banner">
            <ShieldAlert size={16} />
            <p>{SAFETY_NOTE}</p>
          </div>
          <div class="mt-cards first">{platforms.value.map(renderCard)}</div>
          <section class="mt-chan-guide" aria-label="在聊天里怎么用">
            <h2>在聊天里怎么用</h2>
            <p>直接发消息就是交代任务；助手需要你确认时，会在聊天里问你。也可以发这些命令：</p>
            <div class="mt-chan-cmds">
              {COMMANDS.map(c => <span key={c.cmd}><code>{c.cmd}</code>{c.text}</span>)}
            </div>
            {status.config_path && (
              <p class="mt-chan-path">
                配置保存在 <code>{status.config_path}</code>
                <button type="button" class="mt-icon-btn" title="复制位置" aria-label="复制配置文件位置" onClick={() => { void copyPath(status.config_path) }}><Copy size={13} /></button>
                。密钥只存在这台电脑上，界面不会再显示。
              </p>
            )}
          </section>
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
                <h1>聊天软件</h1>
                <p>
                  把助手接进微信、企业微信、钉钉、飞书：在手机上直接发消息给它，需要你确认的操作也在聊天里批准。
                  {connected.value > 0 && <em class="mt-chan-count">已连接 {connected.value} 个</em>}
                </p>
              </div>
              <div class="mt-page-actions">
                <button type="button" class="mt-btn lg" disabled={state.busy !== '' || !state.loaded || !state.status} onClick={() => { void reconnect() }}>
                  {state.busy === 'reload' ? <LoaderCircle size={14} class="mt-spin" /> : <RefreshCw size={14} />}重新连接
                </button>
              </div>
            </header>
            {renderBody()}
          </div>
        </div>
        {opened.value && (
          <ChannelDialog
            key={opened.value.id}
            platform={opened.value}
            channel={channelOf(state.status?.channels, opened.value.id)}
            onClose={() => { open.value = '' }}
          />
        )}
      </section>
    )
  },
})

// The dialog that sets one chat app up: the platform's own fields (secrets are never shown back), who may use the
// bot, whether it is on, and for WeChat the scan. Opening a bot to everyone is asked about before it is saved.
import { computed, defineComponent, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch, type PropType } from 'vue'
import { LoaderCircle, QrCode, X } from 'lucide-vue-next'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import { formatAllowFrom, loginActive, loginText, parseAllowFrom } from '@agentgo/features/settings/imModel'
import type { IMChannel, IMField, IMPlatform } from '@agentgo/shared/ipc/types'
import {
  ALLOW_ALL_CONFIRM, buildRequest, draftOf, friendlyProblem, isDirty, labelOf, notesOf, safeQr, type Draft,
} from '../models/channelsModel'
import { useChannels } from '../state/useChannels'

export default defineComponent({
  name: 'MateChannelDialog',
  props: {
    platform: { type: Object as PropType<IMPlatform>, required: true },
    channel: { type: Object as PropType<IMChannel | undefined>, default: undefined },
    onClose: { type: Function as PropType<() => void>, required: true },
  },
  setup(props) {
    const channels = useChannels()
    const { state } = channels
    const root = ref<HTMLElement | null>(null)
    const draft = reactive<Draft>(draftOf(props.platform, props.channel))
    const allowText = ref(formatAllowFrom(draft.allowList))
    const error = ref('')

    const label = computed(() => labelOf(props.platform))
    const busy = computed(() => state.busy !== '')
    const saving = computed(() => state.busy === `save:${props.platform.id}`)
    const current = computed<Draft>(() => ({
      enabled: draft.enabled,
      allowAll: draft.allowAll,
      allowList: parseAllowFrom(allowText.value),
      values: draft.values,
    }))
    const dirty = computed(() => isDirty(props.platform, props.channel, current.value))
    const notes = computed(() => notesOf(props.platform, props.channel, current.value))

    // A scan that finishes writes the channel (and the person who scanned) on the engine's side; take that in, so
    // saving afterwards does not put the old, empty list back.
    watch(() => props.channel, () => {
      if (!props.platform.qr_login) return
      Object.assign(draft, draftOf(props.platform, props.channel))
      allowText.value = formatAllowFrom(draft.allowList)
    })

    const close = () => {
      void channels.endLogin()
      props.onClose()
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) close()
    }
    onMounted(() => {
      document.addEventListener('keydown', onKey)
      void nextTick(() => root.value?.querySelector<HTMLElement>('input:not([type=checkbox]), textarea')?.focus())
    })
    onBeforeUnmount(() => {
      document.removeEventListener('keydown', onKey)
      void channels.endLogin()
    })

    const submit = async () => {
      if (busy.value) return
      const d = current.value
      const c = props.channel
      // Newly opening the bot to everyone: ask once. Leaving it as it already was needs no new question.
      if (d.allowAll && d.enabled && !(c?.enabled && c.allow_all)) {
        const ok = await confirmDialog(ALLOW_ALL_CONFIRM.message, {
          title: ALLOW_ALL_CONFIRM.title, okText: ALLOW_ALL_CONFIRM.okText, cancelText: ALLOW_ALL_CONFIRM.cancelText, danger: true,
        })
        if (!ok) return
      }
      error.value = ''
      const problem = await channels.save(buildRequest(props.platform, d))
      if (problem) {
        error.value = friendlyProblem(props.platform, problem)
        return
      }
      notify.success(`${label.value} 已保存`)
      close()
    }

    const removeIt = async () => {
      if (busy.value) return
      const ok = await confirmDialog(`${label.value} 的配置会被删除：机器人会断开，保存的密钥也会一并删除。`, {
        title: '删除这个连接？', okText: '删除', danger: true,
      })
      if (!ok) return
      const problem = await channels.remove(props.platform.id)
      if (problem) {
        error.value = problem
        return
      }
      notify.success(`${label.value} 已删除`)
      close()
    }

    const renderField = (f: IMField) => {
      const stored = props.channel?.secrets_set?.[f.key] === true
      return (
        <label class="mt-field" key={f.key}>
          <span>{f.label}{f.secret && stored && <em class="mt-field-sub">已填写，留空保持不变</em>}</span>
          <input
            type={f.secret ? 'password' : 'text'}
            autocomplete={f.secret ? 'new-password' : 'off'}
            spellcheck={false}
            placeholder={f.secret && stored ? '••••••••' : ''}
            value={draft.values[f.key] ?? ''}
            onInput={(e: Event) => { draft.values[f.key] = (e.target as HTMLInputElement).value }}
          />
          {f.hint && <small>{f.hint}</small>}
        </label>
      )
    }

    const renderScan = () => {
      const login = state.login
      const qr = safeQr(login.qr_data_url)
      const loggedIn = props.channel?.logged_in === true
      return (
        <div class="mt-chan-login">
          <div class="mt-chan-login-head">
            <div class="mt-chan-login-title">
              <b>微信登录</b>
              <em class={['mt-tag', !loggedIn && 'soft']}>{loggedIn ? '已登录' : '未登录'}</em>
            </div>
            {loginActive(login)
              ? <button type="button" class="mt-btn" onClick={() => { void channels.cancelLogin() }}>取消</button>
              : <button type="button" class="mt-btn" onClick={() => { void channels.startLogin() }}><QrCode size={14} />{loggedIn ? '重新扫码' : '扫码登录'}</button>}
          </div>
          {login.status !== 'idle' && (
            <div class={['mt-chan-login-state', login.status]} role="status">
              {loginActive(login) && qr && <img class="mt-chan-qr" src={qr} alt="微信登录二维码" />}
              <span>{loginText(login)}{login.status === 'done' && login.user_id ? `（只允许这个微信号：${login.user_id}）` : ''}</span>
            </div>
          )}
        </div>
      )
    }

    return () => {
      const p = props.platform
      const c = props.channel
      return (
        <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget && !dirty.value) close() }}>
          <div ref={root} class="mt-modal sm mt-chan-dlg" role="dialog" aria-modal="true" aria-label={`连接${label.value}`}>
            <header class="mt-dlg-head">
              <h2>{label.value}</h2>
              <button type="button" class="mt-icon-btn" title="关闭 (Esc)" aria-label="关闭" onClick={close}>
                <X size={17} />
              </button>
            </header>
            <div class="mt-dlg-body">
              {p.help && <p class="mt-chan-help">{p.help}</p>}
              {(p.fields ?? []).map(renderField)}
              {p.qr_login && renderScan()}
              <label class="mt-field">
                <span>允许使用的人<em class="mt-field-sub">用户 ID，一行一个，也可以用逗号隔开</em></span>
                <textarea
                  rows={3}
                  spellcheck={false}
                  value={allowText.value}
                  placeholder={p.qr_login ? '扫码登录的微信号会自动加进来，也可以再填其他人的 ID' : '每行一个用户 ID'}
                  onInput={(e: Event) => { allowText.value = (e.target as HTMLTextAreaElement).value }}
                />
              </label>
              <label class="mt-check">
                <input type="checkbox" checked={draft.allowAll} onChange={(e: Event) => { draft.allowAll = (e.target as HTMLInputElement).checked }} />
                <span><b>任何人都能用</b><em>有风险：谁找到这个机器人，谁就能使唤它</em></span>
              </label>
              <div class="mt-chan-row">
                <div class="mt-chan-row-text"><b>启用这个机器人</b><span>关掉后配置会保留，但不再连接。</span></div>
                <button
                  type="button"
                  role="switch"
                  aria-checked={draft.enabled}
                  aria-label="启用这个机器人"
                  class={['mt-switch', draft.enabled && 'on']}
                  onClick={() => { draft.enabled = !draft.enabled }}
                >
                  <span />
                </button>
              </div>
              {notes.value.map(n => <p key={n.tone} class={['mt-chan-note', n.tone]} role={n.tone === 'danger' ? 'alert' : 'status'}>{n.text}</p>)}
              {error.value && <p class="mt-field-error" role="alert">{error.value}</p>}
            </div>
            <footer class="mt-dlg-foot">
              <div>
                {c && <button type="button" class="mt-btn danger lg" disabled={busy.value} onClick={() => { void removeIt() }}>删除</button>}
              </div>
              <div>
                <button type="button" class="mt-btn lg" onClick={close}>取消</button>
                <button type="button" class="mt-btn primary lg" disabled={busy.value || (c !== undefined && !dirty.value)} onClick={() => { void submit() }}>
                  {saving.value && <LoaderCircle size={14} class="mt-spin" />}{saving.value ? '正在连接…' : '保存并连接'}
                </button>
              </div>
            </footer>
          </div>
        </div>
      )
    }
  },
})

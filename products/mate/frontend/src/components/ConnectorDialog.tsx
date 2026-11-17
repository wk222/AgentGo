// The dialog that adds or edits one connector: a web address (with an optional access token) or a program on this
// computer (arguments, environment variables). Secrets are never shown back: an empty token or value keeps the saved
// one. Saving connects first and saves only if that worked; "test" tries the same settings without saving anything.
import { computed, defineComponent, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch, type PropType } from 'vue'
import { Globe, LoaderCircle, Plus, Terminal, X } from 'lucide-vue-next'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import type { MCPConnector } from '@agentgo/shared/ipc/types'
import {
  KIND_NOTE, buildRequest, draftOf, friendlyError, isDirty, newEnvRow, problemOf, testText, type Draft, type Kind,
} from '../models/connectorsModel'
import { useConnectors } from '../state/useConnectors'

const TRANSPORTS = [
  { id: '', label: '自动识别', hint: '推荐' },
  { id: 'http', label: 'HTTP', hint: 'Streamable HTTP' },
  { id: 'sse', label: 'SSE', hint: '' },
]

export default defineComponent({
  name: 'MateConnectorDialog',
  props: {
    /** The connector being edited; absent when adding a new one. */
    connector: { type: Object as PropType<MCPConnector | undefined>, default: undefined },
    /** Names already in use, for the add form. */
    taken: { type: Array as PropType<string[]>, default: () => [] },
    onClose: { type: Function as PropType<() => void>, required: true },
  },
  setup(props) {
    const connectors = useConnectors()
    const { state } = connectors
    const root = ref<HTMLElement | null>(null)
    const creating = props.connector === undefined
    const draft = reactive<Draft>(draftOf(props.connector))
    const error = ref('')
    const result = ref<null | { ok: boolean; text: string }>(null)

    const busy = computed(() => state.busy !== '')
    const saving = computed(() => state.busy === `save:${draft.name.trim()}`)
    const testing = computed(() => state.busy === 'test')
    const dirty = computed(() => isDirty(props.connector, draft))
    const hasAddress = computed(() => !creating && props.connector?.kind === 'remote' && draft.kind === 'remote')
    const problem = computed(() => problemOf(draft, { create: creating, taken: props.taken, hasAddress: hasAddress.value }))

    // A trial result is about the settings it was run with; once they change it no longer says anything.
    watch(draft, () => { result.value = null }, { deep: true })

    const close = () => props.onClose()
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) close()
    }
    onMounted(() => {
      document.addEventListener('keydown', onKey)
      void nextTick(() => root.value?.querySelector<HTMLElement>('input:not([type=checkbox])')?.focus())
    })
    onBeforeUnmount(() => document.removeEventListener('keydown', onKey))

    const submit = async () => {
      if (busy.value) return
      if (problem.value) { error.value = problem.value; return }
      error.value = ''
      result.value = null
      const req = buildRequest(draft, creating)
      const why = await connectors.save(req)
      if (why) {
        error.value = friendlyError(why, draft.kind)
        return
      }
      notify.success(req.enabled ? `${req.name} 已连接` : `${req.name} 已保存`)
      close()
    }

    const runTest = async () => {
      if (busy.value) return
      if (problem.value) { error.value = problem.value; return }
      error.value = ''
      result.value = null
      result.value = testText(await connectors.test(buildRequest(draft, creating)), draft.kind)
    }

    const removeIt = async () => {
      const c = props.connector
      if (!c || busy.value) return
      const ok = await confirmDialog(`“${c.name}”会被断开并删除，保存的访问口令和环境变量也会一并删除。`, {
        title: '删除这个连接器？', okText: '删除', danger: true,
      })
      if (!ok) return
      const why = await connectors.remove(c.name)
      if (why) {
        error.value = friendlyError(why, c.kind)
        return
      }
      notify.success(`${c.name} 已删除`)
      close()
    }

    // The props every text box here shares: show the value, write typing back, and never "correct" a command or a key.
    const text = (get: () => string, set: (v: string) => void) => ({
      value: get(),
      onInput: (e: Event) => set((e.target as HTMLInputElement).value),
      spellcheck: false,
    })

    const renderKinds = () => (
      <div class="mt-field">
        <span>连接方式</span>
        <div class="mt-conn-kinds" role="radiogroup" aria-label="连接方式">
          {(['remote', 'local'] as Kind[]).map(k => (
            <button
              key={k}
              type="button"
              role="radio"
              aria-checked={draft.kind === k}
              class={['mt-conn-kind', draft.kind === k && 'on']}
              onClick={() => { draft.kind = k }}
            >
              {k === 'remote' ? <Globe size={17} /> : <Terminal size={17} />}
              <b>{k === 'remote' ? '网址' : '本机程序'}</b>
              <em>{k === 'remote' ? '别人提供的在线服务，填一个地址' : '在这台电脑上运行的程序'}</em>
            </button>
          ))}
        </div>
      </div>
    )

    const renderRemote = () => {
      const c = props.connector
      const tokenSaved = c?.token_set === true && !draft.clearToken
      return (
        <>
          <label class="mt-field">
            <span>服务地址{hasAddress.value && <em class="mt-field-sub">留空沿用已保存的地址</em>}</span>
            <input
              type="text"
              autocomplete="off"
              placeholder={hasAddress.value ? (c?.address || '已保存') : 'https://example.com/mcp'}
              {...text(() => draft.url, v => { draft.url = v })}
            />
            <small>填对方给你的 MCP 地址，通常以 /mcp 或 /sse 结尾。</small>
          </label>
          <label class="mt-field">
            <span>访问口令（可选）{tokenSaved && <em class="mt-field-sub">已填写，留空保持不变</em>}</span>
            <input
              type="password"
              autocomplete="new-password"
              placeholder={tokenSaved ? '••••••••' : '对方给你的 Token'}
              {...text(() => draft.token, v => { draft.token = v })}
            />
            <small>会以 “Authorization: Bearer …” 的方式发给对方。</small>
          </label>
          {c?.token_set === true && (
            <label class="mt-check">
              <input type="checkbox" checked={draft.clearToken} onChange={(e: Event) => { draft.clearToken = (e.target as HTMLInputElement).checked }} />
              <span><b>清除已保存的口令</b><em>对方已经不需要口令时选这个</em></span>
            </label>
          )}
        </>
      )
    }

    // How to talk to the address. "Work it out" is right nearly always, so it is tucked away unless it was chosen.
    const advanced = ref(draft.transport !== '')
    const renderTransport = () => (
      <details class="mt-conn-adv" open={advanced.value} onToggle={(e: Event) => { advanced.value = (e.target as HTMLDetailsElement).open }}>
        <summary>高级：通信方式</summary>
        <div class="mt-chips" role="radiogroup" aria-label="通信方式">
          {TRANSPORTS.map(t => (
            <button key={t.id} type="button" role="radio" aria-checked={draft.transport === t.id} class={['mt-chip', draft.transport === t.id && 'on']} onClick={() => { draft.transport = t.id }}>
              {t.label}{t.hint && <em>{t.hint}</em>}
            </button>
          ))}
        </div>
        <small>一般不用改。只有对方明确说明只支持其中一种时才需要选。</small>
      </details>
    )

    const renderEnv = () => (
      <div class="mt-field">
        <span>环境变量（可选）<em class="mt-field-sub">有些程序要靠它拿到密钥</em></span>
        {draft.env.length > 0 && (
          <ul class="mt-conn-env">
            {draft.env.map(r => (
              <li key={r.id}>
                <input
                  type="text"
                  aria-label="变量名"
                  placeholder="变量名，如 API_KEY"
                  autocomplete="off"
                  {...text(() => r.key, v => { r.key = v })}
                />
                <input
                  type="password"
                  aria-label={`${r.key || '变量'}的值`}
                  autocomplete="new-password"
                  placeholder={r.saved ? '已填写，留空保持不变' : '值'}
                  {...text(() => r.value, v => { r.value = v })}
                />
                <button type="button" class="mt-icon-btn" title="删除这一行" aria-label="删除这一行" onClick={() => { draft.env = draft.env.filter(x => x.id !== r.id) }}>
                  <X size={15} />
                </button>
              </li>
            ))}
          </ul>
        )}
        <div><button type="button" class="mt-btn" onClick={() => { draft.env.push(newEnvRow()) }}><Plus size={14} />添加一个变量</button></div>
      </div>
    )

    const renderLocal = () => (
      <>
        <label class="mt-field">
          <span>要运行的程序</span>
          <input type="text" autocomplete="off" placeholder="如 npx、uvx、node，或程序的完整路径" {...text(() => draft.command, v => { draft.command = v })} />
        </label>
        <label class="mt-field">
          <span>参数（可选）<em class="mt-field-sub">每行一个</em></span>
          <textarea
            rows={3}
            placeholder={'-y\n@modelcontextprotocol/server-filesystem\nD:\\Documents'}
            value={draft.argsText}
            spellcheck={false}
            onInput={(e: Event) => { draft.argsText = (e.target as HTMLTextAreaElement).value }}
          />
        </label>
        {renderEnv()}
      </>
    )

    return () => {
      const c = props.connector
      const title = creating ? '添加连接器' : c?.name ?? ''
      return (
        <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget && !dirty.value) close() }}>
          <div ref={root} class="mt-modal sm mt-chan-dlg mt-conn-dlg" role="dialog" aria-modal="true" aria-label={title}>
            <header class="mt-dlg-head">
              <h2>{title}</h2>
              <button type="button" class="mt-icon-btn" title="关闭 (Esc)" aria-label="关闭" onClick={close}>
                <X size={17} />
              </button>
            </header>
            <div class="mt-dlg-body">
              {creating && renderKinds()}
              {creating && (
                <label class="mt-field">
                  <span>名称<em class="mt-field-sub">英文字母、数字、下划线、短横线</em></span>
                  <input type="text" autocomplete="off" maxlength={40} placeholder="如 notes" {...text(() => draft.name, v => { draft.name = v })} />
                </label>
              )}
              {draft.kind === 'remote' ? renderRemote() : renderLocal()}
              <label class="mt-field">
                <span>说明（可选）</span>
                <input type="text" autocomplete="off" maxlength={200} placeholder="这个连接器是做什么的" {...text(() => draft.description, v => { draft.description = v })} />
              </label>
              {draft.kind === 'remote' && renderTransport()}
              <div class="mt-chan-row">
                <div class="mt-chan-row-text"><b>{creating ? '保存后马上连接' : '启用这个连接器'}</b><span>关掉后设置会保留，但不再连接。</span></div>
                <button
                  type="button"
                  role="switch"
                  aria-checked={draft.enabled}
                  aria-label="启用这个连接器"
                  class={['mt-switch', draft.enabled && 'on']}
                  onClick={() => { draft.enabled = !draft.enabled }}
                >
                  <span />
                </button>
              </div>
              <p class="mt-chan-note warn">{KIND_NOTE[draft.kind]}</p>
              {result.value && (
                <p class={['mt-conn-test', result.value.ok ? 'ok' : 'bad']} role="status">{result.value.text}</p>
              )}
              {error.value && (
                <p class="mt-field-error" role="alert">
                  {error.value}
                  {!creating && <span class="mt-conn-kept">没有保存，原来的设置和连接都没有动。</span>}
                </p>
              )}
            </div>
            <footer class="mt-dlg-foot">
              <div>
                {c && <button type="button" class="mt-btn danger lg" disabled={busy.value} onClick={() => { void removeIt() }}>删除</button>}
              </div>
              <div>
                <button type="button" class="mt-btn lg" disabled={busy.value} onClick={() => { void runTest() }}>
                  {testing.value && <LoaderCircle size={14} class="mt-spin" />}{testing.value ? '正在试连…' : '测试连接'}
                </button>
                <button type="button" class="mt-btn lg" onClick={close}>取消</button>
                <button type="button" class="mt-btn primary lg" disabled={busy.value || (!creating && !dirty.value)} onClick={() => { void submit() }}>
                  {saving.value && <LoaderCircle size={14} class="mt-spin" />}
                  {saving.value ? (draft.enabled ? '正在连接…' : '正在保存…') : (draft.enabled ? '保存并连接' : '保存')}
                </button>
              </div>
            </footer>
          </div>
        </div>
      )
    }
  },
})

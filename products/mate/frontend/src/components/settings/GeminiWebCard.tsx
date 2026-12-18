import { defineComponent, onMounted, reactive, ref } from 'vue'
import { extensionCall, registerDirectMethod } from '@agentgo/shared/wails'
import { confirmDialog } from '@agentgo/shared/ui/notify'
import { SetCard, SetNote } from './atoms'

registerDirectMethod('ExtensionCall', 120000)

interface WebModel { id: string; label: string }
interface WebDiagnostics {
  ready: boolean
  title?: string
  origin?: string
  editorFound: boolean
  signIn: boolean
  menuFound: boolean
  sendFound: boolean
  options: number
  responses: number
  stopVisible: boolean
  errorText?: string
  counts?: Record<string, number>
}
interface WebResult {
  ok: boolean
  error?: string
  enabled?: boolean
  ready?: boolean
  connected?: boolean
  busy?: boolean
  model?: string
  models?: WebModel[]
  message?: string
  diagnostics?: WebDiagnostics
}

const DEFAULT_MODEL = 'gemini-web-default'

export default defineComponent({
  name: 'MateGeminiWebCard',
  emits: ['connected'],
  setup(_, { emit }) {
    const installed = ref(false)
    const running = ref(false)
    const busy = ref('')
    const problem = ref('')
    const note = ref('')
    const selected = ref(DEFAULT_MODEL)
    const models = ref<WebModel[]>([])
    const diagnostics = ref<WebDiagnostics | null>(null)
    const state = reactive({ enabled: false, ready: false, connected: false, busy: false, model: DEFAULT_MODEL })

    const call = (action: string, payload: object = {}) =>
      extensionCall<WebResult>('ExtensionCall', 120000, 'geminiweb', action, JSON.stringify(payload))

    const refresh = async (action = 'status') => {
      const result = await call(action)
      if (!result.ok) throw new Error(result.error || '无法读取 Gemini Web 状态')
      Object.assign(state, result)
      if (result.models) models.value = result.models
      if (result.model) selected.value = result.model
    }

    const act = async (action: string) => {
      if (busy.value) return
      if (action === 'disable' || action === 'logout') {
        const accepted = await confirmDialog(
          action === 'logout'
            ? '清除 Gemini 扩展独立浏览器中的本地 Google 登录态，并停用连接？不会影响日常浏览器或其他设备。进行中的请求会中断，之后需要另选模型。'
            : '停用 Gemini Web 连接？进行中的请求会中断。现有模型配置不会自动替换，请随后选择其他模型服务。',
          { title: action === 'logout' ? '清除本地登录态' : '停用 Gemini Web', okText: '确认', cancelText: '取消', danger: true },
        )
        if (!accepted) return
      }
      busy.value = action
      problem.value = ''
      note.value = ''
      try {
        const result = await call(action, action === 'connect' ? { model: selected.value } : {})
        if (!result.ok) throw new Error(result.error || '操作失败')
        await refresh()
        if (action === 'models') models.value = result.models || []
        if (action === 'diagnose') {
          diagnostics.value = result.diagnostics || null
          note.value = '页面诊断已更新。'
        } else if (action === 'connect') {
          note.value = '已连接；接下来的任务会使用 Gemini 网页。'
          emit('connected')
        } else if (action === 'login') {
          note.value = '请在弹出的独立浏览器窗口完成 Google 登录，确认能进入 Gemini 对话后关闭该窗口，再点击「刷新状态」接入受控浏览器。'
        } else if (result.message) note.value = result.message
      } catch (e) {
        problem.value = String((e as Error)?.message || e)
      } finally {
        busy.value = ''
      }
    }

    const refreshStatus = async () => {
      busy.value = 'status'
      problem.value = ''
      try { await refresh('refresh') }
      catch (e) { problem.value = String((e as Error)?.message || e) }
      finally { busy.value = '' }
    }

    onMounted(async () => {
      try {
        const entries = await extensionCall<Array<{ id: string; running: boolean }>>('ListExtensions', 15000)
        const entry = entries.find(item => item.id === 'geminiweb')
        installed.value = !!entry
        running.value = !!entry?.running
        if (entry?.running) await refresh()
      } catch (e) {
        problem.value = String((e as Error)?.message || e)
      }
    })

    return () => installed.value && (
      <SetCard title="Gemini 网页" hint="实验性可选扩展 · 原生 Go · 使用 Google 账号的网页权限，不是官方 API 额度">
        {!running.value ? <SetNote tone="warn">扩展已包含在构建中，但本次运行未启动。请检查扩展设置及 AGENTGO_EXT_GEMINIWEB。</SetNote> : <>
          <div class="mt-conn">
            <div class="mt-conn-main">
              <strong>{state.connected ? '已连接到 AgentGo' : state.ready ? '网页登录可用，尚未连接' : state.enabled ? '等待登录或刷新状态' : '未启用'}</strong>
              <span>{state.busy ? '正在处理网页请求' : '登录态仅保存在独立的本地浏览器资料中'}</span>
            </div>
            <button type="button" class="mt-btn" disabled={!!busy.value} onClick={() => void refreshStatus()}>刷新状态</button>
          </div>
          <p class="mt-set-sub">完整任务内容会发送给 Gemini 网页，并可能进入 Google 对话历史。连续回合会复用同一网页会话，标签过期时回退为完整重放；工具调用仍是文本协议模拟，失败时会做一次格式修复重试。可用模型和额度以账号网页为准，这里只注册保守的上下文估计。</p>
          <div class="mt-set-actions">
            <button type="button" class="mt-btn" disabled={!!busy.value || state.busy} onClick={() => void act('login')}>
              {busy.value === 'login' ? '打开中…' : '打开 Google 登录窗口'}
            </button>
            <button type="button" class="mt-btn" disabled={!!busy.value || !state.ready || state.busy} onClick={() => void act('models')}>刷新网页模型</button>
            <button type="button" class="mt-btn" disabled={!!busy.value || !state.enabled} onClick={() => void act('diagnose')}>
              {busy.value === 'diagnose' ? '诊断中…' : '页面诊断'}
            </button>
          </div>
          {diagnostics.value && <p class="mt-set-sub">
            诊断：{diagnostics.value.ready ? '网页已就绪' : '网页未就绪'} · 输入框 {diagnostics.value.editorFound ? '已找到' : '未找到'} · 模型菜单 {diagnostics.value.menuFound ? '已找到' : '未找到'} · 发送按钮 {diagnostics.value.sendFound ? '已找到' : '未找到'} · 停止按钮 {diagnostics.value.stopVisible ? '可见' : '不可见'} · 回答节点 {diagnostics.value.responses}
            {diagnostics.value.errorText ? ` · 错误提示：${diagnostics.value.errorText}` : ''}
          </p>}
          <label class="mt-field">
            <span>网页模型<em class="mt-field-hint">从当前账号菜单读取，不保证所有套餐都能使用</em></span>
            <select value={selected.value} disabled={!!busy.value || state.busy} onChange={(e: Event) => { selected.value = (e.target as HTMLSelectElement).value }}>
              <option value={DEFAULT_MODEL}>网页当前模型（不强制切换）</option>
              {selected.value !== DEFAULT_MODEL && !models.value.some(m => m.id === selected.value) && <option value={selected.value}>{selected.value}（待刷新验证）</option>}
              {models.value.map(m => <option key={m.id} value={m.id}>{m.label}</option>)}
            </select>
          </label>
          <div class="mt-set-actions">
            <button type="button" class="mt-btn primary" disabled={!!busy.value || !state.ready || state.busy} onClick={() => void act('connect')}>
              {busy.value === 'connect' ? '连接中…' : '连接此模型'}
            </button>
            <button type="button" class="mt-btn" disabled={!!busy.value || !state.enabled} onClick={() => void act('disable')}>停用</button>
            <button type="button" class="mt-btn" disabled={!!busy.value} onClick={() => void act('logout')}>清除本地登录态</button>
          </div>
        </>}
        {problem.value && <SetNote tone="err">{problem.value}</SetNote>}
        {note.value && <SetNote>{note.value}</SetNote>}
      </SetCard>
    )
  },
})

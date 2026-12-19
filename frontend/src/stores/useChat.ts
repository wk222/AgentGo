import { ref, reactive, computed, shallowRef, nextTick } from 'vue'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { RuntimeClient, type RuntimeEvent } from '../shared/runtime-client'
import {
  wailsCall,
  wailsCallRaw,
  wailsCallUrgent,
  wailsCallWithTimeout,
  wailsEvents,
  waitForWailsEvents,
  onRuntimeStatus,
  resetIpcQueue,
} from '../shared/wails'
import { setupEventsWhenReady, type EventsChannel, type EventsReadyHandle } from '../shared/ipc/events-ready'
import { notify } from '../shared/ui/notify'
import type { SessionSearchHit } from '../shared/ipc/types'
import { forkNotice, forkedId } from './forkModel'
import { checkpointWarning, rowMeta, tagStartedCheckpoint } from './turnCheckpointModel'
import { projectToolToStage } from './agentBridge'
import { retryStatusLine } from '../features/chat/retryNotice'
import {
  createRun, runBadge, sameConversation, isPlaceholderMessage,
  type SessionRun, type RunBadge,
} from './chatRun'
import { takesRunEvent } from './runEventGate'

marked.use({ breaks: true, gfm: true })

export interface Session {
  id?: string
  session_id?: string
  title?: string
  name?: string
  model?: string
  message_count?: number
  messageCount?: number
  updated?: string
  updated_at?: string
  /** 分叉出来的对话才有，见 features/chat/forkModel。 */
  parent_id?: string
  parent_title?: string
  parent_gone?: boolean
  /** 这条对话以哪位专家的身份工作（ListSessions 带出）；没有专家时不出现。 */
  expert_id?: string
  /** 这条对话属于哪个项目（ListSessions 带出）；没有归属时不出现。 */
  project_id?: string
  project_root?: string
  project_name?: string
}

export interface Message {
  role: 'user' | 'assistant' | 'system'
  type: 'text' | 'aui' | 'approval' | 'tool_call' | 'question' | 'reasoning'
  content?: string
  html?: string
  streaming?: boolean
  component?: string
  surface?: string
  data?: any
  interactId?: string
  resolved?: boolean
  approval_id?: string
  toolName?: string
  arguments?: string
  status?: string
  patch?: {
    kind?: string
    files?: string[]
    hash?: string
    added?: number
    removed?: number
    edits?: number
    summary?: string
  }
  meta?: any
  _key?: string
}

export function sessionIdOf(s: Session | null | undefined): string {
  return String(s?.id || s?.session_id || '').trim()
}

export function sessionTitle(s: Session | null | undefined): string {
  const t = String(s?.title || s?.name || '').trim()
  if (/^workflow_(?:wf_)?[a-f0-9]+$/i.test(t)) return `工作流会话 · ${t.slice(-6)}`
  return t || '新对话'
}

function renderMarkdown(text: string): string {
  try {
    const html = marked(text || '') as string
    return DOMPurify.sanitize(html, { USE_PROFILES: { html: true } })
  } catch {
    return DOMPurify.sanitize(text || '')
  }
}

function stripToolLeak(text: string): string {
  return text.replace(/<tool_call>[\s\S]*?<\/tool_call>/g, '').trim()
}

function messagesHaveRealContent(msgs: Message[]): boolean {
  return (msgs || []).some(m => {
    if (isPlaceholderMessage(m)) return false
    if (m.type === 'aui') return true
    if (m.role === 'user' && String(m.content || '').trim()) return true
    if (m.role === 'assistant' && (m.streaming || String(m.content || '').trim())) return true
    return false
  })
}

function makeAUIMessage(payload: any): Message {
  let data = payload?.data || {}
  if (typeof data === 'string') { try { data = JSON.parse(data) } catch { data = {} } }
  if (typeof payload?.data_json === 'string') {
    try { data = { ...JSON.parse(payload.data_json), ...data } } catch {}
  }
  const surface = String(payload?.surface || data?.surface || 'chat').toLowerCase()
  return {
    role: 'assistant',
    type: 'aui',
    component: String(payload?.component || payload?.type || 'card').toLowerCase(),
    surface,
    data: surface && surface !== 'chat' ? { ...data, __surface: surface } : data,
    interactId: payload?.interact_id || payload?.interactId || '',
    content: payload?.title || payload?.heading || payload?.name || '',
    _key: '',
  }
}

/** 续跑（批准 / 回答）返回后，等多久还没收到 done 事件就用返回的消息收尾。 */
const RESUME_SETTLE_MS = 2500

/** 会话列表一页多少条：侧栏先读这一页，滚动到底再要下一页。 */
const SESSIONS_PAGE_SIZE = 100
/** 一条对话一次读多少条消息：从最新的一页读起。 */
const MESSAGES_PAGE_SIZE = 200
/** 搜索一次最多返回多少条对话。 */
const SESSION_SEARCH_LIMIT = 50

export function useChat() {
  const sessions = ref<Session[]>([])
  const sessionId = ref('')
  const sessionLoading = ref(false)
  /** 服务端记着的会话总数；还没读到的旧对话由 sessionsHasMore 表示。 */
  const sessionsTotal = ref(0)
  const sessionsHasMore = ref(false)
  const sessionsLoadingMore = ref(false)
  const chatPaneKey = ref(0)
  const formInputs = ref<Record<string, Record<string, any>>>({})

  // 每个会话一份"对话 + 运行"状态（见 chatRun.ts）。cur 指向当前显示的那份；
  // 切换会话只是换指针，后台会话的运行照常接收事件、照常累积消息。
  const runs = reactive(new Map<string, SessionRun>())
  const cur = shallowRef<SessionRun>(createRun(''))
  const field = <K extends keyof SessionRun>(key: K) => computed<SessionRun[K]>({
    get: () => cur.value[key],
    set: v => { cur.value[key] = v },
  })
  const messages = field('msgs')
  const sending = field('sending')
  const awaitingInteract = field('awaiting')
  const runStatusLine = field('status')
  const streamMsgIndex = field('streamIdx')

  /** 各会话的运行标记：给会话列表显示"正在运行 / 等待批准"。 */
  const runBadges = computed(() => {
    const out: Record<string, RunBadge> = {}
    for (const [sid, r] of runs) {
      const b = runBadge(r)
      if (b) out[sid] = b
    }
    return out
  })

  let sessionLoadSeq = 0
  let unsubs: Array<() => void> = []
  let cleanupFn: (() => void) | null = null

  const runtime = new RuntimeClient({
    call: (method, ...args) => wailsCallRaw(method, ...args),
    on: (name, listener) => wailsEvents()!.On(name, listener),
  })

  const bumpPane = () => { chatPaneKey.value++ }

  const runOf = (id: string): SessionRun => {
    let r = runs.get(id)
    if (!r) {
      r = createRun(id)
      runs.set(id, r)
    }
    return r
  }

  /** 切到某个会话（只换指针，不动运行）。空 id 表示"还没有会话"。 */
  const enter = (id: string) => {
    cur.value = id ? runOf(id) : createRun('')
    sessionId.value = id
  }

  /** 首条消息发送前还没有会话：建好后把这份状态挂到新会话上。 */
  const adopt = (st: SessionRun, sid: string) => {
    st.sid = sid
    runs.set(sid, st)
    if (cur.value === st) sessionId.value = sid
  }

  const isBusy = (r: SessionRun) => r.sending || r.awaiting || r.starting

  const sessionMsgCount = (id: string) => {
    const s = sessions.value.find(s => sessionIdOf(s) === id)
    return Number(s?.message_count || s?.messageCount || 0)
  }

  const welcomeMsg = (): Message[] => [{
    role: 'assistant',
    type: 'text',
    content: '新会话已就绪，输入消息开始对话。',
    _key: `welcome_${Date.now()}`,
  }]

  const deepClone = (msgs: Message[]) => (msgs || []).map(m => ({ ...m }))

  const stampKeys = (msgs: Message[], sid: string, offset = 0) =>
    (msgs || []).map((m, i) => ({
      ...m,
      _key: m._key || `${sid}_${chatPaneKey.value}_${offset + i}_${m.role}`,
    }))

  /** 用服务端的历史整体替换某个会话的消息。 */
  const applyMessages = (id: string, msgs: Message[]) => {
    const st = runs.get(id)
    if (!st) return
    st.msgs = stampKeys(deepClone(msgs), id)
    st.loaded = true
  }

  const endStreamingUI = (st: SessionRun, msg?: string) => {
    st.sending = false
    st.awaiting = false
    st.streamIdx = -1
    st.reasoningIdx = -1
    st.status = msg || ''
    for (const m of st.msgs) {
      if (m.streaming) {
        m.streaming = false
        if (m.type !== 'reasoning' && (m.content || '').trim()) m.html = renderMarkdown(m.content!)
      }
    }
  }

  const parseQuestionData = (rawData: any, rawArgs?: string): Record<string, any> => {
    const out: Record<string, any> = (rawData && typeof rawData === 'object') ? { ...rawData } : {}
    if (rawArgs && typeof rawArgs === 'string' && rawArgs.trim()) {
      try {
        const parsed = JSON.parse(rawArgs)
        if (parsed && typeof parsed === 'object') {
          Object.assign(out, parsed)
        }
      } catch {}
    }
    if (typeof out.choices === 'string' && out.choices.trim()) {
      try {
        const arr = JSON.parse(out.choices)
        if (Array.isArray(arr)) out.choices = arr
      } catch {
        out.choices = out.choices.split(/[,，\n]/).map((s: string) => s.trim()).filter(Boolean)
      }
    }
    return out
  }

  const mapRow = (m: any): Message => {
    const t = String(m.type || m.msg_type || '').toLowerCase()
    if (t === 'source_evidence') {
      return { role: 'assistant', type: 'tool_call', toolName: 'read_evidence', status: 'success', content: String(m.content || '') }
    }
    if (t === 'artifact') {
      // 交付记录是不进模型历史的非文本行；还原成和 deliver_file 工具结果一样的卡片
      let rec: Record<string, unknown> = {}
      try { rec = JSON.parse(String(m.content || '{}')) } catch { rec = {} }
      return { role: 'assistant', type: 'tool_call', toolName: 'deliver_file', status: 'success', content: JSON.stringify({ success: true, ...rec }) }
    }
    if (t === 'aui' || m.component || m.data_json || m.dataJson) {
      return makeAUIMessage({ ...m, type: 'aui' })
    }
    const msgType = m.type || 'text'
    const qData = msgType === 'question' ? parseQuestionData(m.data, m.arguments) : m.data
    const rawContent = m.content || (msgType === 'question' && qData?.prompt ? String(qData.prompt) : '')
    const content = stripToolLeak(rawContent)
    const id = m.approval_id || m.interact_id || m.interrupt_id || ''
    return {
      role: m.role,
      type: msgType,
      content,
      html: msgType === 'text' ? renderMarkdown(content) : '',
      approval_id: id || m.approval_id,
      interactId: m.interact_id || m.interrupt_id || m.approval_id,
      data: qData,
      toolName: m.tool_name,
      arguments: m.arguments,
      status: m.status,
      resolved: Boolean(m.resolved || ((msgType === 'approval' || msgType === 'question') && m.status && m.status !== 'pending')),
      meta: rowMeta(m),
    }
  }

  const rowsToMessages = (rows: any[], sid: string): Message[] => {
    const mapped = (rows || [])
      .filter(r => {
        const rs = String(r.session_id || r.sessionId || '').trim()
        return !sid || !rs || rs === sid
      })
      .map(mapRow)
      .filter(m => m.type !== 'text' || !!(m.content || '').trim())
    return mapped.length ? mapped : welcomeMsg()
  }

  const appendServerMessages = (st: SessionRun, rows: any[], sid: string) => {
    const mapped = rowsToMessages(rows || [], sid)
      .filter(m => !isPlaceholderMessage(m))
      .filter(m => m.type !== 'text' || !!(m.content || '').trim())
    if (!mapped.length) return
    st.msgs.push(...stampKeys(mapped, sid, st.msgs.length))
  }

  const parseResp = (resp: any, sid: string): Message[] => {
    if (!resp) return welcomeMsg()
    let rows: any[] = []
    if (Array.isArray(resp)) rows = resp
    else if (Array.isArray(resp?.messages)) rows = resp.messages
    else if (Array.isArray(resp?.rows)) rows = resp.rows
    else if (Array.isArray(resp?.data)) rows = resp.data
    return rowsToMessages(rows, sid)
  }

  /** 读一条对话最新的一页消息（offset 0 = 最新 200 条；页内仍是旧到新）。 */
  const fetchMessagesPage = (sid: string) =>
    wailsCallWithTimeout('GetSessionMessagesPage', 8000, sid, 0, MESSAGES_PAGE_SIZE)

  const loadSessions = async () => {
    try {
      const r = await wailsCall('ListSessionsPage', 0, SESSIONS_PAGE_SIZE)
      if (r?.success === false) throw new Error(String(r.error || '读取会话列表失败'))
      sessions.value = r?.sessions || []
      sessionsTotal.value = Number(r?.total || 0)
      sessionsHasMore.value = Boolean(r?.has_more)
    } catch {
      sessions.value = []
      sessionsTotal.value = 0
      sessionsHasMore.value = false
    }
  }

  /** 侧栏「加载更多」：从已读条数接着读下一页，按 id 去重后追加。 */
  const loadMoreSessions = async () => {
    if (sessionsLoadingMore.value || !sessionsHasMore.value) return
    sessionsLoadingMore.value = true
    try {
      const r = await wailsCall('ListSessionsPage', sessions.value.length, SESSIONS_PAGE_SIZE)
      if (r?.success === false) {
        notify.error(String(r.error || '加载更多对话失败'))
        return
      }
      const seen = new Set(sessions.value.map(sessionIdOf))
      const next = (r?.sessions || []).filter(s => !seen.has(sessionIdOf(s)))
      sessions.value = [...sessions.value, ...next]
      sessionsTotal.value = Number(r?.total || sessionsTotal.value)
      sessionsHasMore.value = Boolean(r?.has_more) && next.length > 0
    } catch (e: any) {
      notify.error(e instanceof Error ? e.message : '加载更多对话失败')
    } finally {
      sessionsLoadingMore.value = false
    }
  }

  /**
   * 在全部对话的文字里找词（用户与助理说过的话，不含工具输出）。
   * 由后端搜索，不受已加载页数限制；空词不发起调用，直接返回空结果。
   */
  const searchSessions = async (query: string, limit = SESSION_SEARCH_LIMIT): Promise<SessionSearchHit[]> => {
    const q = String(query || '').trim()
    if (!q) return []
    try {
      const r = await wailsCall('SearchSessions', q, limit)
      if (r?.success === false) return []
      return r?.hits || []
    } catch (e: any) {
      console.error('[AgentGo] searchSessions:', e?.message)
      return []
    }
  }

  /** 新建会话并切过去。正在跑的会话不受影响，继续在后台运行。 */
  const newSession = async () => {
    sessionLoadSeq++
    try {
      const r = await wailsCall('NewSession', '新对话')
      if (r?.success && (r.session || r.id)) {
        const sid = sessionIdOf(r.session) || String(r.id || '').trim()
        if (!sid) throw new Error('NewSession 未返回 id')
        bumpPane()
        const st = runOf(sid)
        st.msgs = welcomeMsg()
        st.loaded = true
        enter(sid)
        sessionLoading.value = false
        localStorage.setItem('agentgo-last-session', sid)
        await loadSessions()
      }
    } catch (e: any) { console.error('[AgentGo] newSession:', e?.message) }
  }

  /** 删除前先停掉这个会话还在进行的运行，并丢掉它的内存状态。 */
  const dropRun = async (id: string) => {
    const st = runs.get(id)
    if (!st) return
    if (isBusy(st)) await stopRun(st)
    runs.delete(id)
  }

  const leaveCurrent = () => {
    cur.value = createRun('')
    sessionId.value = ''
    localStorage.removeItem('agentgo-last-session')
  }

  // deleteSession removes a history entry; deleting the active one starts a fresh chat.
  const deleteSession = async (id: string) => {
    id = String(id || '').trim()
    if (!id) return
    const wasActive = sessionId.value === id
    await dropRun(id)
    try { await wailsCall('DeleteSession', id) } catch (e: any) {
      console.error('[AgentGo] deleteSession:', e?.message)
      return
    }
    if (wasActive) {
      leaveCurrent()
      await newSession()
    } else {
      await loadSessions()
    }
  }

  // renameSession 给历史对话改名。返回实际保存的标题（后端会压成单行、最多 80 字）；失败时抛出带原因的错误。
  const renameSession = async (id: string, title: string): Promise<string> => {
    const r = await wailsCall('RenameSession', String(id || '').trim(), title)
    if (!r?.success) throw new Error(String(r?.error || '重命名失败'))
    await loadSessions()
    return String(r.title || title)
  }

  const forking = ref(false)

  /**
   * 把一条对话整条分叉成新对话并切过去；原对话不动，之后两边各走各的（仍共用工作区文件）。
   * 原对话正在运行或停在审批上时后端会拒绝：只提示，不当错误。
   * 返回新对话的 id；没分叉成功返回空串（原因已经用提示告诉用户）。
   */
  const forkSession = async (id?: string): Promise<string> => {
    const src = String(id || sessionId.value || '').trim()
    if (!src || forking.value) return ''
    forking.value = true
    try {
      const known = sessions.value.find(s => sessionIdOf(s) === src)
      let r: any
      try { r = await wailsCall('ForkSession', src, '') } catch (e: any) { r = { success: false, error: String(e?.message || e) } }
      const sid = r?.success ? forkedId(r) : ''
      if (r?.success && !sid) { notify.error('分叉没有返回新对话的编号，请刷新后在列表里找它'); await loadSessions(); return '' }
      const note = forkNotice(r, known ? sessionTitle(known) : '')
      notify[note.tone](note.text)
      if (!sid) return ''
      await loadSessions()
      await selectSession(sid)
      return sid
    } finally { forking.value = false }
  }

  // deleteSessionsBatch removes multiple history entries in one shot.
  const deleteSessionsBatch = async (ids: string[]) => {
    const cleanIds = Array.from(new Set((ids || []).map(x => String(x || '').trim()).filter(Boolean)))
    if (!cleanIds.length) return
    const activeDeleted = cleanIds.includes(sessionId.value)
    for (const id of cleanIds) await dropRun(id)
    try {
      await wailsCall('DeleteSessionsBatch', cleanIds)
    } catch {
      for (const id of cleanIds) {
        try { await wailsCall('DeleteSession', id) } catch {}
      }
    }
    if (activeDeleted) {
      leaveCurrent()
      await newSession()
    } else {
      await loadSessions()
    }
  }

  // deleteOtherSessions wipes ALL sessions in SQLite except keepId (not limited to top 100).
  const deleteOtherSessions = async (keepId?: string): Promise<number> => {
    let targetKeep = String(keepId || sessionId.value || '').trim()
    if (!targetKeep && sessions.value.length > 0) {
      targetKeep = sessionIdOf(sessions.value[0])
    }
    let deleted = 0
    try {
      const r = await wailsCall('DeleteOtherSessions', targetKeep)
      deleted = Number(r?.deleted || 0)
    } catch (e: any) {
      console.error('[AgentGo] deleteOtherSessions:', e?.message)
    }
    for (const k of Array.from(runs.keys())) {
      if (k !== targetKeep) await dropRun(k)
    }
    await loadSessions()
    if (targetKeep && sessionId.value !== targetKeep) {
      await selectSession(targetKeep)
    } else if (!targetKeep && sessions.value.length === 0) {
      await newSession()
    }
    return deleted
  }

  // deleteSessionsByTitle wipes ALL sessions with matching title across the entire SQLite DB.
  const deleteSessionsByTitle = async (title: string, keepCurrent = true): Promise<number> => {
    const cleanTitle = String(title || '').trim()
    if (!cleanTitle) return 0
    const keepId = keepCurrent ? sessionId.value : ''
    let deleted = 0
    try {
      const r = await wailsCall('DeleteSessionsByTitle', cleanTitle, keepId)
      deleted = Number(r?.deleted || 0)
    } catch (e: any) {
      console.error('[AgentGo] deleteSessionsByTitle:', e?.message)
    }
    await loadSessions()
    const alive = new Set(sessions.value.map(sessionIdOf))
    for (const [k, r] of Array.from(runs.entries())) {
      if (!alive.has(k) && k !== sessionId.value && !isBusy(r)) runs.delete(k)
    }
    if (!sessions.value.some(s => sessionIdOf(s) === sessionId.value)) {
      if (sessions.value.length > 0) await selectSession(sessionIdOf(sessions.value[0]))
      else await newSession()
    }
    return deleted
  }

  // clearSession = Copilot "Clear": drop the current conversation and start an empty one.
  const clearSession = async () => {
    const id = sessionId.value
    if (id) await deleteSession(id)
    else await newSession()
  }

  /**
   * 切换到某个会话。不会取消任何运行：
   * - 目标会话正在后台跑：直接显示内存里的状态（流式文字、工具气泡、等待批准都在）；
   * - 目标会话在内存里有记录：先显示，再用服务端历史校对，对不上才替换；
   * - 否则从服务端加载。
   */
  const selectSession = async (id: string) => {
    id = String(id || '').trim()
    if (!id) return
    const st = runOf(id)
    const switching = sessionId.value !== id
    const live = st.sending || st.starting
    if (!switching && live) return

    sessionLoadSeq++
    const mySeq = sessionLoadSeq
    bumpPane()
    enter(id)
    localStorage.setItem('agentgo-last-session', id)

    if (live) {
      sessionLoading.value = false
      return
    }

    const hadMemory = st.loaded && messagesHaveRealContent(st.msgs)
    sessionLoading.value = !hadMemory && sessionMsgCount(id) > 0
    if (!hadMemory) st.msgs = []

    try {
      await nextTick()
      const resp = await fetchMessagesPage(id)
      if (mySeq !== sessionLoadSeq || sessionId.value !== id) return
      if (st.sending || st.starting) return // 加载期间用户已在这个会话里发了消息
      const next = parseResp(resp, id)
      if (hadMemory && sameConversation(st.msgs, next)) { st.loaded = true; return }
      if (next.length) applyMessages(id, next)
      else if (!messagesHaveRealContent(st.msgs)) applyMessages(id, welcomeMsg())
    } catch (e: any) {
      if (mySeq !== sessionLoadSeq || sessionId.value !== id) return
      if (hadMemory) return
      applyMessages(id, [{ role: 'assistant', type: 'text', content: '加载失败: ' + e.message }])
    } finally {
      if (mySeq === sessionLoadSeq && sessionId.value === id) sessionLoading.value = false
    }
  }

  const stopRun = async (st: SessionRun) => {
    st.sendSeq++
    st.starting = false
    st.startEvents = []
    const sid = st.sid
    st.ignoredRunID = st.runID
    endStreamingUI(st, '已停止')
    resetIpcQueue()
    const interactID = st.interactId
    st.interactId = ''
    if (interactID) { try { await wailsCallUrgent('CancelA2UIInteraction', 1500, interactID) } catch {} }
    if (sid) {
      try { await wailsCallUrgent('CancelEngineSession', 3000, sid) } catch {}
      // Checkpoint continuations are owned by Runner rather than Router.
      try { await wailsCallUrgent('StopSession', 3000, sid) } catch {}
    }
  }

  const stopGeneration = () => stopRun(cur.value)

  /** 按会话 id 停止（「运行中」视图用）。本页发起、还在忙的走完整的停止流程；
   *  其余的（页面刷新前就在跑的）本页没有它的状态，直接通知后端。 */
  const stopSessionById = async (sid: string) => {
    const st = runs.get(sid)
    if (st && isBusy(st)) return stopRun(st)
    try { await wailsCallUrgent('CancelEngineSession', 3000, sid) } catch {}
    try { await wailsCallUrgent('StopSession', 3000, sid) } catch {}
  }

  const sendMessage = async (text: string, images?: string[], beforeStart?: (sessionID: string) => Promise<void>) => {
    text = String(text || '').trim()
    const st = cur.value
    if (!text || st.sending) return
    const mySend = ++st.sendSeq
    const live = () => mySend === st.sendSeq
    if (st.awaiting) {
      st.awaiting = false
      st.msgs.forEach(m => {
        if ((m.type === 'approval' || m.type === 'question' || m.type === 'aui') && !m.resolved) {
          m.resolved = true
        }
      })
    }

    st.runID = ''
    st.reasoningIdx = -1
    st.segStart = st.msgs.length

    st.msgs.push({
      role: 'user', type: 'text', content: text, html: '',
      meta: images && images.length > 0 ? { images } : undefined,
      _key: `${st.sid}_${chatPaneKey.value}_user_${Date.now()}`,
    })

    const streamMsg: Message = {
      role: 'assistant', type: 'text', content: '', html: '', streaming: true,
      _key: `${st.sid}_${chatPaneKey.value}_stream_${Date.now()}`,
    }
    st.msgs.push(streamMsg)
    st.streamIdx = st.msgs.length - 1

    st.sending = true
    st.status = '消息已发送，准备会话…'
    sessionLoading.value = false
    sessionLoadSeq++ // Prevent a pending history load from replacing the optimistic turn.
    resetIpcQueue()

    try {
      await nextTick()
      if (!live()) return
      if (!st.sid) {
        const r = await wailsCall('NewSession', '新对话')
        const created = sessionIdOf(r?.session) || String(r?.id || '').trim()
        if (!r?.success || !created) throw new Error('无法创建会话')
        if (!live()) return
        adopt(st, created)
        localStorage.setItem('agentgo-last-session', created)
        void loadSessions()
      }
      const sid = st.sid
      if (!st.sending || !live()) return
      if (beforeStart) {
        st.status = '准备工作区保护…'
        await beforeStart(sid)
      }
      if (!st.sending || !live()) return
      st.status = '正在连接模型…'
      st.starting = true
      st.startEvents = []
      await setupWailsEvents()
      if (!live()) return
      const startedRunID = await runtime.start(sid, text, images || [])
      if (!live()) {
        try { await wailsCallUrgent('CancelEngineRun', 3000, startedRunID) } catch {}
        return
      }
      st.runID = startedRunID
      st.starting = false
      const queued = st.startEvents
      st.startEvents = []
      queued.forEach(ev => applyRuntimeEvent(st, ev))
    } catch (e: any) {
      if (!live()) return
      st.starting = false
      st.startEvents = []
      handleError(st, '发送失败: ' + e.message)
    }
  }

  const handleChunk = (st: SessionRun, text: string) => {
    if (!text) return
    const idx = st.streamIdx
    if (idx >= 0 && idx < st.msgs.length && st.msgs[idx]?.streaming) {
      const m = st.msgs[idx]
      const newContent = (m.content || '') + text
      st.msgs[idx] = { ...m, content: newContent, html: renderMarkdown(newContent), streaming: true }
      st.status = '生成中…'
    }
  }

  const handleDone = (st: SessionRun, elapsedMs?: number) => {
    endStreamingUI(st)
    // The turn's wall-clock time rides on the last message so the transcript can
    // show "用时 43 秒" without a second source of truth. It is metadata for the
    // UI only: nothing reads it back into the conversation.
    if (elapsedMs && elapsedMs > 0 && st.msgs.length > 0) {
      const last = st.msgs.length - 1
      st.msgs[last] = { ...st.msgs[last], meta: { ...(st.msgs[last].meta || {}), elapsedMs } }
    }
    void loadSessions()
  }

  const handleError = (st: SessionRun, err: any) => {
    const msg = typeof err === 'string' ? err : (err?.error || err?.message || '未知错误')
    const idx = st.streamIdx
    endStreamingUI(st, '错误: ' + msg)
    if (idx >= 0 && st.msgs[idx]) {
      const content = [st.msgs[idx].content, '错误: ' + msg].filter(Boolean).join('\n\n')
      st.msgs[idx] = { ...st.msgs[idx], streaming: false, content, html: renderMarkdown(content) }
    } else if (st.msgs[st.msgs.length - 1]?.content !== '错误: ' + msg) {
      st.msgs.push({ role: 'assistant', type: 'text', content: '错误: ' + msg, html: renderMarkdown('错误: ' + msg) })
    }
  }

  const handleA2UI = (payload: any) => {
    const st = routeLegacy(payload)
    if (!st) return
    const aui = makeAUIMessage(payload)
    aui._key = `${st.sid}_${chatPaneKey.value}_aui_${Date.now()}`
    if (aui.interactId) {
      st.interactId = aui.interactId
      st.awaiting = true
      st.sending = false
      st.status = '等待交互…'
    }
    st.msgs.push(aui)
  }

  /**
   * 续跑返回后的兜底：续跑已在服务端结束，正常情况下 done 事件早已把界面收尾。
   * 万一事件没送到（连接断过），用返回的消息补上，免得界面一直停在"继续处理"。
   */
  const settleAfterResume = async (st: SessionRun, result: any, seq: number) => {
    await new Promise(res => setTimeout(res, RESUME_SETTLE_MS))
    // 等待期间用户又发了新消息 / 点了停止：现在的运行不是这次续跑，不能替它收尾。
    if (!st.sending || st.sendSeq !== seq) return
    // The resumed run reports itself through the engine done event (payload.resume),
    // which already appended its messages and closed the turn. This is only the
    // fallback for a backend that answered with messages inline (the synchronous
    // path, and older hosts): with nothing inline there is nothing to add.
    const msgs: any[] = Array.isArray(result?.messages) ? result.messages : []
    if (msgs.length === 0) {
      // No inline result: the run is either still streaming (events will finish it)
      // or it ended without events. Trust the stream rather than closing the turn
      // on a timer, which would cut a long resumed turn short.
      return
    }
    const streamed = st.msgs.slice(st.segStart).some(m => m.role === 'assistant' && m.type === 'text' && m.content)
    const rows = msgs.filter(m => {
      if (m.type === 'approval' || m.type === 'question') return !st.msgs.some(x => x.approval_id === m.approval_id)
      return !streamed
    })
    appendServerMessages(st, rows, st.sid)
    handleDone(st)
    if (msgs.some(m => (m.type === 'approval' || m.type === 'question') && (!m.status || m.status === 'pending'))) {
      st.awaiting = true
      st.status = '等待交互…'
    }
  }

  const handleApprove = async (approvalId: string, note = '', overrideArgs = '', remember: '' | 'call' | 'tool' | 'pattern' = '') => {
    const st = cur.value
    const seq = st.sendSeq
    st.awaiting = false
    st.sending = true
    st.status = overrideArgs ? '已改参批准，Agent 继续处理…' : '已批准，Agent 继续处理…'
    st.msgs.filter(m => !approvalId || m.approval_id === approvalId).forEach(m => {
      if (m.type === 'approval') {
        m.resolved = true
        m.status = 'approved'
        if (overrideArgs) m.arguments = overrideArgs
      }
    })
    if (!approvalId) {
      st.sending = false
      st.status = '已标记为已处理'
      return
    }
    try {
      const r = remember && !overrideArgs
        ? await wailsCall('ApproveAndRemember', approvalId, remember, note)
        : await wailsCall('ResolveApprovalAsync', approvalId, true, note, overrideArgs)
      if (!r?.success || r?.resume_error) {
        st.sending = false
        st.awaiting = false
        const errMsg = String(r?.resume_error || r?.error || '')
        if (errMsg.includes('没有可恢复的运行') || errMsg.includes('not found') || errMsg.includes('already resolved')) {
          st.status = '历史审批已归档'
          notify.info('该历史审批所属会话已结束，已为您自动归档')
        } else {
          handleError(st, errMsg || '批准失败')
        }
      } else {
        if (remember === 'pattern') {
          if (r?.pattern) notify.info(`已保存规则：以后「${r.pattern} …」这类命令在本工作区不再询问`)
          else if (r?.remember_note) notify.info(String(r.remember_note))
        }
        // The decision is recorded; the resumed run reports itself through the
        // engine events it emits (deltas, tool calls, and a final done with
        // payload.resume=true). Nothing here waits for it.
        void settleAfterResume(st, r, seq)
      }
    } catch (e: any) {
      st.sending = false
      st.awaiting = false
      handleError(st, e.message)
    }
  }

  const handleReject = async (approvalId: string, note = '') => {
    const st = cur.value
    st.msgs.filter(m => !approvalId || m.approval_id === approvalId).forEach(m => {
      if (m.type === 'approval') {
        m.resolved = true
        m.status = 'rejected'
      }
    })
    st.awaiting = false
    st.sending = false
    st.status = note ? '已拒绝并附修改意见' : '已拒绝'
    if (!approvalId) return
    try {
      await wailsCall('ResolveApproval', approvalId, false, note, '')
    } catch {}
  }

  const steerSession = async (instruction: string) => {
    const text = instruction.trim()
    const st = cur.value
    if (!text || !st.sid) return false
    try {
      const res = await wailsCall('SteerSession', st.sid, text)
      if (res?.success !== false) {
        st.msgs.push({
          role: 'user',
          type: 'text',
          content: `⚡ [中途纠偏 Steer] ${text}`,
          _key: `${st.sid}_${chatPaneKey.value}_steer_${Date.now()}`,
        })
        st.status = '⚡ 已注入纠偏指令，Agent 正在调整…'
        notify.info('已向运行中的 Agent 注入实时纠偏指令')
        return true
      }
      notify.error(res?.error || '纠偏指令发送失败')
      return false
    } catch (e: any) {
      notify.error('纠偏异常: ' + (e?.message || e))
      return false
    }
  }

  /**
   * Answer a question a paused run is waiting on. Returns whether the paused run took the answer.
   * When it did not (the pause is gone: an old task, an expired checkpoint) the answer is sent as a new message
   * instead, so a click on a choice always does something. A caller whose answer is a token rather than words
   * (a plan's approval) passes `sendOnFail: false` and decides for itself.
   */
  const submitQuestion = async (msg: Message, answer: string, index: number, opts: { sendOnFail?: boolean } = {}): Promise<boolean> => {
    const sendOnFail = opts.sendOnFail !== false
    const cleanAns = String(answer || '').trim()
    if (!cleanAns) return false
    const st = cur.value
    const interruptID = msg.interactId || msg.approval_id || ''
    msg.resolved = true
    st.msgs.forEach(m => {
      if (m.type === 'question' && (!interruptID || m.interactId === interruptID || m.approval_id === interruptID)) {
        m.resolved = true
      }
    })
    st.awaiting = false

    if (!interruptID) {
      st.sending = false
      if (!sendOnFail) return false
      st.status = '已提交选择…'
      await sendMessage(cleanAns)
      return false
    }
    // 回答会把暂停的运行续跑到结束才返回，期间界面保持"运行中"。
    st.sending = true
    st.status = '已提交，Agent 继续处理…'
    try {
      const r = await wailsCall('AnswerQuestion', interruptID, cleanAns)
      if (r?.success) {
        st.sending = false
        st.status = ''
        if (r.content) {
          st.msgs.push({
            role: 'assistant',
            type: 'text',
            content: r.content,
            html: renderMarkdown(r.content),
            _key: `${st.sid}_${chatPaneKey.value}_question_resume_${Date.now()}_${index}`,
          })
        }
        // 续跑又停在了新的审批 / 提问上：把它显示出来，否则这一轮就没有后续了。
        if (r.message && typeof r.message === 'object') {
          const next = mapRow({ ...(r.message as Record<string, any>), session_id: st.sid })
          const dup = next.approval_id && st.msgs.some(m => m.approval_id === next.approval_id)
          if (!dup) {
            next._key = `${st.sid}_${chatPaneKey.value}_resume_pause_${Date.now()}`
            st.msgs.push(next)
          }
          if (!next.resolved) {
            st.awaiting = true
            st.status = next.type === 'question' ? '等待输入…' : '等待批准…'
          }
        }
        void loadSessions()
        return true
      }
      // 历史问题或检查点已过期：自动将所选选项作为新消息发送，保证选项点击 100% 可用
      st.sending = false
      if (sendOnFail) await sendMessage(cleanAns)
      return false
    } catch {
      st.sending = false
      if (sendOnFail) await sendMessage(cleanAns)
      return false
    }
  }

  const submitAUIForm = async (msg: Message, actionValue: string, index: number) => {
    const st = cur.value
    const key = msg.interactId || String(index)
    const inputs = formInputs.value[key] || {}
    msg.resolved = true
    if (st.interactId === msg.interactId) st.interactId = ''
    st.awaiting = false
    try {
      const r = await wailsCall('ResolveA2UIInteraction', msg.interactId || '', actionValue, JSON.stringify(inputs))
      if (r?.success) {
        st.status = '已提交，Agent 继续处理…'
        st.sending = true
      } else {
        const summary = Object.keys(inputs).length ? `${actionValue}: ${JSON.stringify(inputs)}` : actionValue
        await sendMessage(summary)
      }
    } catch {
      const summary = Object.keys(inputs).length ? `${actionValue}: ${JSON.stringify(inputs)}` : actionValue
      await sendMessage(summary)
    }
  }

  const submitAUIAction = async (msg: Message, actionValue: string, _index: number) => {
    const st = cur.value
    msg.resolved = true
    if (st.interactId === msg.interactId) st.interactId = ''
    st.awaiting = false
    try {
      const r = await wailsCall('ResolveA2UIInteraction', msg.interactId || '', actionValue, '{}')
      if (r?.success) {
        st.status = '已提交，Agent 继续处理…'
        st.sending = true
      } else if (actionValue) {
        await sendMessage(actionValue)
      }
    } catch {
      if (actionValue) await sendMessage(actionValue)
    }
  }

  const reloadCurrentSession = async () => {
    const st = cur.value
    const id = st.sid
    if (!id || st.sending || st.starting) return // 运行中的流式内容还没落库，重新加载会把它冲掉
    sessionLoading.value = true
    try {
      const resp = await fetchMessagesPage(id)
      if (st.sending || st.starting) return
      applyMessages(id, parseResp(resp, id))
    } catch {}
    finally { sessionLoading.value = false }
  }

  /** 把一段思考文字追加到当前这一段的"思考"消息里（没有就新建一条）。 */
  const appendReasoning = (st: SessionRun, event: RuntimeEvent, delta: string) => {
    st.status = '思考中…'
    if (!delta) return
    let idx = st.reasoningIdx
    if (idx < 0 || st.msgs[idx]?.type !== 'reasoning') {
      const item: Message = {
        role: 'assistant', type: 'reasoning', content: '', streaming: true,
        _key: `${event.run_id}_reasoning_${event.seq}`,
      }
      // 文字还没开始输出时，占位的"正在处理"气泡在最后：思考块要排在它前面。
      const open = st.streamIdx >= 0 ? st.msgs[st.streamIdx] : undefined
      if (open?.streaming && !(open.content || '').trim()) {
        idx = st.streamIdx
        st.msgs.splice(idx, 0, item)
        st.streamIdx = idx + 1
      } else {
        st.msgs.push(item)
        idx = st.msgs.length - 1
      }
      st.reasoningIdx = idx
    }
    const m = st.msgs[idx]
    m.content = (m.content || '') + delta
    // 正文已经在输出时迟到的思考片段只追加，不重新亮起"思考中"。
    if (st.streamIdx < 0 || !(st.msgs[st.streamIdx]?.content || '').trim()) m.streaming = true
  }

  const closeReasoning = (st: SessionRun) => {
    const m = st.reasoningIdx >= 0 ? st.msgs[st.reasoningIdx] : undefined
    if (m?.type === 'reasoning') m.streaming = false
  }

  // 建回退点失败不影响这一轮；同一个原因只提醒一次，免得每轮都弹。
  let lastCheckpointFailure = ''
  const notifyCheckpointFailure = (error: string) => {
    if (error === lastCheckpointFailure) return
    lastCheckpointFailure = error
    notify.warning(checkpointWarning(error))
  }

  const applyRuntimeEvent = (st: SessionRun, event: RuntimeEvent) => {
    if (event.run_id === st.ignoredRunID) return
    if (st.starting) { st.startEvents.push(event); return }
    if (!takesRunEvent(st, event.run_id, event.replayed)) return
    st.runID = event.run_id
    const foreground = st === cur.value
    const p = event.payload || {}
    if (event.type === 'status') {
      if (p.state === 'resumed') { st.segStart = st.msgs.length; st.reasoningIdx = -1 }
      if (p.state === 'started' || p.state === 'resumed') {
        // 本页发起的运行在 sendMessage 里就已经是 sending；别处发起的（IM、自动化）要到这里才变忙。
        const initiatedHere = st.sending
        st.sending = true
        st.awaiting = false
        st.status = p.state === 'resumed' ? '继续处理…' : '思考中…'
        if (p.state === 'started' && tagStartedCheckpoint(st.msgs, st.segStart, p, initiatedHere) === 'failed') {
          notifyCheckpointFailure(String(p.checkpoint_error))
        }
      }
    } else if (event.type === 'token') {
      closeReasoning(st)
      if (st.streamIdx < 0 || !st.msgs[st.streamIdx]?.streaming) {
        st.msgs.push({ role: 'assistant', type: 'text', content: '', streaming: true,
          _key: `${event.run_id}_${event.seq}_text` })
        st.streamIdx = st.msgs.length - 1
      }
      handleChunk(st, String(p.delta ?? ''))
    } else if (event.type === 'reasoning') {
      appendReasoning(st, event, String(p.delta ?? ''))
    } else if (event.type === 'notice') {
      // 只改状态栏：重试不是回答，也不是失败，不进对话。
      const line = retryStatusLine(p)
      if (line) st.status = line
    } else if (event.type === 'tool_call') {
      closeReasoning(st)
      st.reasoningIdx = -1
      const idx = st.streamIdx
      if (idx >= 0 && st.msgs[idx]) st.msgs[idx].streaming = false
      st.streamIdx = -1
      st.msgs.push({ role: 'assistant', type: 'tool_call', toolName: p.name,
        arguments: p.arguments, status: 'running', meta: { runID: event.run_id, callID: p.id },
        _key: `${event.run_id}_tool_${p.id}_${event.seq}` })
      st.status = `调用 ${p.name}…`
      if (foreground) projectToolToStage(p.name, p.arguments, false)
    } else if (event.type === 'tool_result') {
      const item = [...st.msgs].reverse().find(m => m.type === 'tool_call' && m.meta?.runID === event.run_id && m.meta?.callID === p.id)
      if (item) {
        item.content = p.output
        item.status = p.is_error ? 'error' : 'success'
        // The engine's one-line account of what the call found ("3 处匹配，分布在 2 个文件"), when the tool gave one.
        if (typeof p.summary === 'string' && p.summary) item.meta = { ...item.meta, summary: p.summary }
        if (!p.is_error && foreground) projectToolToStage(item.toolName, item.arguments, true)
      }
    } else if (event.type === 'approval_request') {
      endStreamingUI(st)
      st.awaiting = true
      const isQ = p.tool_name === 'ask_user'
      st.status = isQ ? '等待输入…' : '等待批准…'
      const qData = isQ ? parseQuestionData(undefined, p.arguments) : undefined
      const qContent = isQ ? (qData?.prompt || qData?.question || p.prompt || '请回答：') : p.prompt
      const existing = st.msgs.find(m => m.approval_id === p.approval_id || (isQ && m.type === 'question' && !m.resolved))
      if (existing) {
        existing.approval_id = p.approval_id || existing.approval_id
        existing.interactId = p.approval_id || existing.interactId
        if (qData && Object.keys(qData).length) existing.data = { ...(existing.data || {}), ...qData }
        if (qContent) existing.content = qContent
      } else {
        st.msgs.push({
          role: 'assistant',
          type: isQ ? 'question' : 'approval',
          approval_id: p.approval_id,
          interactId: p.approval_id,
          toolName: p.tool_name,
          arguments: p.arguments,
          data: qData,
          content: qContent,
          status: 'pending',
          _key: `${event.run_id}_approval_${p.approval_id}`,
        })
      }
    } else if (event.type === 'done') {
      if (event.replayed) {
        // 回放补齐时断线期间的流式 delta 已经没了：done 表示 transcript 已提交，以库里的为准。
        st.loaded = false
      } else {
        const streamed = st.msgs.slice(st.segStart).some(m => m.role === 'assistant' && m.type === 'text' && m.content)
        const rows = (p.messages || []).filter((m: any) => {
          if (m.type === 'approval' || m.type === 'question') return !st.msgs.some(x => x.approval_id === m.approval_id)
          return !streamed
        })
        appendServerMessages(st, rows, event.session_id)
      }
      handleDone(st, Number(p.elapsed_ms) || undefined)
      if (p.error && p.error !== 'cancelled') handleError(st, p.error)
      else if (p.error === 'cancelled') st.status = '已停止'
      else if (p.pending) { st.awaiting = true; st.status = '等待交互…' }
      if (event.replayed && foreground) void reloadCurrentSession()
    }
  }

  /** 引擎事件按会话路由：后台会话的事件写进它自己的状态，不会串到当前会话。 */
  const handleRuntimeEvent = (event: RuntimeEvent) => {
    const st = runs.get(event.session_id)
    if (!st) return
    applyRuntimeEvent(st, event)
  }

  /** 旧通道（approval:pending 等）的事件带不带 session_id 都有：没带就当作当前会话。 */
  function routeLegacy(payload: any): SessionRun | undefined {
    const sid = String(payload?.session_id || payload?.sessionId || '')
    return sid ? runs.get(sid) : cur.value
  }

  /**
   * SSE 的补偿窗口补不上这段断档时（后端发 stream:resync），以服务端记录为准重新对齐
   * 当前会话：先重读消息，再用运行日志确认这一轮到底结束没有，别让界面永远停在“生成中”。
   */
  const resyncCurrentSession = async () => {
    const st = cur.value
    const sid = st.sid
    if (!sid) return
    try {
      const resp = await fetchMessagesPage(sid)
      if (st.sid !== sid) return // 用户已经切到别的会话
      const next = parseResp(resp, sid)
      if (next.length) applyMessages(sid, next)
    } catch {
      // 下次事件还会再触发对齐；这里不打扰用户。
    }
    if (!st.sending) return
    // 运行日志是权威的：这一轮还在写日志就继续等 engine:event，已经收尾才结束流式状态。
    let status = 'unfinished'
    try {
      const log = await wailsCallWithTimeout('GetRunEvents', 8000, sid, 0, 1)
      const run = log?.run || {}
      if (st.runID && run.run_id === st.runID) status = String(run.status || 'unfinished')
    } catch {
      return // 读不到日志就按仍在运行处理，宁可等事件也不要误判结束
    }
    if (status === 'unfinished') return
    endStreamingUI(st)
    st.sending = false
    if (status === 'awaiting_approval') {
      st.awaiting = true
      st.status = '等待交互…'
    } else {
      st.status = '连接中断过，已按服务端记录对齐'
    }
  }

  const releaseSubscriptions = () => { cleanupFn?.(); cleanupFn = null }

  const subscribeRuntimeEvents = (Ev: EventsChannel) => {
    releaseSubscriptions()
    unsubs = []

    const sub = (ev: string, cb: (...a: any[]) => void) => {
      const u = Ev.On(ev, (e: any) => {
        const payload = e && typeof e === 'object' && e.name === ev && 'data' in e ? e.data : e
        cb(payload)
      })
      if (typeof u === 'function') unsubs.push(u)
    }

    // 所有会话的运行事件都收，由 handleRuntimeEvent 按 session_id 分发。
    unsubs.push(runtime.subscribe(null, handleRuntimeEvent))

    // 断线太久、hub 的历史补偿不够时会收到这个：以服务端记录重新对齐当前会话。
    sub('stream:resync', () => { void resyncCurrentSession() })

    // ── Core chat events (actual bridge event names) ──────────────────────
    sub('a2ui:render', handleA2UI)

    sub('approval:pending', (payload: any) => {
      const st = routeLegacy(payload)
      if (!st || st.runID || st.starting) return
      st.awaiting = true
      st.sending = false
      st.status = '等待批准…'
      const idx = st.streamIdx
      if (idx >= 0 && st.msgs[idx]?.streaming) {
        st.msgs[idx] = {
          ...st.msgs[idx], streaming: false, type: 'approval',
          approval_id: payload?.approval_id || payload?.id || '',
          content: payload?.prompt || '需要您的批准才能继续',
        }
        st.streamIdx = -1
      }
    })

    sub('ask:pending', (payload: any) => {
      const st = routeLegacy(payload)
      if (!st) return
      const q = payload?.question
      const qData = parseQuestionData(typeof q === 'object' && q ? q : {}, payload?.arguments)
      const questionText = typeof q === 'string' ? q
        : (qData?.text || qData?.question || qData?.prompt || '请回答：')
      st.awaiting = true
      st.sending = false
      st.status = '等待输入…'
      const incomingId = payload?.approval_id || payload?.interrupt_id || payload?.interact_id || ''
      const existing = st.msgs.find(m =>
        m.type === 'question' && !m.resolved && (!incomingId || m.approval_id === incomingId || m.interactId === incomingId || !m.data?.choices?.length)
      )
      if (existing) {
        existing.content = questionText || existing.content
        existing.data = { ...(existing.data || {}), ...qData }
        existing.interactId = payload?.interrupt_id || payload?.interact_id || existing.interactId || incomingId
        existing.approval_id = payload?.approval_id || existing.approval_id || incomingId
        return
      }
      const idx = st.streamIdx
      const nextQuestion: Message = {
        role: 'assistant', type: 'question',
        content: questionText,
        data: qData,
        interactId: payload?.interrupt_id || payload?.interact_id || incomingId,
        approval_id: payload?.approval_id || payload?.interrupt_id || incomingId,
        _key: `${st.sid}_${chatPaneKey.value}_question_${Date.now()}`,
      }
      if (st.runID) {
        if (idx >= 0 && st.msgs[idx]) st.msgs[idx].streaming = false
        st.streamIdx = -1
        st.msgs.push(nextQuestion)
      } else if (idx >= 0 && st.msgs[idx]?.streaming) {
        st.msgs[idx] = {
          ...st.msgs[idx],
          ...nextQuestion,
          streaming: false,
        }
        st.streamIdx = -1
      } else {
        st.msgs.push(nextQuestion)
      }
    })

    sub('chat:paused', (payload: any) => {
      const st = routeLegacy(payload)
      if (!st || st.runID || st.starting) return
      st.awaiting = true
      st.sending = false
      if (!st.status || st.status === '生成中…' || st.status === '思考中…') {
        st.status = '等待交互…'
      }
    })

    // ── Agent trace events — used for tool call status display ─────────────
    sub('agent:trace', (payload: any) => {
      const st = routeLegacy(payload)
      if (!st || st.runID || st.starting) return
      if (!st.sending) return
      const component = String(payload?.component || '')
      const phase = String(payload?.phase || '')
      const name = String(payload?.name || payload?.detail || '')
      if (component === 'Tool') {
        if (phase === 'start') {
          st.status = `🔧 调用 ${name}…`
        } else if (phase === 'end') {
          st.status = '生成中…'
        } else if (phase === 'error') {
          st.status = `⚠️ ${name} 出错`
        }
      } else if (component === 'Runner' || component === 'Memory') {
        if (phase === 'start' && name) {
          st.status = name === 'recall' ? '检索记忆…' : '思考中…'
        }
      }
    })

    cleanupFn = () => {
      unsubs.forEach(u => u())
      unsubs = []
    }
    console.info('[AgentGo] Wails 事件已绑定', unsubs.length, '个')
  }

  let eventsRetry: EventsReadyHandle | null = null

  // runtime 还没就绪时先挂起，等它变 ready 自动重跑订阅（不再整场没有订阅）。
  const setupWailsEvents = async () => {
    eventsRetry?.stop()
    const retry = setupEventsWhenReady({
      wait: waitForWailsEvents,
      watch: onRuntimeStatus,
      maxMs: 3000,
      onUnavailable: () => console.warn('[AgentGo] Wails Events 未就绪（非桌面环境），runtime 就绪后自动重试'),
      setup: subscribeRuntimeEvents,
    })
    eventsRetry = retry
    await retry.ready
  }

  const cleanup = () => {
    eventsRetry?.stop()
    eventsRetry = null
    releaseSubscriptions()
  }

  return {
    messages, sessions, sessionId, sessionLoading, sending,
    awaitingInteract, runStatusLine, chatPaneKey, streamMsgIndex, formInputs, runBadges,
    loadSessions, loadMoreSessions, searchSessions,
    sessionsTotal, sessionsHasMore, sessionsLoadingMore, newSession, selectSession, deleteSession, renameSession, forkSession, forking, deleteSessionsBatch, deleteOtherSessions, deleteSessionsByTitle, clearSession, stopGeneration, stopSessionById, sendMessage,
    handleApprove, handleReject, steerSession, submitQuestion, submitAUIForm, submitAUIAction,
    reloadCurrentSession, setupWailsEvents, cleanup, leaveCurrent,
  }
}

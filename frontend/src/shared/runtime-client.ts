// Transport-neutral runtime contract. UI frameworks supply IPC and event hooks.
export interface RuntimeEvent {
  run_id: string
  session_id: string
  seq: number
  type: string
  payload?: Record<string, any>
  /** true = 来自 GetRunEvents 的回放补齐，不是实时推送。 */
  replayed?: boolean
}

export interface RuntimeTransport {
  call(method: string, ...args: any[]): Promise<any>
  on(name: string, listener: (payload: any) => void): () => void
}

/** GetRunEvents 返回的持久化事件（internal/sessions.RunEvent）。 */
export interface RunLogEvent {
  session_id: string
  seq: number
  run_id: string
  kind: string
  call_id?: string
  name?: string
  payload_json?: string
  created_at?: number
}

const MAX_RUNS = 256
const MAX_SEEN = 512
// 后端单次最多返回 1000 条（sessions.maxRunEventList）；更长的历史要靠分页，
// 分页需要协议收敛后再补，这里先按单页补齐。
const MAX_REPLAY = 1000

// 实时事件的 seq 是进程级的投递序号；GetRunEvents 的 seq 是按会话持久化的序号，
// 两者不是同一个计数器，所以回放的游标只能来自回放结果本身（见 durableSeq）。
const DURABLE_KINDS = new Set(['status', 'tool_call', 'tool_result', 'file_change', 'approval_request', 'error', 'done'])

function parsePayload(raw?: string): Record<string, any> {
  if (!raw) return {}
  try {
    const p = JSON.parse(raw)
    return p && typeof p === 'object' ? p : {}
  } catch {
    return {}
  }
}

/**
 * 持久化事件 → 前端事件。字段名与实时 engine:event 对齐，回放与实时走同一套处理。
 * 未知 kind 返回 null（协议要求忽略不认识的事件）。
 */
export function runLogToEvent(raw: any): RuntimeEvent | null {
  if (!raw || !raw.run_id || !raw.session_id || !Number.isSafeInteger(Number(raw.seq))) return null
  const kind = String(raw.kind || '')
  if (!DURABLE_KINDS.has(kind)) return null
  const p = parsePayload(raw.payload_json)
  let payload: Record<string, any>
  switch (kind) {
    case 'status':
      payload = { state: p.state }
      break
    case 'tool_call':
      payload = { id: raw.call_id, name: raw.name, arguments: p.arguments }
      break
    case 'tool_result':
      payload = { id: raw.call_id, name: raw.name, output: p.output, is_error: p.is_error }
      break
    case 'file_change':
      payload = { path: raw.name, unified_diff: p.unified_diff }
      break
    case 'approval_request':
      payload = { approval_id: raw.call_id, tool_name: raw.name, arguments: p.arguments }
      break
    case 'error':
      payload = { message: p.message }
      break
    case 'done':
      // messages 在实时事件里是消息数组，在这里只是条数；不要把它交给 UI 当数组用。
      payload = { error: p.error, pending: p.pending, degraded: p.degraded }
      break
    default:
      return null
  }
  return { run_id: String(raw.run_id), session_id: String(raw.session_id), seq: Number(raw.seq), type: kind, payload, replayed: true }
}

/** 稳定哈希：回放与实时事件的 diff 可能很大，去重键里只放摘要。 */
function digest(value: unknown): string {
  const s = typeof value === 'string' ? value : JSON.stringify(value ?? '')
  let h = 2166136261
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i)
    h = Math.imul(h, 16777619)
  }
  return (h >>> 0).toString(36) + ':' + s.length
}

/**
 * 去重标识：同一条事实在实时流与回放里的字段相同，用它挡住「回放里再次出现已经处理过的推送」。
 * 不可持久化的事件返回 null（只按 seq 去重）。
 */
export function eventIdentity(event: RuntimeEvent): string | null {
  const p = event.payload || {}
  switch (event.type) {
    case 'status': return event.run_id + '|status|' + String(p.state ?? '')
    case 'tool_call': return event.run_id + '|tool_call|' + String(p.id ?? '')
    case 'tool_result': return event.run_id + '|tool_result|' + String(p.id ?? '')
    case 'file_change': return event.run_id + '|file_change|' + String(p.path ?? '') + '|' + digest(p.unified_diff)
    case 'approval_request': return event.run_id + '|approval_request|' + String(p.approval_id ?? '')
    case 'error': return event.run_id + '|error|' + digest(p.message)
    case 'done': return event.run_id + '|done|' + String(p.error ?? '') + '|' + (p.pending ? 1 : 0)
    default: return null
  }
}

export class RuntimeClient {
  constructor(private transport: RuntimeTransport) {}

  async start(sessionID: string, input: string, images: string[] = [], engine = '') {
    if (!sessionID || !input.trim()) throw new Error('会话和消息不能为空')
    const result = await this.transport.call('RunEngine', engine, sessionID, input, images)
    if (!result?.success || !result?.run_id) throw new Error(result?.error || '运行未启动')
    return String(result.run_id)
  }

  cancel(sessionID: string) {
    return this.transport.call('CancelEngineSession', sessionID)
  }

  /**
   * 订阅引擎事件。currentSession 为 null 时接收所有会话的事件：
   * 后台会话的运行不会因为用户切到别的对话就收不到进度。
   *
   * 实时投递的 seq 出现跳跃（SSE 慢连接被踢后的事件丢失）时，用 GetRunEvents
   * 按会话补齐：回放期间到达的实时事件先缓冲，补齐完再按序放行，重复项按事实标识去掉。
   */
  subscribe(currentSession: (() => string) | null, receive: (event: RuntimeEvent) => void) {
    const lastSeq = new Map<string, number>()      // run_id -> 实时 seq 高水位
    const liveRuns = new Set<string>()             // 本次订阅里跟踪过的 run
    const durableSeq = new Map<string, number>()   // session_id -> 回放 seq 高水位
    const seen = new Set<string>()                 // 已交付的持久化事件标识
    const buffers = new Map<string, RuntimeEvent[]>()
    const resyncing = new Set<string>()
    const needsAgain = new Set<string>()
    const sessionsSeen = new Set<string>()
    let lastAllSeq = 0

    const matches = (event: RuntimeEvent) => !currentSession || event.session_id === currentSession()
    // 实时 seq 按 (run, session) 记高水位：同一 run id 不应跨会话，但过滤掉的会话
    // 不能影响当前会话的投递。
    const seqKey = (event: RuntimeEvent) => event.run_id + '\u0000' + (event.session_id || '')

    /** true = 这条事实已经交付过。 */
    const remember = (event: RuntimeEvent) => {
      const key = eventIdentity(event)
      if (!key) return false
      if (seen.has(key)) return true
      seen.add(key)
      if (seen.size > MAX_SEEN) seen.delete(seen.values().next().value!)
      return false
    }

    const noteRun = (runID: string) => {
      if (!runID || liveRuns.has(runID)) return
      liveRuns.add(runID)
      if (liveRuns.size > MAX_RUNS) liveRuns.delete(liveRuns.values().next().value!)
    }

    const noteSession = (session: string) => {
      if (!session || sessionsSeen.has(session)) return
      sessionsSeen.add(session)
      if (sessionsSeen.size > MAX_RUNS) sessionsSeen.delete(sessionsSeen.values().next().value!)
    }

    const markDeliveredSeq = (event: RuntimeEvent) => {
      const key = seqKey(event)
      if (!Number.isSafeInteger(event.seq) || event.seq <= (lastSeq.get(key) || 0)) return
      lastSeq.set(key, event.seq)
      if (lastSeq.size > MAX_RUNS) lastSeq.delete(lastSeq.keys().next().value!)
    }

    const deliverLive = (event: RuntimeEvent) => {
      if (!event?.run_id) return
      if (!Number.isSafeInteger(event.seq) || event.seq <= (lastSeq.get(seqKey(event)) || 0)) return
      markDeliveredSeq(event)
      remember(event)
      if (matches(event)) receive(event)
    }

    const deliverReplay = (event: RuntimeEvent) => {
      if (!event?.run_id) return
      if (remember(event)) return
      if (matches(event)) receive(event)
    }

    /** 回放结束后放行缓冲的实时事件：回放已覆盖的按事实标识跳过。 */
    const flush = (session: string) => {
      const queued = buffers.get(session) || []
      buffers.delete(session)
      for (const event of queued) {
        const key = eventIdentity(event)
        if (key && seen.has(key)) {
          markDeliveredSeq(event)
          continue
        }
        deliverLive(event)
      }
    }

    const resync = async (session: string) => {
      if (!session) return
      if (resyncing.has(session)) {
        needsAgain.add(session)
        return
      }
      resyncing.add(session)
      try {
        do {
          needsAgain.delete(session)
          const after = durableSeq.get(session) || 0
          let resp: any
          try {
            resp = await this.transport.call('GetRunEvents', session, after, MAX_REPLAY)
          } catch (e) {
            console.warn('[AgentGo] 事件回放失败:', e instanceof Error ? e.message : e)
            break
          }
          if (!resp || resp.success === false) {
            console.warn('[AgentGo] 事件回放失败:', resp?.error || 'unknown error')
            break
          }
          const events: RunLogEvent[] = Array.isArray(resp.events) ? resp.events : []
          // 后端按 seq 升序返回；这里仍排一次，防止并发写入或其它传输打乱顺序。
          const ordered = events.slice().sort((a, b) => (Number(a?.seq) || 0) - (Number(b?.seq) || 0))
          let high = after
          for (const raw of ordered) {
            const seq = Number(raw?.seq)
            if (!Number.isSafeInteger(seq)) continue
            if (seq > high) high = seq
            if (seq <= after) continue // 后端已按 > after 过滤，双保险
            const event = runLogToEvent(raw)
            if (!event) continue
            // 第一次回放不补订阅之前的历史：只补本次订阅里跟踪过的 run。
            if (!liveRuns.has(event.run_id)) continue
            deliverReplay(event)
          }
          const stateSeq = Number(resp.run?.seq)
          durableSeq.set(session, Math.max(high, Number.isSafeInteger(stateSeq) ? stateSeq : 0))
        } while (needsAgain.has(session))
      } finally {
        resyncing.delete(session)
        flush(session)
      }
    }

    const handle = (raw: any) => {
      const event: RuntimeEvent = raw?.name === 'engine:event' ? raw.data : raw
      if (!event?.run_id) return
      const session = String(event.session_id || '')
      noteRun(event.run_id)
      noteSession(session)

      const seq = Number(event.seq)
      const safe = Number.isSafeInteger(seq)
      const gap = safe && lastAllSeq > 0 && seq > lastAllSeq + 1
      if (safe && seq > lastAllSeq) lastAllSeq = seq

      if (buffers.has(session) || resyncing.has(session)) {
        if (!buffers.has(session)) buffers.set(session, [])
        buffers.get(session)!.push(event)
        if (gap) needsAgain.add(session)
        return
      }
      // 投递序号是进程级的：跳跃可能来自别的会话丢事件。把见过的会话都补一遍，
      // 各会话的游标不同，不会重复回放。
      if (gap && session && sessionsSeen.size) {
        buffers.set(session, [event])
        for (const s of sessionsSeen) void resync(s)
        return
      }
      deliverLive(event)
    }

    return this.transport.on('engine:event', handle)
  }
}

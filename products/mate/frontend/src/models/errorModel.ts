// What a turn that went wrong leaves in the conversation, in plain words.
//
// The engine ends such a turn in one of two ways, and both reach the chat as ordinary assistant text:
//   - the agent run failed and so did the plain chat it falls back on: the shared store adds "错误: <the error>"
//     (to the reply under way, or on its own);
//   - the agent run failed but the plain chat worked: "[能力降级] 智能体运行失败（<the error>），以下回复由不带工具的
//     纯聊天生成：…" and then that answer (internal/bridge/message.go).
// The error is whatever the model gateway said, wrapped by the Go client: "[NodeRunError] error, status code: 401,
// status: 401 Unauthorized, message: Incorrect API key … node path: [node_1, ChatModel]". Someone in an office needs
// to know what to do about it, not read that, so it becomes a card (components/ErrorCard.tsx) with the original
// kept behind "技术详情". Pure, so it is unit-tested.
//
// The "错误: …" line is only ever in the page that was open when the turn failed: the engine does not keep it. A task
// opened later (or after a reload) shows the person's last message with nothing under it, so that case gets a card too
// ("silent"): honest about not knowing why, and just as able to try again.
import type { Message } from '@agentgo/stores/useChat'

export type FailureKind = 'auth' | 'quota' | 'rate' | 'model' | 'network' | 'timeout' | 'server' | 'long' | 'filtered' | 'broken' | 'silent'

export interface Failure {
  kind: FailureKind
  title: string
  hint: string
  /** What is worth trying first: the model settings, a new task, or just going again. */
  fix: 'settings' | 'new' | 'retry'
  /** The engine's own words, for whoever has to look into it. */
  detail: string
  /** The plain chat answered after the agent run failed: the reply that follows did not use any tool. */
  degraded: boolean
}

const COPY: Record<FailureKind, Pick<Failure, 'title' | 'hint' | 'fix'>> = {
  auth: { title: '模型密钥没有通过验证', hint: '密钥可能填错了、已经过期，或者没有使用这个模型的权限。到设置里核对一下。', fix: 'settings' },
  quota: { title: '模型账户的额度用完了', hint: '服务商那边的余额或额度不够了。充值后重试，或者在设置里换一个模型。', fix: 'settings' },
  rate: { title: '请求太频繁，被服务商限流了', hint: '等半分钟再试，或者在设置里换一个模型。', fix: 'retry' },
  model: { title: '找不到这个模型', hint: '接口地址或模型名称可能不对。到设置里检查一下。', fix: 'settings' },
  timeout: { title: '模型迟迟没有回应', hint: '服务商这会儿比较慢。可以重试，或者换一个更快的模型。', fix: 'retry' },
  server: { title: '模型服务暂时出了问题', hint: '问题在服务商那边，不是你的设置。过一会儿重试。', fix: 'retry' },
  network: { title: '连不上模型服务', hint: '请检查网络和代理设置，恢复后重试。', fix: 'retry' },
  long: { title: '对话太长，模型装不下了', hint: '新建一个任务重新开始，或者把要处理的文件拆小一些。', fix: 'new' },
  filtered: { title: '内容没有通过模型的审核', hint: '换一种说法，或者去掉敏感的内容后再试。', fix: 'retry' },
  broken: { title: '这个任务没有顺利完成', hint: '可以重试一次；反复出现的话，把下面的技术详情发给管理员。', fix: 'retry' },
  silent: { title: '这一轮没有得到回复', hint: '可能是出了错、被中途停止，或者回复时应用被关闭了。再试一次，通常就好了。', fix: 'retry' },
}

/** Said under the title when the reply that follows was written without tools (the engine's own warning, in plain words). */
export const DEGRADED_NOTE = '下面是模型直接写的文字回答，没有用到任何工具，不代表任务已经完成；失败之前的步骤可能已经做了一部分。'

// The status the gateway answered with, in the forms the Go client and the gateways use.
const STATUS = /status code:\s*(\d{3})|\bhttp (?:status )?(\d{3})\b|\b(\d{3}) (?:unauthorized|forbidden|payment required|not found|too many requests|internal server error|bad gateway|service unavailable|gateway timeout)/i

// Words that name the kind of failure. The first that matches wins, so the more specific kinds come first.
const WORDS: Array<[FailureKind, RegExp]> = [
  ['long', /context[_ ]length|maximum context|context window|too many tokens|token limit|prompt is too long|reduce the length|上下文.{0,6}(过长|超)/i],
  ['filtered', /content[_ ]filter|content[_ ]policy|content management|safety (system|policy)|sensitive content|敏感|审核未通过|违规/i],
  ['quota', /insufficient[_ ]?(quota|balance|funds)|exceeded your current quota|out of (credits|quota)|billing|arrears|payment required|余额|额度|欠费|充值/i],
  ['rate', /rate[_ ]?limit|too many requests|throttl|requests per (min|day)|请求(过于)?频繁|限流/i],
  ['auth', /invalid[_ ]?(api[_ ]?)?key|incorrect api key|api key (is )?(missing|not|invalid|required)|unauthori[sz]ed|authentication|forbidden|密钥|未授权/i],
  ['model', /model[_ ]?not[_ ]?found|model .{0,60}(does not exist|not found|is not supported|unavailable)|no such model|unknown model|invalid model/i],
  ['timeout', /timed? ?out|deadline exceeded|timeout|超时/i],
  ['server', /server[_ ]?error|bad gateway|service unavailable|overloaded|upstream|server is busy|服务繁忙/i],
  ['network', /dial tcp|no such host|connection (refused|reset|closed|aborted)|unexpected eof|\beof\b|failed to receive stream|unexpected end of json|invalid character|network|proxy|tls|x509|certificate|broken pipe|socket|网络/i],
]

// What a status means when the words do not say more.
function kindOfStatus(code: number): FailureKind | null {
  if (code === 401 || code === 403) return 'auth'
  if (code === 402) return 'quota'
  if (code === 404) return 'model'
  if (code === 408 || code === 504 || code === 524) return 'timeout'
  if (code === 413) return 'long'
  if (code === 429) return 'rate'
  if (code >= 500 && code <= 599) return 'server'
  return null
}

function statusOf(text: string): number {
  const m = STATUS.exec(text)
  return m ? Number(m[1] || m[2] || m[3]) : 0
}

// The Go client names the graph node an error came from: the model call is "ChatModel", a tool or anything else is
// not the model's doing and must not be blamed on the key or the network.
function fromTheModel(text: string): boolean {
  const node = /node path:\s*\[([^\]]*)\]/i.exec(text)
  return !node || /chatmodel/i.test(node[1])
}

/** Whether `text` reads like something the engine or a gateway says, as opposed to words that merely follow "错误: ". */
function readsAsEngineError(text: string): boolean {
  return statusOf(text) > 0 || WORDS.some(([, re]) => re.test(text))
    || /^\[|^发送失败|^未知错误|^(failed|error|rpc|post|get|put|dial|context|panic|runtime)\b|node path:/i.test(text)
}

/** The kind of failure the engine's words describe, and what to tell the person about it. */
export function describeFailure(detail: string, degraded = false): Failure {
  const text = detail.trim()
  const hit = WORDS.find(([, re]) => re.test(text))?.[0]
  let kind: FailureKind = 'broken'
  if (fromTheModel(text)) {
    // A status the gateway chose says more than a word that may be someone's own text echoed back, except where the
    // words are about something else entirely: a 429 that says "quota" is an empty account, not a rate limit.
    kind = hit === 'long' || hit === 'filtered' || hit === 'quota' ? hit : kindOfStatus(statusOf(text)) ?? hit ?? 'broken'
  }
  return { kind, ...COPY[kind], detail: text, degraded }
}

// "[能力降级] 智能体运行失败（<reason>），以下回复由不带工具的纯聊天生成：…。" then a blank line and the plain chat's answer.
const DEGRADED = /^\[能力降级\] 智能体运行失败（([\s\S]*?)），以下回复由不带工具的纯聊天生成：[^\n]*(?:\n\n([\s\S]*))?$/
// What the shared store appends to the reply under way (or posts on its own) when a run fails.
const ERROR_TAIL = /(?:^|\n\n)错误: ([\s\S]+)$/
// The engine squeezes the reason into one line and cuts it at 200 characters; what is left at the cut can be the
// separator line of dashes a gateway's message carries.
const tidyReason = (s: string) => s.replace(/\s*-{3,}(…)?\s*$/, '$1')

function failureRow(from: Message, failure: Failure): Message {
  return {
    role: 'assistant',
    type: 'text',
    content: '',
    // The turn rail marks a turn that ended in an error from this.
    status: 'error',
    meta: { failure },
    _key: from._key ? `${from._key}_failure` : undefined,
  }
}

/** The failure a row carries (put there by splitFailure), if it is one. */
export function failureOf(m: Message): Failure | null {
  const f = m.meta?.failure
  return f && typeof f === 'object' && typeof f.kind === 'string' ? (f as Failure) : null
}

/**
 * A finished assistant reply with a failure in it becomes the reply's own words (if any) and a row for the failure, in
 * the order they were meant to be read. Anything else comes back as it was.
 */
export function splitFailure(m: Message): Message[] {
  if (m.role !== 'assistant' || (m.type && m.type !== 'text') || m.streaming) return [m]
  const content = String(m.content ?? '')
  if (content.startsWith('[能力降级]')) {
    const degraded = DEGRADED.exec(content)
    if (degraded) {
      const rows = [failureRow(m, describeFailure(tidyReason(degraded[1]), true))]
      const answer = (degraded[2] ?? '').trim()
      if (answer) rows.push({ ...m, content: answer, html: undefined, _key: m._key ? `${m._key}_answer` : undefined })
      return rows
    }
  }
  if (!content.includes('错误: ')) return [m]
  const tail = ERROR_TAIL.exec(content)
  if (!tail || !readsAsEngineError(tail[1].trim())) return [m]
  const before = content.slice(0, tail.index).trimEnd()
  const rows: Message[] = before ? [{ ...m, content: before, html: undefined }] : []
  rows.push(failureRow(m, describeFailure(tail[1])))
  return rows
}

const isPersonText = (m: Message) => m.role === 'user' && (!m.type || m.type === 'text')

/** What the person last asked before row `index`: what "重试" sends again. */
export function lastPrompt(messages: Message[], index: number): { text: string; images: string[] } | null {
  for (let i = Math.min(index, messages.length) - 1; i >= 0; i--) {
    const m = messages[i]
    if (isPersonText(m) && String(m.content || '').trim()) {
      return { text: String(m.content), images: Array.isArray(m.meta?.images) ? [...m.meta.images] : [] }
    }
  }
  return null
}

/** Whether the person has said something after row `index`: the failure is then history, and "重试" is moot. */
export function movedOn(messages: Message[], index: number): boolean {
  return messages.slice(index + 1).some(isPersonText)
}

/**
 * The row to put at the end of a conversation whose last word is the person's while nothing is under way: that turn
 * never got a reply, and nothing says why. `busy` is any run, loading or question still going on.
 */
export function unansweredRow(messages: Message[], busy: boolean): Message | null {
  const last = messages[messages.length - 1]
  if (busy || !last || !isPersonText(last)) return null
  const failure: Failure = { kind: 'silent', ...COPY.silent, detail: '', degraded: false }
  return { role: 'assistant', type: 'text', content: '', meta: { failure }, _key: `${last._key ?? `n${messages.length}`}_silent` }
}

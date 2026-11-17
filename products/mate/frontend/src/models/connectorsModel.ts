// Connectors (MCP servers): what a card says, how the add/edit form becomes a request, and what to tell a person when a
// connection does not work. Pure, so all of it is tested without the page. The engine's own wording is English, so the
// reasons for a failure are put into words here; messages that are already Chinese (the form checks in Go) pass through.
import type { MCPConnector, MCPConnectorRequest, MCPTestResult } from '@agentgo/shared/ipc/types'

export type Kind = 'local' | 'remote'
export type Tone = 'ok' | 'warn' | 'bad' | 'off'

export const KIND_LABEL: Record<Kind, string> = { remote: '网址', local: '本机程序' }

export const BANNER_NOTE = '连接器提供的操作里，没有标明“只读”的会被当作有风险的操作，是否先问你，取决于“设置 → 安全中心”里选的确认方式。只添加你信任的来源。'

export const KIND_NOTE: Record<Kind, string> = {
  remote: '连接后，对方会收到我发给它的内容（比如要查的关键词）。目前支持不需要登录的服务，或用访问口令（Token）的服务；只能靠网页授权登录（OAuth）的暂时连不上。',
  local: '本机程序会用你的账号在这台电脑上运行，能读写你能读写的文件。只添加你信任的来源。',
}

export const OTHER_SOURCE_NOTE = '这个连接器不是在这里添加的（来自工作区的配置文件，或是我自己加的），这里只能查看。'

const NOT_STARTED_HINT = '可能是对方没有启动、网络不通，或地址、口令有变了。处理后点“重新连接”，会告诉你具体原因。'

/** A line for a connector that was on but did not connect at start-up (the log has the details, this page does not). */
export function startHint(c: Pick<MCPConnector, 'source' | 'enabled' | 'connected' | 'error'>): string {
  return c.source === 'user' && c.enabled && !c.connected && !c.error ? NOT_STARTED_HINT : ''
}

/** Looks like Chinese text already: the form checks in Go are written for people. */
const CJK = /[\u3400-\u9fff]/

function pick(raw: string, ...res: RegExp[]): boolean { return res.some(re => re.test(raw)) }

/** The reason a connection failed, in words for a person. Empty in, empty out. */
export function friendlyError(raw: string, kind?: Kind): string {
  const text = (raw ?? '').trim()
  if (!text) return ''
  if (CJK.test(text)) return text
  const low = text.toLowerCase()
  if (pick(low, /executable file not found/, /not recognized as an internal or external command/, /no such file or directory/, /cannot find the (file|path)/, /the system cannot find/)) {
    const program = /exec: "([^"]+)"/.exec(text)?.[1]
    return program
      ? `找不到程序“${program}”。请确认它已经安装好，或者把程序写成完整路径。`
      : '找不到要运行的程序。请确认它已经安装好，或者把程序写成完整路径。'
  }
  if (pick(low, /environment variable\(s\) .* not set/)) {
    const names = /variable\(s\) (.+?) referenced/.exec(text)?.[1]
    return names ? `配置里用到的环境变量还没有设置：${names}。` : '配置里用到的环境变量还没有设置。'
  }
  if (pick(low, /\b40[13]\b/, /unauthorized/, /forbidden/, /wants credentials/)) {
    return '对方拒绝了访问：请检查访问口令是否填对、有没有过期。如果它只支持网页授权登录（OAuth），这里暂时连不上。'
  }
  if (pick(low, /\b404\b/, /page not found/)) return '这个地址上没有找到服务（404），请检查地址和路径有没有写对。'
  if (pick(low, /no such host/, /name resolution/, /lookup .* (failed|no such)/, /getaddrinfo/)) return '找不到这个网址对应的主机：请检查拼写，以及这台电脑能不能上网。'
  if (pick(low, /connection refused/, /actively refused/, /connectex/, /connect: network is unreachable/)) {
    return '连不上这个地址：对方没有响应（服务没启动，或者地址、端口不对）。'
  }
  if (pick(low, /x509/, /certificate/, /tls: /)) return '没能建立加密连接：对方的安全证书有问题，或者地址应该用 http:// 而不是 https://。'
  if (pick(low, /deadline exceeded/, /timed out/, /timeout/)) {
    return kind === 'local'
      ? '等了很久程序也没有回应。第一次运行常常要先下载东西，可以过一会儿再试一次。'
      : '等了很久对方也没有回应，可能是网络不通或者对方太忙，稍后再试一次。'
  }
  if (pick(low, /already owned/, /duplicate tool name/)) return '它提供的工具和已有的工具重名了，换一个名字再试。'
  if (pick(low, /\beof\b/, /exit status/, /broken pipe/, /file already closed/, /process exited/)) {
    return '程序启动后马上退出了。可能是参数不对，或者缺少它需要的环境变量。'
  }
  if (pick(low, /invalid (header|mcp url)/, /absolute http\(s\) address/)) return '服务地址或请求头的格式不对，请检查后重填。'
  const short = text.replace(/^mcp: (connect|list|adapt) [^:]+: /, '').replace(/\s+/g, ' ')
  return `没能连上。对方返回的原因：${short.length > 160 ? `${short.slice(0, 160)}…` : short}`
}

/** One line for the card's state, and the dot's colour. */
export function statusOf(c: MCPConnector): { tone: Tone; text: string } {
  if (c.source === 'user' && !c.enabled) return { tone: 'off', text: '已停用' }
  if (c.connected) return { tone: 'ok', text: `已连接 · ${toolCountText(c.tools)}` }
  if (c.error) return { tone: 'bad', text: '没连上' }
  return { tone: 'warn', text: '启动时没连上' }
}

export function toolCountText(tools: string[] | null | undefined): string {
  const n = tools?.length ?? 0
  return n === 0 ? '没有提供工具' : `${n} 个工具`
}

/** The first few tool names, and how many more there are. */
export function toolPreview(tools: string[] | null | undefined, max = 4): { shown: string[]; more: number } {
  const list = tools ?? []
  return { shown: list.slice(0, max), more: Math.max(0, list.length - max) }
}

/** Where it lives, short enough for a card: the program, or the address without "https://". */
export function whereOf(c: MCPConnector): string {
  if (c.kind === 'local') return c.command
  return c.address.replace(/^https?:\/\//, '')
}

export function transportLabel(c: MCPConnector): string {
  if (c.kind === 'local') return ''
  return c.transport === 'sse' ? 'SSE' : c.transport === 'http' ? 'HTTP' : ''
}

export function connectedCount(list: MCPConnector[] | null | undefined): number {
  return (list ?? []).filter(c => c.connected).length
}

/** The connectors whose name, note, program, address or tools contain what was typed (case does not matter). */
export function filterConnectors(list: MCPConnector[] | null | undefined, query: string): MCPConnector[] {
  const all = list ?? []
  const q = query.trim().toLowerCase()
  if (!q) return all
  return all.filter(c => [c.name, c.description, c.command, c.address, ...(c.tools ?? [])].some(s => (s ?? '').toLowerCase().includes(q)))
}

/** Why the config file could not be read, in words for a person. */
export function configProblem(raw: string): string {
  const text = (raw ?? '').trim()
  if (!text) return ''
  if (/failed to parse|invalid character|unexpected end of json|cannot unmarshal/i.test(text)) return '里面的内容不是有效的 JSON，可能被手工改坏了。'
  if (/access is denied|permission denied/i.test(text)) return '没有权限读取它。'
  return text.length > 160 ? `${text.slice(0, 160)}…` : text
}

// ---------------------------------------------------------------- the add / edit form

export interface EnvRow { id: number; key: string; value: string; /** the engine already has a value for it */ saved: boolean }

export interface Draft {
  name: string
  kind: Kind
  description: string
  command: string
  /** One argument per line. */
  argsText: string
  env: EnvRow[]
  url: string
  /** '' = work it out, or http / sse. */
  transport: string
  token: string
  clearToken: boolean
  enabled: boolean
}

let rowSeq = 0
export function newEnvRow(key = '', saved = false): EnvRow { return { id: ++rowSeq, key, value: '', saved } }

/** A new connector starts as a web address, the common case; an existing one starts as it is (secrets are not known here). */
export function draftOf(c?: MCPConnector): Draft {
  if (!c) {
    return { name: '', kind: 'remote', description: '', command: '', argsText: '', env: [], url: '', transport: '', token: '', clearToken: false, enabled: true }
  }
  return {
    name: c.name, kind: c.kind, description: c.description, command: c.command, argsText: (c.args ?? []).join('\n'),
    env: (c.env_keys ?? []).map(k => newEnvRow(k, true)), url: '', transport: c.transport === 'http' || c.transport === 'sse' ? c.transport : '',
    token: '', clearToken: false, enabled: c.enabled,
  }
}

export function parseArgs(text: string): string[] {
  return text.split(/\r?\n/).map(s => s.trim()).filter(Boolean)
}

function plain(d: Draft) {
  return {
    name: d.name.trim(), kind: d.kind, description: d.description.trim(), command: d.command.trim(), args: parseArgs(d.argsText),
    env: d.env.filter(r => r.key.trim() || r.value).map(r => [r.key.trim(), r.value, r.saved]),
    url: d.url.trim(), transport: d.transport, token: d.token.trim(), clearToken: d.clearToken, enabled: d.enabled,
  }
}

/** Has the form been changed from how it was opened (`c` undefined = a new one, which starts empty). */
export function isDirty(c: MCPConnector | undefined, d: Draft): boolean {
  return JSON.stringify(plain(draftOf(c))) !== JSON.stringify(plain(d))
}

const NAME_RE = /^[A-Za-z0-9_-]{1,40}$/
const ENV_RE = /^[A-Za-z_][A-Za-z0-9_]*$/
const PATH_START = /^([A-Za-z]:[\\/]|\\\\|\/|\.{1,2}[\\/]|~[\\/])/

export function nameProblem(name: string, taken: string[]): string {
  const n = name.trim()
  if (!n) return '请给它起个名字'
  if (!NAME_RE.test(n)) return '名字只能用英文字母、数字、下划线和短横线，最长 40 个字符（它会成为工具名的一部分）'
  if (taken.includes(n)) return '已经有同名的连接器了，换个名字'
  return ''
}

/** The first thing wrong with the form, in words for a person; '' when it can be sent. */
export function problemOf(d: Draft, opts: { create: boolean; taken: string[]; hasAddress?: boolean }): string {
  if (opts.create) {
    const p = nameProblem(d.name, opts.taken)
    if (p) return p
  }
  if (d.description.trim().length > 200) return '说明太长了，请控制在 200 字以内'
  if (d.kind === 'local') {
    const cmd = d.command.trim()
    if (!cmd) return '请填写要运行的程序'
    // "npx -y pkg" is a program with arguments; "C:\Program Files\x.exe" and "/opt/my tool/run" are paths with spaces.
    if (/\s/.test(cmd) && !PATH_START.test(cmd)) return '程序名里不要带参数：把参数写到下面的“参数”里，每行一个'
    const seen = new Set<string>()
    for (const r of d.env) {
      const key = r.key.trim()
      if (!key && !r.value) continue
      if (!key) return '有一行环境变量缺少名字'
      if (!ENV_RE.test(key)) return `环境变量名“${key}”不对：只能用英文字母、数字和下划线，且不能以数字开头`
      if (seen.has(key)) return `环境变量“${key}”写了两次`
      seen.add(key)
      if (!r.value.trim() && !r.saved) return `请填写环境变量“${key}”的值`
    }
    return ''
  }
  const url = d.url.trim()
  if (!url) return opts.hasAddress ? '' : '请填写服务地址'
  if (!/^https?:\/\//i.test(url)) return '服务地址要以 http:// 或 https:// 开头'
  if (/\s/.test(url)) return '服务地址里不能有空格'
  return ''
}

/** The request for the form. Secrets are sent as typed; empty ones mean "keep what is saved". */
export function buildRequest(d: Draft, create: boolean): MCPConnectorRequest {
  const remote = d.kind === 'remote'
  const env: Record<string, string> = {}
  if (!remote) {
    for (const r of d.env) {
      const key = r.key.trim()
      if (key) env[key] = r.value
    }
  }
  return {
    create, name: d.name.trim(), kind: d.kind, description: d.description.trim(),
    command: remote ? '' : d.command.trim(), args: remote ? [] : parseArgs(d.argsText), env,
    url: remote ? d.url.trim() : '', transport: remote ? d.transport : '',
    token: remote ? d.token.trim() : '', clear_token: remote && d.clearToken, enabled: d.enabled,
  }
}

/** What the "test" button says about a result. */
export function testText(res: MCPTestResult, kind: Kind): { ok: boolean; text: string } {
  if (!res.ok) return { ok: false, text: friendlyError(res.error, kind) || '没有连上。' }
  const n = res.tools?.length ?? 0
  return { ok: true, text: n === 0 ? '连接成功，但对方没有提供任何工具。' : `连接成功，对方提供 ${n} 个工具。` }
}

/** A short line for a failed call that did not come with its own reason. */
export function errorText(e: unknown): string {
  const s = e instanceof Error ? e.message : typeof e === 'string' ? e : ''
  return s.trim() || '操作没有成功，请稍后再试。'
}

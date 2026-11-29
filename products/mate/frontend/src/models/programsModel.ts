// 连接器 → 自建程序: the small programs the assistant writes for you (a process app: a local program that keeps
// running and answers over HTTP, described by an agentgo-app.json). This is what the page shows about them and
// what it says before and after the three things a person can do: start, stop, check. Pure, so the wording can be
// tested without the page.
//
// What the engine does (read from internal/apps and internal/bridge/process_apps_ipc.go, not assumed):
//   - Starting runs the program's declared command on this computer and waits until it answers. It can end three
//     ways besides "started": it was already running here, something this runtime did not start already answers on
//     that address (it is used as it is, so its code is not necessarily the code on disk), or the address was taken
//     and the app was moved to a free one (the `note` says so).
//   - Stop only ends a program this runtime started; a program that was adopted is not touched.
//   - A check asks the running program what it can do and compares that with what it declared.

export type Risk = 'low' | 'medium' | 'high' | 'critical' | ''

export interface ProgramAction {
  name: string
  description: string
  mutating: boolean
  risk: Risk
}

export interface Program {
  name: string
  description: string
  enabled: boolean
  actions: ProgramAction[]
  /** The declaration says how to start it; without that it only works while something else keeps it running. */
  canStart: boolean
  running: boolean
  pid: number
  url: string
  /** How a program that was running ended, in the system's words; empty if it never ran or is still running. */
  exit: string
  logPath: string
  /** The command the page shows before it runs, one line. */
  command: string
  dir: string
  envNames: string[]
  startedAt: number
}

function str(v: unknown): string {
  return typeof v === 'string' ? v : v == null ? '' : String(v)
}

function riskOf(v: unknown): Risk {
  const r = str(v).trim().toLowerCase()
  return r === 'low' || r === 'medium' || r === 'high' || r === 'critical' ? r : ''
}

/** Rows as the backend returns them, safe to render: running ones first, then by name. */
export function normalizePrograms(raw: unknown): Program[] {
  if (!Array.isArray(raw)) return []
  const out: Program[] = []
  for (const r of raw) {
    if (!r || typeof r !== 'object') continue
    const o = r as Record<string, unknown>
    const name = str(o.name).trim()
    if (!name) continue
    const actions: ProgramAction[] = []
    if (Array.isArray(o.actions)) {
      for (const a of o.actions) {
        if (!a || typeof a !== 'object') continue
        const ao = a as Record<string, unknown>
        const an = str(ao.name).trim()
        if (an) actions.push({ name: an, description: str(ao.description), mutating: ao.mutating === true, risk: riskOf(ao.risk) })
      }
    }
    out.push({
      name,
      description: str(o.description),
      enabled: o.enabled !== false,
      actions,
      canStart: o.can_start === true,
      running: o.running === true,
      pid: Number(o.pid) || 0,
      url: str(o.url),
      exit: str(o.exit),
      logPath: str(o.log_path),
      command: str(o.command),
      dir: str(o.dir),
      envNames: Array.isArray(o.env_names) ? o.env_names.map(str).filter(Boolean) : [],
      startedAt: Number(o.started_at) || 0,
    })
  }
  return out.sort((a, b) => Number(b.running) - Number(a.running) || a.name.localeCompare(b.name))
}

export type Tone = 'ok' | 'idle' | 'warn'

/** The state chip on a program: what it is doing, and one line of what that means for the person. */
export function stateOf(p: Program): { label: string; tone: Tone; hint: string } {
  if (p.running) return { label: '运行中', tone: 'ok', hint: '' }
  if (!p.enabled) return { label: '已停用', tone: 'idle', hint: '它的说明文件把它关掉了，助理不会调用它。' }
  if (p.exit) return { label: '已退出', tone: 'warn', hint: `程序自己结束了：${p.exit}。可以重新启动，或让助理去查原因。` }
  if (!p.canStart) return { label: '需要手动启动', tone: 'idle', hint: '它没有写明怎么启动，需要你先自己把它开起来，助理才能用。' }
  return { label: '未运行', tone: 'idle', hint: '' }
}

/** What an action does to the outside world, in words: a reading, or something that changes data. */
export function riskLabel(a: ProgramAction): string {
  if (!a.mutating) return '只读'
  if (a.risk === 'high' || a.risk === 'critical') return '会改动数据，风险高'
  return '会改动数据'
}

export function actionTone(a: ProgramAction): 'read' | 'write' | 'danger' {
  if (!a.mutating) return 'read'
  return a.risk === 'high' || a.risk === 'critical' ? 'danger' : 'write'
}

/** "能读 3 项，能改动数据 1 项" for the line under the name. */
export function actionSummary(p: Program): string {
  if (p.actions.length === 0) return '没有声明可调用的功能'
  const writes = p.actions.filter(a => a.mutating).length
  const reads = p.actions.length - writes
  const parts: string[] = []
  if (reads) parts.push(`${reads} 项只读`)
  if (writes) parts.push(`${writes} 项会改动数据`)
  return parts.join('，')
}

/** The sentence over the list. */
export function headline(list: Program[]): string {
  if (list.length === 0) return '还没有自建程序'
  const running = list.filter(p => p.running).length
  return running === 0 ? `共 ${list.length} 个，都没有在运行` : `共 ${list.length} 个，${running} 个在运行`
}

/** "已运行 3 分钟" — only for a running program with a known start. `now` is a parameter so it can be tested. */
export function runningFor(p: Program, now: number = Math.floor(Date.now() / 1000)): string {
  if (!p.running || !p.startedAt) return ''
  const s = Math.max(0, now - p.startedAt)
  if (s < 60) return '刚启动'
  if (s < 3600) return `已运行 ${Math.floor(s / 60)} 分钟`
  if (s < 86400) return `已运行 ${Math.floor(s / 3600)} 小时`
  return `已运行 ${Math.floor(s / 86400)} 天`
}

/** What the confirm box says before a program is started: the real command, because this runs code on the computer. */
export function startConfirm(p: Program, restart: boolean): { title: string; message: string; okText: string } {
  const lines = [
    '这是助理为你写的本地程序。启动后它会在这台电脑上一直运行，直到你停掉它。',
    '',
    `将运行：${p.command}`,
    `所在文件夹：${p.dir}`,
  ]
  if (p.envNames.length) lines.push(`会设置环境变量：${p.envNames.join('、')}`)
  if (restart) lines.push('', '会先停掉正在运行的这一份，再用磁盘上现在的代码重新启动。')
  return { title: restart ? `重新启动「${p.name}」？` : `启动「${p.name}」？`, message: lines.join('\n'), okText: restart ? '重新启动' : '启动' }
}

export interface Outcome {
  tone: 'ok' | 'warn' | 'err'
  text: string
  /** The engine's own words, for whoever is helping; shown folded away. */
  detail: string
}

/** What to tell the person after a start. `res` is the backend's answer. */
export function startOutcome(res: unknown): Outcome {
  const o = (res && typeof res === 'object' ? res : {}) as Record<string, unknown>
  if (o.success === false) return { tone: 'err', text: friendlyError(str(o.error)), detail: str(o.error) }
  const note = str(o.note)
  const logTail = str(o.log_tail)
  const detail = [note, logTail].filter(Boolean).join('\n')
  switch (str(o.state)) {
    case 'already_running': return { tone: 'ok', text: '它已经在运行了。', detail }
    case 'adopted':
      return { tone: 'warn', text: '这个地址上已经有一个程序在回应，但不是从这里启动的，所以直接用了它。它用的代码不一定是磁盘上最新的；想换成最新的，先把那个程序关掉再启动。', detail }
    default:
      return { tone: note ? 'warn' : 'ok', text: note ? '已启动。原来的端口被别的程序占了，已经换到了一个空闲的端口。' : '已启动。', detail }
  }
}

/** After a stop. */
export function stopOutcome(res: unknown): Outcome {
  const o = (res && typeof res === 'object' ? res : {}) as Record<string, unknown>
  if (o.success === false) return { tone: 'err', text: friendlyError(str(o.error)), detail: str(o.error) }
  return o.stopped === true
    ? { tone: 'ok', text: '已停止。', detail: '' }
    : { tone: 'warn', text: '这里没有它在运行的那一份：它可能已经结束了，或者是别处启动的，这里无法关掉。', detail: '' }
}

export interface CheckLine {
  level: 'fail' | 'warn'
  what: string
  detail: string
  fix: string
}

export interface CheckView {
  ok: boolean
  headline: string
  /** Only what did not pass: a list of everything that did would bury the one thing that did not. */
  lines: CheckLine[]
}

/** The result of "检查": a one-line verdict and, if something is wrong, only the things that are. */
export function checkView(res: unknown): CheckView | Outcome {
  const o = (res && typeof res === 'object' ? res : {}) as Record<string, unknown>
  if (o.success === false) return { tone: 'err', text: friendlyError(str(o.error)), detail: str(o.error) }
  const checks = Array.isArray(o.checks) ? (o.checks as Array<Record<string, unknown>>) : []
  const lines: CheckLine[] = []
  for (const c of checks) {
    const level = str(c.level)
    if (level !== 'fail' && level !== 'warn') continue
    lines.push({ level, what: str(c.what), detail: str(c.detail), fix: str(c.fix) })
  }
  lines.sort((a, b) => (a.level === b.level ? 0 : a.level === 'fail' ? -1 : 1))
  const passed = Number(o.passed) || 0
  const failed = Number(o.failed) || lines.filter(l => l.level === 'fail').length
  const warned = Number(o.warned) || lines.filter(l => l.level === 'warn').length
  const ok = o.ok === true
  let headline: string
  if (ok && warned === 0) headline = `检查通过：${passed} 项都正常。`
  else if (ok) headline = `基本正常：${passed} 项通过，${warned} 项值得留意。`
  else headline = `有 ${failed} 项没通过${warned ? `，另有 ${warned} 项值得留意` : ''}。`
  return { ok, headline, lines }
}

export function isCheckView(v: CheckView | Outcome): v is CheckView {
  return 'headline' in v
}

/** The engine's messages are written for the agent; the ones a person can meet get a sentence they can act on. */
export function friendlyError(raw: string): string {
  const m = raw.toLowerCase()
  if (m.includes('agentgo_process_apps')) return '“自建程序”功能被关闭了，所以不能在这里启动。'
  if (m.includes('declares no start command')) return '它没有写明怎么启动，这里启动不了。可以让助理给它补上启动方式。'
  if (m.includes('working folder') && m.includes('does not exist')) return '程序所在的文件夹不见了，可能被移动或删除了。'
  if (m.includes('looks like a shell line')) return '它的启动方式写得不对，可以让助理检查并修正。'
  if (m.includes('no app named')) return '找不到这个程序，列表可能已经过期，请刷新。'
  if (m.includes('a start is already in progress')) return '它正在启动中，请稍等一会儿再看。'
  if (m.includes('exited before it answered')) return '程序一启动就退出了。展开详情能看到它自己输出的内容，可以把它发给助理去查。'
  if (m.includes('nothing answered at')) return '程序启动了，但等了很久都没有回应。展开详情能看到它输出的内容，可以让助理去查。'
  if (m.includes('microsoft store shim')) return '这台电脑上的 Python 只是 Windows 商店的占位，并没有真正装好。请先安装 Python。'
  if (m.includes('was not found on path')) return '电脑上找不到运行它所需要的程序（例如 Python），请先安装。'
  if (m.includes('only a loopback address')) return '它声明的地址不是这台电脑，这里不能启动。'
  return '这一步没成功。可以展开详情，把内容发给助理或维护人员。'
}

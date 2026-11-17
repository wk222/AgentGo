// The chat-apps page, as plain logic: which platforms come first and how each is described, the one line a card says
// about its state, the form draft and what it submits, and what to warn about before saving. No DOM, no calls.
import type { IMChannel, IMPlatform, IMSaveRequest } from '@agentgo/shared/ipc/types'

export type Tone = 'ok' | 'warn' | 'bad' | 'off'

export interface Status { tone: Tone; text: string }

/** A platform's name for people: the engine's label can carry a technical suffix, "微信（iLink）". */
export function labelOf(p: IMPlatform): string {
  const plain = p.label.replace(/\s*[（(][^）)]*[）)]\s*$/, '').trim()
  return plain || p.label
}

/** What an office reaches for first; a platform the engine adds later comes after these, in the engine's own order. */
const ORDER = ['weixin', 'wecom', 'dingtalk', 'feishu', 'telegram', 'discord']

export function orderPlatforms(list: readonly IMPlatform[] | null | undefined): IMPlatform[] {
  if (!Array.isArray(list)) return []
  const rank = (p: IMPlatform) => {
    const i = ORDER.indexOf(p.id)
    return i < 0 ? ORDER.length : i
  }
  return list
    .map((p, i) => ({ p, i }))
    .sort((a, b) => rank(a.p) - rank(b.p) || a.i - b.i)
    .map(x => x.p)
}

const BLURB: Record<string, string> = {
  weixin: '扫一下二维码就能连上，之后在微信里直接给助手发消息。',
  wecom: '用企业微信的智能机器人或群机器人接入。',
  dingtalk: '用钉钉的企业内部机器人接入。',
  feishu: '用飞书自建应用的机器人接入。',
  telegram: '用 Bot Token 接入，这台电脑需要能访问 Telegram。',
  discord: '用 Bot Token 接入，这台电脑需要能访问 Discord。',
}

export function blurbOf(p: IMPlatform): string {
  return BLURB[p.id] ?? '用机器人接入，之后在这个聊天软件里直接给助手发消息。'
}

const MARK: Record<string, string> = { weixin: '微', wecom: '企', dingtalk: '钉', feishu: '飞', telegram: 'T', discord: 'D' }

/** The single character on a platform's tile. */
export function markOf(p: IMPlatform): string {
  return MARK[p.id] ?? (Array.from(labelOf(p))[0] ?? '?')
}

/** The channel the engine reports for a platform, if one is set up. */
export function channelOf(channels: readonly IMChannel[] | null | undefined, id: string): IMChannel | undefined {
  return Array.isArray(channels) ? channels.find(c => c.platform === id) : undefined
}

/** An engine complaint in words for the person. The adapters answer in English with the config key ("app_id is
 *  required"); the ones we can recognise become "请填写「App ID」", anything else is shown as the engine said it. */
export function friendlyProblem(p: IMPlatform, text: string): string {
  return text.split('；').map(part => friendlyOne(p, part.trim())).filter(Boolean).join('；')
}

function friendlyOne(p: IMPlatform, raw: string): string {
  if (!raw) return ''
  const plain = raw.toLowerCase().startsWith(`${p.id}:`) ? raw.slice(p.id.length + 1).trim() : raw
  if (p.id === 'wecom' && /aibot/.test(plain) && /group robot/.test(plain) && /is required/.test(plain)) {
    return '请填写智能机器人的 Bot ID 和 Secret，或者群机器人的 Webhook 地址或 Key。'
  }
  const labels = new Map((p.fields ?? []).map(f => [f.key, f.label]))
  const one = plain.match(/^(\w+) is required$/)
  if (one && labels.has(one[1])) return `请填写「${labels.get(one[1])}」`
  const two = plain.match(/^(\w+) and (\w+) are required$/)
  if (two && labels.has(two[1]) && labels.has(two[2])) return `请填写「${labels.get(two[1])}」和「${labels.get(two[2])}」`
  return raw
}

/** The one line a card says about a platform. `c` is undefined when nothing is set up yet. */
export function statusOf(p: IMPlatform, c: IMChannel | undefined): Status {
  if (!c) return { tone: 'off', text: '还没有连接' }
  if (c.problems && c.problems.length > 0) return { tone: 'bad', text: `配置有问题：${c.problems.map(x => friendlyProblem(p, x)).join('；')}` }
  if (!c.enabled) return { tone: 'off', text: '已暂停' }
  if (p.qr_login && !c.logged_in) return { tone: 'warn', text: '还没有扫码登录' }
  if (!c.allow_all && c.allow_from.length === 0) return { tone: 'warn', text: '没有填允许的人，所有人发来的消息都会被拒绝' }
  if (!c.running) return { tone: 'warn', text: '正在连接……保存后会自动重连，也可以点页面右上角的「重新连接」' }
  if (c.allow_all) return { tone: 'warn', text: '已连接，任何人都能使用' }
  return { tone: 'ok', text: `已连接，${c.allow_from.length} 位用户可用` }
}

/** How many platforms are switched on, connected and free of problems right now (for the line under the title). */
export function connectedCount(platforms: readonly IMPlatform[], channels: readonly IMChannel[] | null | undefined): number {
  return platforms.filter(p => {
    const c = channelOf(channels, p.id)
    return c !== undefined && c.enabled && c.running && !(c.problems && c.problems.length > 0)
  }).length
}

/** What the person is editing for one platform. The allow-list is already split into ids. */
export interface Draft {
  enabled: boolean
  allowAll: boolean
  allowList: string[]
  /** One entry per field of the platform. A secret starts empty: the engine never sends its value back. */
  values: Record<string, string>
}

export function draftOf(p: IMPlatform, c: IMChannel | undefined): Draft {
  const values: Record<string, string> = {}
  for (const f of p.fields ?? []) values[f.key] = f.secret ? '' : c?.fields?.[f.key] ?? ''
  return { enabled: c ? c.enabled : true, allowAll: c?.allow_all ?? false, allowList: [...(c?.allow_from ?? [])], values }
}

/** Whether the draft differs from what is saved. A secret counts as changed as soon as something is typed in it. */
export function isDirty(p: IMPlatform, c: IMChannel | undefined, d: Draft): boolean {
  const base = draftOf(p, c)
  if (d.enabled !== base.enabled || d.allowAll !== base.allowAll) return true
  if (d.allowList.length !== base.allowList.length || d.allowList.some((v, i) => v !== base.allowList[i])) return true
  return (p.fields ?? []).some(f => (d.values[f.key] ?? '').trim() !== (base.values[f.key] ?? '').trim())
}

/** The request for saving a draft. A secret left empty is left out, which tells the engine to keep the saved one. */
export function buildRequest(p: IMPlatform, d: Draft): IMSaveRequest {
  const fields: Record<string, string> = {}
  for (const f of p.fields ?? []) {
    const v = (d.values[f.key] ?? '').trim()
    if (f.secret && !v) continue
    fields[f.key] = v
  }
  return { platform: p.id, enabled: d.enabled, allow_all: d.allowAll, allow_from: [...d.allowList], fields }
}

/** Switching a saved channel on or off. The engine clears a plain field that is missing, so the saved ones go back
 *  as they are; secrets are left out and stay as they were. */
export function toggleRequest(c: IMChannel, enabled: boolean): IMSaveRequest {
  return { platform: c.platform, enabled, allow_all: c.allow_all, allow_from: [...c.allow_from], fields: { ...c.fields } }
}

export interface Note { tone: 'warn' | 'danger'; text: string }

const ALLOW_ALL_NOTE = '「任何人都能用」已打开：谁找到这个机器人，谁就能让助手读写这台电脑上的文件、执行命令，还能在聊天里自己批准操作。'
const EMPTY_LIST_NOTE = '还没有填允许的人：保存后，所有人发来的消息都会被拒绝，并收到他自己的 ID，把这个 ID 填进来就行。'

/** What to say before saving. */
export function notesOf(p: IMPlatform, c: IMChannel | undefined, d: Draft): Note[] {
  if (d.allowAll) return [{ tone: 'danger', text: ALLOW_ALL_NOTE }]
  // A WeChat channel gets its person from the scan, so an empty list only matters once it is logged in.
  if (d.enabled && d.allowList.length === 0 && (!p.qr_login || c?.logged_in)) return [{ tone: 'warn', text: EMPTY_LIST_NOTE }]
  return []
}

/** Asked before saving with "anyone can use it" on. */
export const ALLOW_ALL_CONFIRM = {
  title: '让任何人都能使用这个机器人？',
  message: '打开后，任何找到这个机器人的人都能让助手读写这台电脑上的文件、执行命令，还能在聊天里自己批准操作。只有在你确定聊天里没有外人时才这样做；一般只需要在「允许的人」里填上你信任的人。',
  okText: '仍然开放',
  cancelText: '先不开放',
}

/** The line above the cards, always shown: what a connected bot can do, and who may use it by default. */
export const SAFETY_NOTE = '机器人默认谁也不理：只有你在「允许的人」里填了的人，才能让助手干活。助手能读写这台电脑上的文件、执行命令，所以请只放行你信任的人。'

/** The scan image, only when it is an inline picture: it comes from the engine and anything else is not put on the page. */
export function safeQr(url: string | undefined): string {
  return typeof url === 'string' && /^data:image\/(?:png|jpeg|gif|webp);base64,[A-Za-z0-9+/]+={0,2}$/.test(url) ? url : ''
}

/** The words an app user can send the bot, for the short guide at the foot of the page. */
export const COMMANDS: { cmd: string; text: string }[] = [
  { cmd: '/new', text: '开始新任务' },
  { cmd: '/stop', text: '中止正在做的事' },
  { cmd: '/approve', text: '批准待确认的操作' },
  { cmd: '/deny', text: '拒绝待确认的操作' },
  { cmd: '/help', text: '查看全部命令' },
]

/** The shown text of an error that came back from the engine (an Error, a string, or nothing useful). */
export function errorText(e: unknown): string {
  const s = e instanceof Error ? e.message : typeof e === 'string' ? e : ''
  return s.trim() || '操作没有成功，请稍后再试。'
}

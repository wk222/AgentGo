// 浏览器预览用的「自建程序」演示数据：助理写的本地小程序（process app）的列表、启动、停止、检查。
//
// 只在 localhost 预览（没有 Wails）时生效。状态存在 localStorage（agentgo-preview-programs），
// 刷新后还在，清掉即可复位。失败文案取自真实后端的原文（internal/apps/supervisor.go），
// 这样预览里看到的错误提示和真实环境走同一条文案路径。
import { readJSON, writeJSON } from './state'

const KEY = 'agentgo-preview-programs'
const NOW = () => Math.floor(Date.now() / 1000)

interface Demo {
  name: string
  description: string
  enabled: boolean
  can_start: boolean
  running: boolean
  pid: number
  url: string
  exit: string
  started_at: number
  command: string
  dir: string
  env_names: string[]
  actions: Array<{ name: string; description: string; mutating: boolean; risk: string }>
}

function seed(): Demo[] {
  const t = NOW()
  return [
    {
      name: 'report-bot', description: '把每天的工作日报整理好，发到指定的群里', enabled: true, can_start: true, running: false, pid: 0, url: '', exit: '', started_at: 0,
      command: 'python server.py', dir: 'D:\\work\\.agentgo\\apps\\report-bot', env_names: ['WEBHOOK_URL'],
      actions: [
        { name: 'list_groups', description: '列出可以发送的群', mutating: false, risk: '' },
        { name: 'preview_report', description: '生成今天的日报但不发送', mutating: false, risk: '' },
        { name: 'send_report', description: '把日报发到群里', mutating: true, risk: 'high' },
      ],
    },
    {
      name: 'price-watch', description: '每隔一会儿查一次竞品报价，有变化时记下来', enabled: true, can_start: true, running: true, pid: 20481, url: 'http://127.0.0.1:17891', exit: '', started_at: t - 12 * 60,
      command: 'python watch.py --interval 600', dir: 'D:\\work\\.agentgo\\apps\\price-watch', env_names: [],
      actions: [
        { name: 'latest', description: '最近一次的报价', mutating: false, risk: '' },
        { name: 'history', description: '历史变化', mutating: false, risk: '' },
      ],
    },
    {
      name: 'old-sync', description: '把共享盘上的表格同步到本地', enabled: true, can_start: true, running: false, pid: 0, url: '', exit: 'exit status 1', started_at: t - 3600,
      command: 'node sync.js', dir: 'D:\\work\\.agentgo\\apps\\old-sync', env_names: [],
      actions: [{ name: 'sync_now', description: '立刻同步一次', mutating: true, risk: 'medium' }],
    },
    {
      name: 'hand-tool', description: '一个别人写好的小工具，需要自己先打开', enabled: true, can_start: false, running: false, pid: 0, url: '', exit: '', started_at: 0,
      command: '', dir: '', env_names: [],
      actions: [{ name: 'convert', description: '格式转换', mutating: false, risk: '' }],
    },
  ]
}

const load = () => readJSON<Demo[]>(KEY, seed())
const save = (x: Demo[]) => writeJSON(KEY, x)

/** 返回 undefined 表示这条不归这里管。 */
export function mockPrograms(method: string, params: any[]): unknown {
  switch (method) {
    case 'ListProcessApps':
      return { success: true, enabled: true, apps: load(), preview: true }
    case 'StartProcessApp': {
      const name = String(params[0] || '')
      const list = load()
      const p = list.find(x => x.name === name)
      if (!p) return { success: false, error: `no app named "${name}"` }
      if (!p.can_start) return { success: false, error: `"${name}" declares no start command, so this runtime cannot start it; add "start": {"command": ["python", "server.py"]} to its agentgo-app.json, or start the program yourself` }
      if (name === 'old-sync') {
        return { success: false, error: `start "${name}": the program exited before it answered (exit status 1). Its output:\nTraceback (most recent call last):\n  File "sync.js", line 3\nError: ENOENT, no such file or directory 'Z:\\\\shared'` }
      }
      const already = p.running
      if (!already) { p.running = true; p.pid = 20000 + Math.floor(Math.random() * 9000); p.url = 'http://127.0.0.1:17890'; p.started_at = NOW(); p.exit = '' }
      save(list)
      return { success: true, ok: true, name, state: already && !params[1] ? 'already_running' : 'started', url: p.url, pid: p.pid, actions: p.actions.map(a => a.name), next: 'verify_process_app', preview: true }
    }
    case 'StopProcessApp': {
      const name = String(params[0] || '')
      const list = load()
      const p = list.find(x => x.name === name)
      const was = !!p?.running
      if (p && was) { p.running = false; p.pid = 0; p.url = ''; save(list) }
      return { success: true, ok: true, name, stopped: was, note: was ? 'stopped' : 'this runtime holds no running copy of it', preview: true }
    }
    case 'VerifyProcessApp': {
      const name = String(params[0] || '')
      const p = load().find(x => x.name === name)
      if (!p) return { success: false, error: `no app named "${name}"` }
      if (name === 'report-bot') {
        return {
          success: true, app: name, ok: false, passed: 6, failed: 1, warned: 1, skipped: 0, summary: '1 failed',
          checks: [
            { id: 'discover', level: 'pass', what: 'discover 返回了它声明的动作' },
            { id: 'action.send_report', level: 'fail', what: '动作 send_report 的路径 /api/send 返回 404', detail: 'POST /api/send → 404', fix: '在程序里补上 /api/send，或把声明里的 path 改成程序实际提供的路径' },
            { id: 'audit', level: 'warn', what: '没有找到审计文件 audit.jsonl', detail: '程序没有记录它做过什么', fix: '按协议在 data/audit.jsonl 里追加每次调用' },
          ],
          preview: true,
        }
      }
      return { success: true, app: name, ok: true, passed: 8, failed: 0, warned: 0, skipped: 1, checks: [{ id: 'discover', level: 'pass', what: 'ok' }], summary: 'ok', preview: true }
    }
    default:
      return undefined
  }
}

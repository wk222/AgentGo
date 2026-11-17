// 预览模式（浏览器直接打开前端）下的连接器，形状与 Go 的 ListMCPConnectors / SaveMCPConnector 一致。
// 约定：地址里含 "fail"、程序名里含 "missing" 时连接会失败，方便在预览里看到出错的样子。
import type { MCPConnector, MCPConnectorList, MCPConnectorRequest, MCPTestResult } from '../types'

const blank: MCPConnector = {
  name: '', kind: 'remote', source: 'user', enabled: true, connected: true, description: '', command: '', args: [],
  env_keys: [], address: '', transport: '', token_set: false, tools: [], error: '',
}

let connectors: MCPConnector[] = [
  { ...blank, name: 'notes', description: '我的笔记库', address: 'https://mcp.example.com/notes', transport: 'http', token_set: true, tools: ['search_notes', 'read_note', 'create_note'] },
  { ...blank, name: 'files', kind: 'local', description: '读写项目资料夹', command: 'npx', args: ['-y', '@example/files-mcp', 'D:\\Projects'], env_keys: ['ROOT_TOKEN'], connected: false, error: 'mcp: connect files: create: exec: "npx": executable file not found in %PATH%' },
  { ...blank, name: 'calendar', enabled: false, connected: false, description: '日程', address: 'https://mcp.example.com/calendar', transport: 'sse' },
  { ...blank, name: 'workspace-db', kind: 'local', source: 'other', command: 'sqlite-mcp', tools: ['query', 'list_tables'] },
]

function snapshot(): MCPConnectorList {
  return {
    config_path: 'C:\\Users\\preview\\AppData\\Local\\mate\\mcp_servers.json', problem: '',
    connectors: connectors.map(c => ({ ...c, args: [...c.args], env_keys: [...c.env_keys], tools: [...c.tools] })),
  }
}

export function mockMCPConnectors(): MCPConnectorList { return snapshot() }

function failure(req: MCPConnectorRequest): string {
  if (req.kind === 'remote' && req.url.includes('fail')) return `mcp: connect ${req.name}: Post "${req.url.split('?')[0]}": dial tcp 127.0.0.1:1: connectex: No connection could be made because the target machine actively refused it.`
  if (req.kind === 'local' && req.command.includes('missing')) return `mcp: connect ${req.name}: create: exec: "${req.command}": executable file not found in %PATH%`
  return ''
}

function toView(req: MCPConnectorRequest, old?: MCPConnector): MCPConnector {
  const remote = req.kind === 'remote'
  const keys = Object.keys(req.env)
  return {
    ...blank, name: req.name, kind: req.kind, enabled: req.enabled, connected: req.enabled,
    description: req.description,
    command: remote ? '' : req.command, args: remote ? [] : req.args.filter(Boolean), env_keys: remote ? [] : keys,
    address: remote ? (req.url ? req.url.split('?')[0] : old?.address ?? '') : '',
    transport: remote ? (req.transport || (req.enabled ? 'http' : '')) : (req.enabled ? 'stdio' : ''),
    token_set: remote ? (req.clear_token ? false : !!req.token || (old?.token_set ?? false)) : false,
    tools: req.enabled ? ['echo'] : [],
  }
}

export function mockSaveMCPConnector(req: MCPConnectorRequest): MCPConnectorList {
  const old = connectors.find(c => c.name === req.name)
  if (!/^[A-Za-z0-9_-]{1,40}$/.test(req.name)) throw new Error('名称只能用英文字母、数字、下划线和短横线，最长 40 个字符')
  if (req.create && old) throw new Error(`已经有叫「${req.name}」的连接器了，换个名字`)
  if (!req.create && !old) throw new Error('没有找到这个连接器，可能已被删除')
  if (req.enabled) {
    const why = failure(req)
    if (why) {
      if (old) connectors = connectors.map(c => c.name === req.name ? { ...c, error: why } : c)
      throw new Error(why)
    }
  }
  const next = toView(req, old)
  connectors = old ? connectors.map(c => c.name === req.name ? next : c) : [...connectors.filter(c => c.source === 'user'), next, ...connectors.filter(c => c.source === 'other')]
  return snapshot()
}

export function mockSetMCPConnectorEnabled(name: string, enabled: boolean): MCPConnectorList {
  const c = connectors.find(x => x.name === name && x.source === 'user')
  if (!c) throw new Error('只能启用或停用在这里添加的连接器')
  if (enabled && (c.address.includes('fail') || c.command.includes('missing'))) {
    const why = `mcp: connect ${name}: connection refused`
    connectors = connectors.map(x => x.name === name ? { ...x, error: why } : x)
    throw new Error(why)
  }
  connectors = connectors.map(x => x.name === name ? { ...x, enabled, connected: enabled, error: '', tools: enabled ? ['echo'] : [] } : x)
  return snapshot()
}

export function mockRemoveMCPConnector(name: string): MCPConnectorList {
  if (!connectors.some(c => c.name === name && c.source === 'user')) throw new Error('这个连接器不是在这里添加的，只能在它原来的位置删除')
  connectors = connectors.filter(c => c.name !== name)
  return snapshot()
}

export function mockTestMCPConnector(req: MCPConnectorRequest): MCPTestResult {
  if (req.kind === 'local' && !req.command.trim()) return { ok: false, error: '请填写要运行的程序', transport: '', tools: [] }
  if (req.kind === 'remote' && !req.url.trim() && !connectors.some(c => c.name === req.name && c.address)) return { ok: false, error: '请填写服务地址', transport: '', tools: [] }
  const why = failure(req)
  if (why) return { ok: false, error: why, transport: '', tools: [] }
  return { ok: true, error: '', transport: req.kind === 'local' ? 'stdio' : (req.transport || 'http'), tools: ['create_note', 'read_note', 'search_notes'] }
}

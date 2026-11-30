// 浏览器预览用的演示数据：给「后端有、界面刚接上」的那批方法一份能点的假数据。
//
// 只在 localhost 预览（没有 Wails）时生效，不影响真实后端。演示 ID 都以 demo- 开头，
// 这样不会和预览里真跑起来的审批 / 会话混在一起。状态存在 localStorage，刷新后还在；
// 清掉 agentgo-preview-extras 即可复位。
import { getMockSessions, readJSON, writeJSON } from './state'
import { getMockMemories, saveMockMemories } from './data'
import { mockPrograms } from './programs'

export const NOT_HANDLED = Symbol('not-handled')

const KEY = 'agentgo-preview-extras'
const NOW = () => Math.floor(Date.now() / 1000)

interface Extras {
  approvals: Array<Record<string, any>>
  questions: Array<Record<string, any>>
  subagents: Array<Record<string, any>>
  stoppedPlugins: string[]
  branch: string
}

function seed(): Extras {
  const t = NOW()
  return {
    approvals: [
      { approval_id: 'demo-ap-1', summary: '等待审批: shell', prompt: '等待审批: shell', tool_name: 'shell', arguments: '{"command":"go test ./internal/bridge/... -count=1"}', status: 'pending' },
    ],
    questions: [{ ID: 'demo-q-1', SessionID: 'demo-session', Prompt: '要把这次改动提交到哪个分支？' }],
    subagents: [
      { id: 'demo-sub-1', name: 'researcher', role: '研究员', system_prompt: '你是研究员子智能体：收集事实、列要点，避免臆测。', enabled: true, created_at: t, updated_at: t },
      { id: 'demo-sub-2', name: 'critic', role: '质疑者', system_prompt: '你是质疑者子智能体：找漏洞、风险与反例，简洁有力。', enabled: false, created_at: t, updated_at: t },
    ],
    stoppedPlugins: [],
    branch: 'main',
  }
}

const load = (): Extras => readJSON<Extras>(KEY, seed())
const save = (x: Extras) => writeJSON(KEY, x)

const PLUGINS = [
  { name: 'store', provides: ['db'], protected: true },
  { name: 'memory', provides: ['mem'], inject: ['db'] },
  { name: 'recall', inject: ['mem'] },
  { name: 'broken-demo', inject: ['nothing'], missing: ['nothing'], forceState: 'skipped' },
]

function pluginNodes(x: Extras) {
  return PLUGINS.map(p => {
    const stopped = x.stoppedPlugins.includes(p.name) || x.stoppedPlugins.some(s => (PLUGINS.find(q => q.name === s)?.provides ?? []).some(sv => (p.inject ?? []).includes(sv)))
    const state = (p as any).forceState || (stopped ? 'stopped' : 'running')
    return { name: p.name, state, provides: p.provides, inject: p.inject, missing: p.missing, protected: p.protected }
  })
}

const BRANCHES = ['main', 'feature/ui-polish', 'fix/stale-id', '+ other-worktree']

export function mockExtras(method: string, params: any[]): unknown {
  switch (method) {
    case 'ListPendingApprovals': return load().approvals
    case 'ListPendingQuestions': return load().questions
    case 'DiscardPendingQuestion': {
      const x = load(); const n = x.questions.length
      x.questions = x.questions.filter(q => q.ID !== params[0]); save(x)
      return x.questions.length < n
    }
    case 'ResolveApproval':
    case 'ResolveApprovalAsync': {
      if (!String(params[0] || '').startsWith('demo-')) return NOT_HANDLED
      const x = load(); x.approvals = x.approvals.filter(a => a.approval_id !== params[0]); save(x)
      return { success: true, preview: true, accepted: true }
    }

    case 'ListWorkflowRuns': {
      const t = NOW()
      return [
        { id: 'demo-run-3', workflow_id: 'demo-wf', input: '生成日报', output: '', status: 'failed', error: '节点 summarize 超时', created_at: t - 600, updated_at: t - 540 },
        { id: 'demo-run-2', workflow_id: 'demo-wf', input: '生成日报', output: '日报已生成', status: 'completed', created_at: t - 7200, updated_at: t - 7170 },
        { id: 'demo-run-1', workflow_id: 'demo-wf', input: '整理待办', output: '', status: 'running', error: '', created_at: t - 3 * 3600, updated_at: t - 3 * 3600 + 20 },
      ]
    }
    case 'GetWorkflowRun': {
      const t = NOW()
      const steps = params[0] === 'demo-run-3'
        ? [
            { id: 's1', run_id: 'demo-run-3', node_id: 'collect', node_type: 'tool', status: 'completed', output: '收集到 12 条', created_at: t - 600, updated_at: t - 590 },
            { id: 's2', run_id: 'demo-run-3', node_id: 'summarize', node_type: 'llm', status: 'failed', error: 'context deadline exceeded', created_at: t - 590, updated_at: t - 540 },
          ]
        : []
      return { success: true, run: { id: params[0] }, steps }
    }

    case 'ListSubagents': return load().subagents
    case 'UpsertSubagent': {
      const d = JSON.parse(String(params[0] || '{}'))
      if (!String(d.name || '').trim() || !String(d.system_prompt || '').trim()) return { success: false, error: 'subagent: name and system_prompt required' }
      const x = load()
      const id = d.id || 'demo-sub-' + Math.random().toString(36).slice(2, 7)
      const next = { ...d, id, created_at: d.created_at || NOW(), updated_at: NOW() }
      const i = x.subagents.findIndex(s => s.id === id)
      if (i >= 0) x.subagents[i] = next; else x.subagents.push(next)
      save(x)
      return { success: true, subagent: next }
    }
    case 'DeleteSubagent': {
      const x = load(); x.subagents = x.subagents.filter(s => s.id !== params[0] && s.name !== params[0]); save(x)
      return { success: true }
    }
    case 'SeedSubagents': {
      const x = load(); const have = new Set(x.subagents.map(s => s.name)); let seeded = 0
      for (const n of ['researcher', 'critic', 'synthesizer', 'app_builder', 'rpa_orchestrator']) {
        if (have.has(n)) continue
        x.subagents.push({ id: 'demo-sub-' + n, name: n, role: '内置', system_prompt: '（预览数据）' + n, enabled: true, created_at: NOW(), updated_at: NOW() })
        seeded++
      }
      save(x)
      return { success: true, seeded }
    }

    case 'ListPlugins': return pluginNodes(load())
    case 'PluginGraph': return { nodes: pluginNodes(load()), edges: [] }
    case 'PluginDump': return { success: true, nodes: pluginNodes(load()), edges: [{ from: 'broken-demo', to: '', service: 'nothing', resolved: false }], manifest_path: 'C:\\demo\\plugins.json', manifest_names: PLUGINS.map(p => p.name), manifest_missing: [] }
    case 'StopPlugin':
    case 'ReloadPlugin': {
      const x = load(); const name = String(params[0] || '')
      x.stoppedPlugins = x.stoppedPlugins.filter(n => n !== name)
      if (method === 'StopPlugin') x.stoppedPlugins.push(name)
      save(x)
      return { success: true, status: pluginNodes(x).find(n => n.name === name) }
    }

    case 'GetGatewayStatus':
      return { enabled: false, addr: '', endpoints: [], note: '' }
    case 'GetCapabilityInventory':
      return { success: true, format: 'json', counts: { tool: 42, skill: 6, workflow: 3, app: 5, agent: 2, channel: 1, memory: 0 } }

    case 'ListMemoriesByScope':
      return getMockMemories().filter((m: any) => m.status === 'active' && m.scope === params[0]).slice(0, Number(params[1] || 40))
    case 'UpdateMemory': {
      const patch = JSON.parse(String(params[0] || '{}'))
      const all = getMockMemories()
      const i = all.findIndex((m: any) => m.id === patch.id)
      if (i < 0) return { success: false, error: 'memory not found' }
      for (const k of ['content', 'modality', 'scope']) if (patch[k]) all[i][k] = patch[k]
      if (patch.importance > 0) all[i].importance = patch.importance
      all[i].updated_at = NOW()
      saveMockMemories(all)
      return { success: true, record: all[i] }
    }
    case 'LinkMemories': return { success: true }

    case 'WorkspaceGitBranches': {
      const x = load()
      return { success: true, current: x.branch, branches: BRANCHES.map(b => (b === x.branch ? b : b)), preview: true }
    }
    case 'ExecuteTerminalCommand': {
      // 只接管「读当前分支」这一条，让预览里切完分支后重新读取得到的是新分支，和真实环境一致。
      if (!String(params[0] || '').includes('git branch --show-current')) return NOT_HANDLED
      return { success: true, stdout: load().branch + '\n', stderr: '', exit_code: 0, preview: true }
    }
    case 'SearchSessions': {
      // Same rules as the backend: user and assistant text only, ASCII case ignored, one hit per conversation, newest first.
      const query = String(params[0] || '').trim()
      if (!query) return { success: true, query: '', hits: [] }
      const q = query.toLowerCase()
      const limit = Math.min(100, Math.max(1, Number(params[1]) || 30))
      const hits: any[] = []
      for (const s of [...getMockSessions()].sort((a: any, b: any) => String(b.updated_at).localeCompare(String(a.updated_at)))) {
        const found = (s.messages || []).filter((m: any) => (m.role === 'user' || m.role === 'assistant')
          && (!m.type || m.type === 'text') && String(m.content || '').toLowerCase().includes(q))
        if (!found.length) continue
        const m: any = found[found.length - 1]
        const text = String(m.content).replace(/\s+/g, ' ')
        const at = text.toLowerCase().indexOf(q)
        const from = Math.max(0, at - 24)
        const to = Math.min(text.length, at + q.length + 56)
        hits.push({
          session_id: s.id, title: s.title, message_id: String(m.id || ''), role: m.role, matches: found.length,
          snippet: `${from > 0 ? '…' : ''}${text.slice(from, to)}${to < text.length ? '…' : ''}`,
          created_at: Math.floor(Date.parse(String(s.updated_at)) / 1000) || 0,
        })
        if (hits.length >= limit) break
      }
      return { success: true, query, hits }
    }
    case 'WorkspaceGitCheckout': {
      const want = String(params[0] || '')
      if (!BRANCHES.includes(want)) return { success: false, output: `error: pathspec '${want}' did not match any file(s) known to git` }
      const x = load(); x.branch = want; save(x)
      return { success: true, output: `Switched to branch '${want}'` }
    }
    default: {
      const programs = mockPrograms(method, params)
      return programs === undefined ? NOT_HANDLED : programs
    }
  }
}

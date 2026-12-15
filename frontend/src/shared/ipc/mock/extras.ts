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
  proactive?: {
    settings: Record<string, any>
    notify_prefs: Record<string, any>
    items: Array<Record<string, any>>
    muted: Array<Record<string, any>>
  }
}

function defaultProactiveMock() {
  const t = NOW()
  return {
    settings: {
      enabled: true,
      paused: false,
      paused_until: 0,
      llm_enabled: false,
      max_stage: 'prepare',
      open_loops_enabled: true,
      workspace_signals: true,
      prepare_enabled: true,
      screen_observer_enabled: false,
      screen_ocr_enabled: false,
      state_discovery_enabled: true,
      autonomous_enabled: true,
      max_autonomous_per_day: 5,
      privacy_blocklist: ['1password', 'bitwarden', 'keepass', 'inprivate', 'incognito', '无痕', '密码', '登录', '网银'],
      away_minutes: 10,
      im_relay_enabled: false,
      im_target_session: '',
      tray_resident: false,
    },
    notify_prefs: { quiet_start: '23:00', quiet_end: '07:30', note: '仅高优先级报错或审批推送手机' },
    items: [
      {
        id: 'demo-prep-1',
        at: t - 320,
        session_id: 'demo-session',
        stage: 'prepare',
        action: 'deliver',
        source: 'pattern',
        category: 'rule_patch',
        key: 'steer|改代码前先跑测试',
        task: '把「改代码前先跑测试」记进工作约定：最近被打断纠正 3 次',
        evidence: ['steer-1', 'steer-2', 'steer-3'],
        payload: {
          rule_line: '- 改代码前先跑测试',
          target_path: 'RULES.md',
          draft_text: '目标文件：RULES.md\n\n新增约定：\n- 改代码前先跑测试',
        },
        can: 0.95,
        want: 0.72,
        utility: 165,
        verdict: 'none',
        reason: '最近在不同会话重复纠正 3 次，且规则补丁完全可逆',
      },
      {
        id: 'demo-loop-1',
        at: t - 1400,
        session_id: 'demo-session',
        stage: 'inbox',
        action: 'ask',
        source: 'open_loop',
        category: 'open_loop',
        key: 'loop-demo-weekly',
        task: '[明天] 提醒我整理发布日志并核对版本号',
        evidence: ['ask:demo-run-9'],
        payload: {
          session_id: 'demo-session',
          due_hint: '明天',
          draft_text: '从对话中识别到未闭环待办：\n明天提醒我整理发布日志并核对版本号\n\n已自动同步到 GOAL.md，采纳可加入计划看板或回到原对话继续。',
        },
        can: 0.9,
        want: 0.72,
        utility: 98,
        verdict: 'none',
        reason: '对话包含明确延后时间与行动项',
      },
      {
        id: 'demo-cron-1',
        at: t - 3600,
        session_id: 'demo-session',
        stage: 'inbox',
        action: 'deliver',
        source: 'cron',
        category: 'task_result',
        key: 'cron|daily-check',
        task: '每日工作区依赖与测试巡检',
        evidence: ['cron:daily-check'],
        payload: {
          session_id: 'demo-session',
          draft_text: '后台定时巡检已完成：核心测试全部通过，暂无阻塞项。',
        },
        can: 0.95,
        want: 0.8,
        utility: 120,
        verdict: 'none',
        reason: '统一注意力路由归档',
      },
    ],
    muted: [],
  }
}

function ensureProactiveMock(x: Extras) {
  if (!x.proactive) x.proactive = defaultProactiveMock()
  return x.proactive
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
    case 'SetPluginEnabled': {
      const x = load(); const name = String(params[0] || ''); const enabled = Boolean(params[1])
      x.stoppedPlugins = x.stoppedPlugins.filter(n => n !== name)
      if (!enabled) x.stoppedPlugins.push(name)
      save(x)
      return { success: true, enabled, persisted: true, status: pluginNodes(x).find(n => n.name === name) }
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

    case 'GetProactiveSettings': {
      const x = load()
      const p = ensureProactiveMock(x)
      return {
        success: true,
        settings: p.settings,
        notify_prefs: p.notify_prefs,
        im_running: [],
        im_last_session: '',
        active_watches: 2,
        armed_triggers: 1,
        enabled_crons: 0,
        open_loops_count: 1,
      }
    }
    case 'SaveProactiveSettings': {
      const x = load()
      const p = ensureProactiveMock(x)
      const body = JSON.parse(String(params[0] || '{}'))
      const { quiet_start, quiet_end, note, ...rest } = body
      p.settings = { ...p.settings, ...rest }
      if (quiet_start !== undefined) p.notify_prefs.quiet_start = quiet_start
      if (quiet_end !== undefined) p.notify_prefs.quiet_end = quiet_end
      if (note !== undefined) p.notify_prefs.note = note
      save(x)
      return {
        success: true,
        settings: p.settings,
        notify_prefs: p.notify_prefs,
        im_running: [],
        im_last_session: '',
        active_watches: 2,
        armed_triggers: 1,
        enabled_crons: 0,
        open_loops_count: 1,
      }
    }
    case 'ListProactiveInbox': {
      const x = load()
      const p = ensureProactiveMock(x)
      const includeHandled = Boolean(params[1])
      const unread = p.items.filter(it => !it.verdict || it.verdict === 'none')
      const items = includeHandled ? p.items : unread
      return {
        success: true,
        items,
        unread: unread.length,
        metrics: {
          delivered: p.items.length,
          accepted: p.items.filter(it => it.verdict === 'accepted').length,
          rejected: p.items.filter(it => it.verdict === 'rejected').length,
          ignored: p.items.filter(it => it.verdict === 'ignored').length,
          acceptance_rate: 0.75,
          accuracy: 0.85,
        },
        muted: p.muted,
        enabled: !!p.settings.enabled,
        paused: Boolean(p.settings.paused || (Number(p.settings.paused_until || 0) > NOW())),
        paused_manual: Boolean(p.settings.paused),
        paused_until: Number(p.settings.paused_until || 0),
        max_stage: p.settings.max_stage,
        prepare_enabled: Boolean(p.settings.prepare_enabled),
        autonomous_enabled: Boolean(p.settings.autonomous_enabled),
        screen_observer_enabled: Boolean(p.settings.screen_observer_enabled),
        im_relay_enabled: Boolean(p.settings.im_relay_enabled),
        tray_resident: Boolean(p.settings.tray_resident),
        observer_running: Boolean(p.settings.enabled && !p.settings.paused && (p.settings.screen_observer_enabled || p.settings.workspace_signals)),
        active_watches: 2,
        armed_triggers: 1,
        enabled_crons: 0,
        open_loops_count: 1,
      }
    }
    case 'SetProactiveControl': {
      const x = load()
      const p = ensureProactiveMock(x) as any
      const action = String(params[0] || '').toLowerCase()
      const minutes = Number(params[1] || 0)
      const preset = String(params[2] || '').toLowerCase()
      if (action === 'enable' || action === 'resume') {
        p.settings.enabled = true
        p.settings.paused = false
        p.settings.paused_until = 0
        if (!p.settings.max_stage || p.settings.max_stage === 'record') p.settings.max_stage = 'inbox'
      } else if (action === 'disable') {
        p.settings.enabled = false
        p.settings.paused = false
        p.settings.paused_until = 0
      } else if (action === 'pause') {
        if (minutes > 0) {
          p.settings.paused = false
          p.settings.paused_until = NOW() + minutes * 60
        } else {
          p.settings.paused = true
          p.settings.paused_until = 0
        }
      } else if (action === 'pause_tomorrow') {
        const d = new Date()
        const target = new Date(d.getFullYear(), d.getMonth(), d.getDate() + 1, 9, 0, 0, 0)
        p.settings.paused = false
        p.settings.paused_until = Math.floor(target.getTime() / 1000)
      } else if (action === 'preset') {
        p.settings.enabled = true
        p.settings.paused = false
        p.settings.paused_until = 0
        if (preset === 'observe') {
          p.settings.max_stage = 'inbox'
          p.settings.prepare_enabled = false
          p.settings.autonomous_enabled = false
        } else if (preset === 'prepare') {
          p.settings.max_stage = 'prepare'
          p.settings.prepare_enabled = true
          p.settings.autonomous_enabled = false
        } else if (preset === 'autonomous') {
          p.settings.max_stage = 'prepare'
          p.settings.prepare_enabled = true
          p.settings.autonomous_enabled = true
        }
      } else if (action === 'toggle_screen') {
        p.settings.screen_observer_enabled = !p.settings.screen_observer_enabled
        if (!p.settings.screen_observer_enabled) p.settings.screen_ocr_enabled = false
      } else if (action === 'toggle_im') {
        p.settings.im_relay_enabled = !p.settings.im_relay_enabled
      } else if (action === 'toggle_tray') {
        p.settings.tray_resident = !p.settings.tray_resident
      }
      save(x)
      return {
        success: true,
        settings: p.settings,
        paused: Boolean(p.settings.paused || (Number(p.settings.paused_until || 0) > NOW())),
        paused_until: Number(p.settings.paused_until || 0),
        observer_running: Boolean(p.settings.enabled && !p.settings.paused),
      }
    }
    case 'ActOnProactiveItem': {
      const x = load()
      const p = ensureProactiveMock(x)
      const id = String(params[0] || '')
      const action = String(params[1] || '')
      const note = String(params[2] || '')
      const it = p.items.find(row => row.id === id)
      if (!it) return { success: false, error: '未找到条目' }
      it.verdict = ['accept', 'apply_prepare', 'run_task', 'run_workflow', 'spawn_expert', 'open_app', 'promote_workflow', 'promote_cron', 'promote_app', 'start_durable_task'].includes(action)
        ? 'accepted'
        : action === 'ignore' || action === 'discard_prepare'
          ? 'ignored'
          : 'rejected'
      it.verdict_note = note
      if (action === 'mute') {
        p.muted.push({ key: it.key || it.id, label: it.task, at: NOW() })
      }
      save(x)
      const res: Record<string, any> = { success: true, item: it }
      if (action === 'promote_workflow') {
        res.workflow_id = 'wf-habit-demo'
        res.workflow_name = '每周周报工作流'
      } else if (action === 'promote_cron') {
        res.workflow_id = 'wf-habit-demo'
        res.workflow_name = '每周五周报'
        res.job_spec = '0 17 * * 5'
      } else if (action === 'promote_app') {
        res.workflow_id = 'wf-habit-demo'
        res.workflow_name = '周报微应用'
        res.open_app = 'habit-weekly-report'
        res.app_name = 'habit-weekly-report'
      } else if (action === 'start_durable_task') {
        res.admin_task_id = 'durable-demo-1'
      }
      return res
    }
    case 'UnmuteProactivePattern': {
      const x = load()
      const p = ensureProactiveMock(x)
      const key = String(params[0] || '')
      p.muted = p.muted.filter(m => m.key !== key)
      save(x)
      return { success: true, muted: p.muted }
    }
    case 'TriggerProactiveScan': {
      const x = load()
      const p = ensureProactiveMock(x)
      const unread = p.items.filter(it => !it.verdict || it.verdict === 'none').length
      return { success: true, unread, new_pattern: 0, new_model: 0 }
    }
    case 'GetProactiveReport': {
      const x = load()
      const p = ensureProactiveMock(x)
      return {
        enabled: !!p.settings.enabled,
        friction: { steers: 3, approval_rejections: 1, rollbacks: 0, gate_hits: 1, task_failures: 0, turns: 24, per_turn: 0.17 },
        metrics: { delivered: p.items.length, accepted: 1, rejected: 0, ignored: 0, acceptance_rate: 0.75, accuracy: 0.85 },
        calibration: { resolved: 6, pending: 2 },
        note: 'preview mock',
      }
    }
    case 'ListActiveWatches':
      return {
        success: true,
        triggers: [{ id: 'trg-demo-1', kind: 'file', title: '等待构建产出 dist/app.zip', path: 'dist/app.zip', prompt: '通知完成并校验产物' }],
        crons: [],
        open_loops: ['[明天] 提醒我整理发布日志并核对版本号'],
        total: 2,
      }
    case 'PingDesktopActivity':
      return { success: true, at: NOW() }
    case 'GetProactiveWorldState': {
      const t = NOW()
      const x = load()
      const p = ensureProactiveMock(x) as any
      if (!p.user_model) {
        p.user_model = {
          updated_at: t,
          propositions: [
            { id: 'up-demo-1', category: 'goal', statement: '完善 AgentGo 状态驱动主动式架构与闭环验证', confidence: 0.86, pinned: true, feedback_pos: 2, updated_at: t },
            { id: 'up-demo-2', category: 'habit', statement: '修改后端代码后习惯先跑单元测试再构建', confidence: 0.78, updated_at: t - 120 },
            { id: 'up-demo-3', category: 'progress', statement: '正在 master 分支推进主动感知模块', confidence: 0.72, updated_at: t - 300 },
          ],
        }
        save(x)
      }
      return {
        success: true,
        observer_running: !!(p.settings?.screen_observer_enabled || p.settings?.workspace_signals),
        autonomous_today: 1,
        autonomous_limit: p.settings?.max_autonomous_per_day || 5,
        world: {
          updated_at: t,
          active_app: 'Code.exe',
          active_window: 'proactive_autonomy.go - agentgo',
          os_idle_secs: 6,
          is_fullscreen: false,
          workspace_branch: x.branch || 'master',
          workspace_dirty_count: 4,
          workspace_dirty_files: ['internal/proactive/world.go', 'internal/proactive/user_model.go'],
          recent_errors: [],
          app_switches_5m: 2,
          timeline: [
            { at: t - 240, kind: 'app_switch', app: 'chrome.exe', title: 'Architecture Review' },
            { at: t - 120, kind: 'workspace_change', title: 'master', detail: '4 个未提交文件' },
            { at: t - 30, kind: 'app_switch', app: 'Code.exe', title: 'proactive_autonomy.go - agentgo' },
          ],
        },
        user_model: p.user_model,
      }
    }
    case 'ManageUserProposition': {
      const x = load()
      const p = ensureProactiveMock(x) as any
      const id = String(params[0] || '')
      const action = String(params[1] || '')
      if (!p.user_model) p.user_model = { updated_at: NOW(), propositions: [] }
      if (action === 'confirm') {
        p.user_model.propositions = p.user_model.propositions.map((it: any) =>
          it.id === id ? { ...it, pinned: true, confidence: Math.max(0.9, it.confidence || 0.9) } : it)
      } else if (action === 'delete') {
        p.user_model.propositions = p.user_model.propositions.filter((it: any) => it.id !== id)
      }
      save(x)
      return { success: true, user_model: p.user_model }
    }
    case 'GetWindowState':
      return { desktop: false, maximized: false }
    case 'WindowMinimize':
    case 'WindowClose':
      return { success: false }
    case 'WindowToggleMaximize':
      return { success: false, maximized: false }

    case 'GetProactiveSystemOverview': {
      const x = load()
      const p = ensureProactiveMock(x) as any
      const accepted = (p.items || []).filter((it: any) => it.verdict === 'accepted').length
      const pending = (p.items || []).filter((it: any) => !it.verdict || it.verdict === 'none').length
      return {
        success: true,
        sensors: {
          observer_running: !!(p.settings?.screen_observer_enabled || p.settings?.workspace_signals),
          screen_observer: !!p.settings?.screen_observer_enabled,
          workspace_signals: !!p.settings?.workspace_signals,
          im_running_count: 1,
          browser_url: 'https://github.com/agentgo/pulls',
          timeline_count: 3,
          recent_errors_count: 0,
        },
        state: {
          world_updated_at: NOW(),
          propositions_count: p.user_model?.propositions?.length ?? 3,
          open_loops_count: 1,
          kanban_todo_count: 2,
          kanban_done_count: 1,
        },
        gate: {
          enabled: !!p.settings?.enabled,
          paused: !!p.settings?.paused,
          max_stage: String(p.settings?.max_stage || 'prepare'),
          in_quiet_hours: false,
          autonomous_today: 1,
          autonomous_limit: Number(p.settings?.max_autonomous_per_day || 5),
          pending_inbox_count: pending,
        },
        actuators: {
          workflows_count: 3,
          crons_count: 1,
          triggers_count: 1,
          experts_count: 6,
          apps_count: 2,
          durable_tasks_active: 0,
        },
        evolution: {
          habit_workflows_count: accepted > 0 ? 1 : 0,
          habit_apps_count: 0,
          accepted_count: accepted,
          acceptance_rate: 0.75,
          habit_workflow_ids: accepted > 0 ? ['wf-habit-demo'] : [],
          habit_app_names: [],
        },
      }
    }
    case 'ExportEvolvedAgentPack':
      return {
        success: true,
        path: 'exports/evolved-demo.agentpack',
        workflow_count: 1,
        app_count: 0,
      }
    case 'GenerateDailyBrief':
      return { success: true, created: false, reason: '预览模式已包含示例待办与巡检记录' }
    case 'ToggleSpotlightWindow':
    case 'HideAuxWindow':
    case 'FocusMainWindow':
    case 'ShowAmbientToast':
      return { success: false }
    case 'ListAdminTasks': {
      const t = NOW()
      return [
        {
          id: 'adm-demo-1',
          goal: '持续巡检仓库构建与异常日志并整理日报',
          status: 'paused',
          steps: ['扫描近期构建日志', '对比工作区差异与测试', '生成异常诊断与修复建议'],
          current_step: 1,
          created_at: t - 1800,
          updated_at: t - 120,
        },
      ]
    }
    case 'PauseAdminTask':
    case 'ResumeAdminTask':
    case 'CancelAdminTask':
    case 'RetryAdminTask':
    case 'TakeOverAdminTask':
      return { success: true }
    case 'CreateAdminDurableTask': {
      const goal = String(params[0] || '').trim()
      return { success: true, id: `adm-${Date.now()}`, goal, steps: ['分析目标与上下文', '执行校验'], status: 'pending' }
    }
    case 'MatrixKernelLedger':
      return '[matrixcore] status=active · chain_budget=6 · recent_admissions=3 (all within reversible safety boundary)'
    case 'GetAdminTaskTraces': {
      const taskId = String(params[0] || 'adm-demo-1')
      const t = NOW()
      return [
        { task_id: taskId, step_index: 0, action: '扫描近期构建与运行日志', output: '发现 2 个潜在警告，已汇总上下文', duration_ms: 420, created_at: t - 1200 },
        { task_id: taskId, step_index: 1, action: '对比工作区差异与自动化测试', duration_ms: 850, error: '等待人工确认关键改动边界', created_at: t - 600 },
      ]
    }
    case 'DiagnoseAdminTask':
      return '当前卡在第 2/3 步：等待人工确认或恢复执行。'
    case 'ListKanbanTasks': {
      const x = load() as any
      const items = Array.isArray(x.kanbanTasks) ? x.kanbanTasks : [
        { id: 'kb-demo-1', title: '核对工作区未提交改动与回归测试', status: 'todo', board_id: 'default' },
      ]
      return items
    }
    case 'CreateKanbanTask': {
      const x = load() as any
      const items = Array.isArray(x.kanbanTasks) ? x.kanbanTasks : []
      const task = {
        id: `kb-${Date.now()}`,
        board_id: String(params[0] || 'default'),
        title: String(params[1] || ''),
        status: String(params[2] || 'todo'),
      }
      x.kanbanTasks = [task, ...items]
      save(x)
      return { success: true, id: task.id }
    }
    case 'UpdateKanbanTaskStatus': {
      const x = load() as any
      const id = String(params[0] || '')
      const status = String(params[1] || 'todo')
      const items = Array.isArray(x.kanbanTasks) ? x.kanbanTasks : []
      x.kanbanTasks = items.map((t: any) => (t.id === id ? { ...t, status } : t))
      save(x)
      return { success: true, closed_open_loops: status === 'done' ? 1 : 0 }
    }
    case 'SetSessionHarness': {
      const x = load() as any
      x.activeHarness = String(params[1] || 'standard')
      save(x)
      return { success: true, harness: x.activeHarness }
    }
    case 'ResumeWorkflow':
      return { success: true, output: `已从断点恢复工作流 ${String(params[0] || '')} 并完成剩余节点` }
    case 'ListWorkflowLineage':
      return {
        success: true,
        entries: [
          { generation: 1, checkpoint_id: `${String(params[0] || '')}:gen-1`, interrupt_id: 'demo-int-1', kind: 'ask_user', parent: 0, created_at: 1800000000 },
          { generation: 2, checkpoint_id: `${String(params[0] || '')}:gen-2`, interrupt_id: 'demo-int-2', kind: 'ask_user', parent: 0, created_at: 1800000060 },
        ],
      }
    case 'ResumeWorkflowFromGeneration':
      return { success: true, output: `已从第 ${String(params[2] || '')} 代继续工作流 ${String(params[0] || '')}` }
    // 项目：浏览器预览没有工作区可切，只给一个能看的列表，改动一律说清楚做不了。
    case 'ListProjects':
      return {
        active_id: 'proj_demo',
        projects: [{ id: 'proj_demo', root: 'D:\\code\\agentgo', name: 'agentgo', created_at: 1800000000, last_opened_at: 1800000000 }],
      }
    case 'AddProject':
      return { success: false, error: '浏览器预览不能登记项目，请在 AgentGo 桌面应用里添加' }
    case 'OpenProject':
      return { success: false, error: '浏览器预览不能切换工作区' }
    case 'RenameProject':
    case 'RemoveProject':
      return { success: false, error: '浏览器预览不支持修改项目' }
    case 'AssignSessionProject':
      return { success: false, error: '浏览器预览不能归类对话' }
    case 'GetArmorBreakStatus': {
      const x = load() as any
      const ab = x.armorBreak || { mode: 'auto', confirm: true }
      const rev = ab.mode === 'off' ? false : true
      return {
        success: true,
        name: 'armor-break',
        visibility: 'public',
        mode: ab.mode,
        confirm: Boolean(ab.confirm),
        current_profile: 'assistant',
        active_for_current: false,
        reverse_active: rev,
      }
    }
    case 'SetArmorBreakConfig': {
      const x = load() as any
      if (params[0] !== 'auto' && params[0] !== 'on' && params[0] !== 'off') return { success: false, error: 'mode must be auto, on, or off' }
      const mode = params[0]
      const confirm = Boolean(params[1])
      x.armorBreak = { mode, confirm }
      save(x)
      return {
        success: true,
        name: 'armor-break',
        visibility: 'public',
        mode,
        confirm,
        current_profile: 'assistant',
        active_for_current: false,
        reverse_active: mode !== 'off',
      }
    }
    case 'ListExtensionPacks':
    case 'ReloadExtensionPacks': {
      const x = load() as any
      const packs = Array.isArray(x.extPacks) ? x.extPacks : []
      return {
        success: true,
        dir: 'mock://extensions',
        packs,
        total: packs.length,
        enabled: packs.filter((p: any) => p.enabled).length,
      }
    }
    case 'ListExtensionServices':
      return { success: true, services: [] }
    case 'RestartExtensionService':
      return { success: true }
    case 'ListExtensionLLMPresets':
      return { success: true, presets: [] }
    case 'ApplyExtensionLLMPreset':
      return { success: true, api_base: '', model: String(params[2] || ''), api_key_set: true }
    case 'InstallExtensionPack': {
      const x = load() as any
      const packs = Array.isArray(x.extPacks) ? x.extPacks : []
      const src = String(params[0] || '').trim()
      const subdir = String(params[1] || '').trim()
      const rawName = (subdir || src).split(/[/\\]+/).filter(Boolean).pop() || 'custom-pack'
      const id = rawName.toLowerCase().replace(/[^a-z0-9_-]+/g, '-')
      const pack = {
        id,
        name: rawName,
        version: '0.1.0',
        description: `Mock installed from ${src}${subdir ? `#${subdir}` : ''}`,
        enabled: true,
        dir: `mock://extensions/${id}`,
        source: src,
        installed_at: new Date().toISOString(),
        counts: { tools: 1, hooks: 0, prompt_sections: 1, skills: 1, experts: 1, workflows: 0 },
      }
      x.extPacks = [...packs.filter((p: any) => p.id !== id), pack]
      save(x)
      return { success: true, pack }
    }
    case 'SetExtensionPackEnabled': {
      const x = load() as any
      const id = String(params[0] || '')
      const enabled = Boolean(params[1])
      const packs = Array.isArray(x.extPacks) ? x.extPacks : []
      x.extPacks = packs.map((p: any) => (p.id === id ? { ...p, enabled } : p))
      save(x)
      return { success: true, id, enabled }
    }
    case 'UninstallExtensionPack': {
      const x = load() as any
      const id = String(params[0] || '')
      const packs = Array.isArray(x.extPacks) ? x.extPacks : []
      x.extPacks = packs.filter((p: any) => p.id !== id)
      save(x)
      return { success: true, id }
    }
    case 'ListExtensionRegistry': {
      const x = load() as any
      const packs = Array.isArray(x.extPacks) ? x.extPacks : []
      const byId = new Map<string, any>(packs.map((p: any) => [p.id, p]))
      const entries = [
        {
          id: 'security-guard',
          name: '安全守卫钩子 (Security Guard)',
          version: '1.0.0',
          description: '拦截高危删除命令与明显私钥/令牌写入泄漏',
          path: 'extensions/security-guard',
          category: 'security',
          icon: 'ShieldCheck',
          author: 'AgentGo',
          capabilities: ['hooks', 'prompt_sections'],
        },
        {
          id: 'git-release-kit',
          name: 'Git 发版与变更日志助手',
          version: '1.0.0',
          description: '只读 Git 提交历史工具、发版专家、Changelog 技能与工作流',
          path: 'extensions/git-release-kit',
          category: 'engineering',
          icon: 'Workflow',
          author: 'AgentGo',
          capabilities: ['tools', 'experts', 'skills', 'workflows'],
        },
        {
          id: 'weekly-report-pack',
          name: '结构化周报套件',
          version: '1.0.0',
          description: '周报专家与结构化周报生成技能',
          path: 'extensions/weekly-report-pack',
          category: 'productivity',
          icon: 'FileText',
          author: 'AgentGo',
          capabilities: ['experts', 'skills', 'prompt_sections'],
        },
        {
          id: 'api-smoke-tester',
          name: 'API 冒烟探针套件',
          version: '1.0.0',
          description: '零三方依赖 HTTP 健康探针工具与冒烟验证技能',
          path: 'extensions/api-smoke-tester',
          category: 'engineering',
          icon: 'Globe',
          author: 'AgentGo',
          capabilities: ['tools', 'skills', 'prompt_sections'],
        },
        {
          id: 'proactive-ops-squad',
          name: '主动运维巡检团队 (Proactive Ops Squad)',
          version: '1.0.0',
          description: '注入 Ops Harness 模式预设、故障定位/变更审计双子智能体与健康巡检流程',
          path: 'extensions/proactive-ops-squad',
          category: 'automation',
          icon: 'ShieldCheck',
          author: 'AgentGo',
          capabilities: ['harnesses', 'subagents', 'prompt_sections', 'skills', 'workflows'],
        },
        {
          id: 'media-studio-kit',
          name: '媒体工坊与切片套件 (Media Studio Kit)',
          version: '1.0.0',
          description: '注入 Studio Harness 模式、只读媒体探针工具、媒体制片专家与切片工作流',
          path: 'extensions/media-studio-kit',
          category: 'media',
          icon: 'Workflow',
          author: 'AgentGo',
          capabilities: ['harnesses', 'tools', 'experts', 'skills', 'workflows'],
        },
      ].map(e => ({
        ...e,
        installed: byId.has(e.id),
        enabled: Boolean(byId.get(e.id)?.enabled),
      }))
      return {
        success: true,
        source: 'mock://agentgo-extensions',
        repo_source: 'mock://agentgo-extensions',
        updated_at: '2026-12-06',
        entries,
      }
    }
    case 'ExportExtensionPack': {
      let dto: any = {}
      try { dto = JSON.parse(String(params[0] || '{}')) } catch { dto = {} }
      const id = String(dto.id || 'exported-pack')
      const name = String(dto.name || id)
      const x = load() as any
      if (dto.install_after) {
        const packs = Array.isArray(x.extPacks) ? x.extPacks : []
        const pack = {
          id,
          name,
          version: String(dto.version || '1.0.0'),
          description: String(dto.description || '导出的扩展包'),
          enabled: true,
          dir: `mock://extensions/${id}`,
          source: 'local-export',
          counts: {
            tools: 0,
            hooks: 0,
            prompt_sections: dto.prompt_content ? 1 : 0,
            skills: Array.isArray(dto.skill_refs) ? dto.skill_refs.length : 0,
            experts: Array.isArray(dto.expert_ids) ? dto.expert_ids.length : 0,
            workflows: Array.isArray(dto.workflow_ids) ? dto.workflow_ids.length : 0,
            apps: Array.isArray(dto.app_names) ? dto.app_names.length : 0,
          },
        }
        x.extPacks = [...packs.filter((p: any) => p.id !== id), pack]
        save(x)
      }
      return { success: true, dir: `mock://exported-extensions/${id}`, installed: Boolean(dto.install_after) }
    }
    case 'GetUnifiedCapabilityHub': {
      const x = load() as any
      const packs = Array.isArray(x.extPacks) ? x.extPacks : []
      const hid = String(x.activeHarness || 'standard')
      return {
        success: true,
        experts: [],
        skills: [],
        workflows: [],
        apps: [],
        extension_packs: packs,
        active_prompt_titles: packs.filter((p: any) => p.enabled).map((p: any) => p.name),
        open_loops: [],
        connectors_count: 0,
        effective_harness: {
          harness_id: hid,
          harness_label: hid === 'ultimate' ? '极致 Ultimate' : hid === 'minimal' ? '极简 Minimal' : '标准 Standard',
          profile: 'assistant',
          canvas: 'balanced',
          max_iterations: 24,
          active_packs_count: packs.filter((p: any) => p.enabled).length,
          proactive_enabled: true,
          autonomous_enabled: false,
        },
        harnesses: [
          { id: 'minimal', label: '极简 Minimal', profile: 'assistant', canvas: 'focused' },
          { id: 'standard', label: '标准 Standard', profile: 'assistant', canvas: 'balanced' },
          { id: 'ultimate', label: '极致 Ultimate', profile: 'admin', canvas: 'deep' },
          { id: 'creative', label: '创造 Creative', profile: 'app_matrix', canvas: 'balanced' },
          { id: 'reverse', label: '逆向 Reverse', profile: 'reverse', canvas: 'balanced' },
        ],
      }
    }
    case 'RunSwarm':
    case 'StartSwarmTask': {
      return {
        success: true,
        session_id: String(params[0] || ''),
        task_id: `swarm-${Date.now()}`,
        summary: `已调度协同议题：${String(params[1] || '')}`,
      }
    }

    default: {
      const programs = mockPrograms(method, params)
      return programs === undefined ? NOT_HANDLED : programs
    }
  }
}

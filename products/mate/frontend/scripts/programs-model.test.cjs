const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const m = loadTs('src/models/programsModel.ts')

const row = (extra = {}) => ({
  name: 'report-bot', description: '把日报发到群里', enabled: true, can_start: true, running: false, pid: 0, url: '', exit: '',
  log_path: '', command: 'python "my server.py"', dir: 'D:\\apps\\report-bot', env_names: [], started_at: 0,
  actions: [
    { name: 'list_groups', description: '列出群', mutating: false, risk: '' },
    { name: 'send_report', description: '发送日报', mutating: true, risk: 'high' },
  ],
  ...extra,
})

test('rows are made safe: junk and nameless entries dropped, running first, then by name', () => {
  const list = m.normalizePrograms([row({ name: 'b' }), null, 'x', { name: '  ' }, row({ name: 'c', running: true }), row({ name: 'a' })])
  assert.deepEqual(list.map(p => p.name), ['c', 'a', 'b'])
  assert.deepEqual(m.normalizePrograms(undefined), [])
  assert.deepEqual(m.normalizePrograms({}), [])
})

test('an unknown risk word is kept as "not stated", and a missing field cannot throw', () => {
  const [p] = m.normalizePrograms([{ name: 'x', actions: [{ name: 'a', risk: 'extreme', mutating: true }, { description: 'no name' }], env_names: ['A', ''] }])
  assert.equal(p.actions.length, 1)
  assert.equal(p.actions[0].risk, '')
  assert.deepEqual(p.envNames, ['A'])
  assert.equal(p.enabled, true)
  assert.equal(p.canStart, false)
})

test('the state chip says what it is doing, and explains the ones that need a word', () => {
  const [stopped] = m.normalizePrograms([row()])
  assert.deepEqual(m.stateOf(stopped), { label: '未运行', tone: 'idle', hint: '' })
  const [up] = m.normalizePrograms([row({ running: true })])
  assert.equal(m.stateOf(up).label, '运行中')
  assert.equal(m.stateOf(up).tone, 'ok')
  const [off] = m.normalizePrograms([row({ enabled: false })])
  assert.equal(m.stateOf(off).label, '已停用')
  const [ended] = m.normalizePrograms([row({ exit: 'exit status 1' })])
  assert.equal(m.stateOf(ended).label, '已退出')
  assert.equal(m.stateOf(ended).tone, 'warn')
  assert.match(m.stateOf(ended).hint, /exit status 1/)
  const [manual] = m.normalizePrograms([row({ can_start: false, command: '' })])
  assert.equal(m.stateOf(manual).label, '需要手动启动')
})

test('running beats the other states: a program that is up is not "disabled" or "exited"', () => {
  const [p] = m.normalizePrograms([row({ running: true, enabled: false, exit: 'old' })])
  assert.equal(m.stateOf(p).label, '运行中')
})

test('an action says whether it only reads or changes data, and how bad', () => {
  const [p] = m.normalizePrograms([row({ actions: [
    { name: 'r', mutating: false, risk: '' }, { name: 'w', mutating: true, risk: 'medium' }, { name: 'd', mutating: true, risk: 'critical' }, { name: 'u', mutating: true, risk: '' },
  ] })])
  assert.deepEqual(p.actions.map(m.riskLabel), ['只读', '会改动数据', '会改动数据，风险高', '会改动数据'])
  assert.deepEqual(p.actions.map(m.actionTone), ['read', 'write', 'danger', 'write'])
})

test('the line under the name counts reads and writes, and says so when there are no actions', () => {
  const [p] = m.normalizePrograms([row()])
  assert.equal(m.actionSummary(p), '1 项只读，1 项会改动数据')
  const [none] = m.normalizePrograms([row({ actions: [] })])
  assert.equal(m.actionSummary(none), '没有声明可调用的功能')
  const [readOnly] = m.normalizePrograms([row({ actions: [{ name: 'a', mutating: false }] })])
  assert.equal(m.actionSummary(readOnly), '1 项只读')
})

test('the headline over the list', () => {
  const list = m.normalizePrograms([row({ name: 'a', running: true }), row({ name: 'b' })])
  assert.equal(m.headline([]), '还没有自建程序')
  assert.equal(m.headline(list), '共 2 个，1 个在运行')
  assert.equal(m.headline(list.filter(p => !p.running)), '共 1 个，都没有在运行')
})

test('how long it has been running, only while it is', () => {
  const now = 1_700_000_000
  const at = s => m.normalizePrograms([row({ running: true, started_at: now - s })])[0]
  assert.equal(m.runningFor(at(20), now), '刚启动')
  assert.equal(m.runningFor(at(180), now), '已运行 3 分钟')
  assert.equal(m.runningFor(at(7300), now), '已运行 2 小时')
  assert.equal(m.runningFor(at(90000), now), '已运行 1 天')
  assert.equal(m.runningFor(m.normalizePrograms([row({ started_at: now - 99 })])[0], now), '')
  assert.equal(m.runningFor(m.normalizePrograms([row({ running: true })])[0], now), '')
})

test('the confirm box shows the real command and folder before anything runs', () => {
  const [p] = m.normalizePrograms([row({ env_names: ['API_TOKEN', 'REGION'] })])
  const c = m.startConfirm(p, false)
  assert.equal(c.title, '启动「report-bot」？')
  assert.equal(c.okText, '启动')
  assert.match(c.message, /将运行：python "my server\.py"/)
  assert.match(c.message, /所在文件夹：D:\\apps\\report-bot/)
  assert.match(c.message, /API_TOKEN、REGION/)
  assert.doesNotMatch(c.message, /先停掉/)
  const again = m.startConfirm(p, true)
  assert.equal(again.okText, '重新启动')
  assert.match(again.message, /先停掉正在运行的这一份/)
})

test('a start says what happened; the odd outcomes are said plainly and carry the engine\'s note', () => {
  assert.deepEqual(m.startOutcome({ success: true, state: 'started' }), { tone: 'ok', text: '已启动。', detail: '' })
  assert.equal(m.startOutcome({ success: true, state: 'already_running' }).text, '它已经在运行了。')
  const adopted = m.startOutcome({ success: true, state: 'adopted' })
  assert.equal(adopted.tone, 'warn')
  assert.match(adopted.text, /不是从这里启动的/)
  const moved = m.startOutcome({ success: true, state: 'started', note: 'moved to port 17891' })
  assert.equal(moved.tone, 'warn')
  assert.match(moved.text, /换到了一个空闲的端口/)
  assert.equal(moved.detail, 'moved to port 17891')
})

test('a failed start gives a sentence for the engine\'s messages a person can meet, and keeps the original', () => {
  const cases = [
    ['process apps are switched off (AGENTGO_PROCESS_APPS=0), so programs cannot be started from here', /功能被关闭/],
    ['"x" declares no start command, so this runtime cannot start it; add "start"', /没有写明怎么启动/],
    ['start "x": working folder "D:\\gone" does not exist', /文件夹不见了/],
    ['start "x": a start is already in progress', /正在启动中/],
    ['start "x": the program exited before it answered (exit status 1). Its output:\nboom', /一启动就退出/],
    ['start "x": nothing answered at http://127.0.0.1:1 within 20s. The program must listen on PORT', /等了很久都没有回应/],
    ['"python" resolves to the Microsoft Store shim (C:\\x), which opens the Store', /Windows 商店的占位/],
    ['program "node" was not found on PATH; install it', /找不到运行它所需要的程序/],
    ['no app named "zz"', /找不到这个程序/],
  ]
  for (const [raw, want] of cases) {
    const out = m.startOutcome({ success: false, error: raw })
    assert.equal(out.tone, 'err', raw)
    assert.match(out.text, want, raw)
    assert.equal(out.detail, raw)
  }
  assert.match(m.startOutcome({ success: false, error: 'something new' }).text, /这一步没成功/)
})

test('a stop says when there was nothing of its own to stop', () => {
  assert.equal(m.stopOutcome({ success: true, stopped: true }).text, '已停止。')
  const none = m.stopOutcome({ success: true, stopped: false })
  assert.equal(none.tone, 'warn')
  assert.match(none.text, /无法关掉/)
  assert.equal(m.stopOutcome({ success: false, error: 'runtime unavailable' }).tone, 'err')
})

test('a check shows only what is wrong, failures before warnings', () => {
  const v = m.checkView({
    success: true, ok: false, passed: 7, failed: 1, warned: 1,
    checks: [
      { id: 'a', level: 'pass', what: '能访问' },
      { id: 'b', level: 'warn', what: '没有审计文件', detail: 'x', fix: '加上 audit' },
      { id: 'c', level: 'fail', what: '动作 send_report 不存在', detail: '404', fix: '补上这个路径' },
      { id: 'd', level: 'skip', what: '略过' },
    ],
  })
  assert.equal(m.isCheckView(v), true)
  assert.equal(v.ok, false)
  assert.equal(v.headline, '有 1 项没通过，另有 1 项值得留意。')
  assert.deepEqual(v.lines.map(l => l.what), ['动作 send_report 不存在', '没有审计文件'])
  assert.equal(v.lines[0].fix, '补上这个路径')
})

test('the check headline for a clean pass and for a pass with a warning', () => {
  assert.equal(m.checkView({ success: true, ok: true, passed: 9, warned: 0, checks: [] }).headline, '检查通过：9 项都正常。')
  assert.equal(m.checkView({ success: true, ok: true, passed: 8, warned: 1, checks: [{ level: 'warn', what: 'w' }] }).headline, '基本正常：8 项通过，1 项值得留意。')
})

test('a check that could not run is an error message, not a report', () => {
  const v = m.checkView({ success: false, error: 'no app named "zz"' })
  assert.equal(m.isCheckView(v), false)
  assert.equal(v.tone, 'err')
})

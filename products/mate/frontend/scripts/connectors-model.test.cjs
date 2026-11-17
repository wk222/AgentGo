const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const {
  BANNER_NOTE, KIND_LABEL, KIND_NOTE, OTHER_SOURCE_NOTE, buildRequest, configProblem, connectedCount, draftOf, errorText, filterConnectors, friendlyError,
  isDirty, nameProblem, newEnvRow, parseArgs, problemOf, startHint, statusOf, testText, toolCountText, toolPreview, transportLabel, whereOf,
} = loadTs('src/models/connectorsModel.ts')

const conn = (extra = {}) => ({
  name: 'notes', kind: 'remote', source: 'user', enabled: true, connected: true, description: '我的笔记',
  command: '', args: [], env_keys: [], address: 'https://mcp.example.com/notes', transport: 'http', token_set: true,
  tools: ['search', 'read', 'create'], error: '', ...extra,
})
const local = (extra = {}) => conn({
  name: 'files', kind: 'local', command: 'npx', args: ['-y', '@x/files'], env_keys: ['ROOT_TOKEN'], address: '', transport: 'stdio', token_set: false, ...extra,
})

test('engine failures are put into words, and what is already Chinese is left alone', () => {
  assert.equal(friendlyError(''), '')
  assert.equal(friendlyError(null), '')
  assert.equal(friendlyError(undefined), '')
  assert.equal(friendlyError('请填写服务地址'), '请填写服务地址')

  const missing = friendlyError('mcp: connect files: create: exec: "npx": executable file not found in %PATH%', 'local')
  assert.match(missing, /找不到程序“npx”/)
  assert.doesNotMatch(missing, /executable|PATH/)
  assert.match(friendlyError('start: no such file or directory'), /找不到要运行的程序/)

  const auth = friendlyError('mcp: connect notes: Unauthorized (the server wants credentials: add an Authorization header)', 'remote')
  assert.match(auth, /访问口令/)
  assert.match(auth, /OAuth/)
  assert.match(friendlyError('server returned 403'), /访问口令/)

  assert.match(friendlyError('dial tcp 127.0.0.1:1: connectex: No connection could be made because the target machine actively refused it.'), /对方没有响应/)
  assert.match(friendlyError('dial tcp: lookup nope.example: no such host'), /找不到这个网址对应的主机/)
  assert.match(friendlyError('x509: certificate signed by unknown authority'), /安全证书/)
  assert.match(friendlyError('404 page not found'), /404/)
  assert.match(friendlyError('context deadline exceeded', 'local'), /第一次运行/)
  assert.doesNotMatch(friendlyError('context deadline exceeded', 'remote'), /第一次运行/)
  assert.match(friendlyError('mcp: duplicate tool name "a_b"'), /重名/)
  assert.match(friendlyError('initialize: EOF', 'local'), /马上退出/)
  assert.equal(
    friendlyError('environment variable(s) NOTES_TOKEN, B referenced by the MCP config are not set'),
    '配置里用到的环境变量还没有设置：NOTES_TOKEN, B。',
  )
})

test('an unknown failure keeps the engine\'s reason, without its technical prefix and cut at a sensible length', () => {
  assert.equal(friendlyError('mcp: connect notes: something odd happened'), '没能连上。对方返回的原因：something odd happened')
  const long = friendlyError(`mcp: connect a: ${'x'.repeat(400)}`)
  assert.ok(long.endsWith('…'))
  assert.ok(long.length < 200)
})

test('the card says whether it is working, stopped, or did not come up', () => {
  assert.deepEqual(statusOf(conn()), { tone: 'ok', text: '已连接 · 3 个工具' })
  assert.deepEqual(statusOf(conn({ tools: [] })), { tone: 'ok', text: '已连接 · 没有提供工具' })
  assert.deepEqual(statusOf(conn({ enabled: false, connected: false })), { tone: 'off', text: '已停用' })
  assert.deepEqual(statusOf(conn({ connected: false, error: 'boom' })), { tone: 'bad', text: '没连上' })
  assert.deepEqual(statusOf(conn({ connected: false })), { tone: 'warn', text: '启动时没连上' })
  // Something running that came from elsewhere is simply running.
  assert.equal(statusOf(conn({ source: 'other', enabled: true, connected: true })).tone, 'ok')
  assert.equal(toolCountText(null), '没有提供工具')
  assert.equal(toolCountText(['a']), '1 个工具')
})

test('a connector that was on but did not come up at start-up gets a hint; every other state does not', () => {
  assert.match(startHint(conn({ connected: false })), /重新连接/)
  assert.equal(startHint(conn()), '', 'connected')
  assert.equal(startHint(conn({ enabled: false, connected: false })), '', 'switched off')
  assert.equal(startHint(conn({ connected: false, error: 'boom' })), '', 'a reason is shown instead')
  assert.equal(startHint(conn({ source: 'other', connected: false })), '', 'read-only ones cannot be retried here')
})

test('tools, where it lives, and the small facts on a card', () => {
  assert.deepEqual(toolPreview(['a', 'b', 'c', 'd', 'e', 'f']), { shown: ['a', 'b', 'c', 'd'], more: 2 })
  assert.deepEqual(toolPreview(['a'], 4), { shown: ['a'], more: 0 })
  assert.deepEqual(toolPreview(undefined), { shown: [], more: 0 })
  assert.equal(whereOf(conn()), 'mcp.example.com/notes')
  assert.equal(whereOf(local()), 'npx')
  assert.equal(transportLabel(conn()), 'HTTP')
  assert.equal(transportLabel(conn({ transport: 'sse' })), 'SSE')
  assert.equal(transportLabel(conn({ transport: '' })), '')
  assert.equal(transportLabel(local()), '')
  assert.equal(connectedCount([conn(), conn({ connected: false }), local()]), 2)
  assert.equal(connectedCount(null), 0)
})

test('the list can be searched by name, note, program, address or tool, ignoring case', () => {
  const list = [conn(), local(), conn({ name: 'calendar', description: '日程', address: 'https://cal.example.org/sse', tools: ['list_events'] })]
  assert.deepEqual(filterConnectors(list, '').map(c => c.name), ['notes', 'files', 'calendar'])
  assert.deepEqual(filterConnectors(list, '  ').map(c => c.name), ['notes', 'files', 'calendar'])
  assert.deepEqual(filterConnectors(list, 'NOTES').map(c => c.name), ['notes'], 'name, case-insensitive')
  assert.deepEqual(filterConnectors(list, '日程').map(c => c.name), ['calendar'], 'note')
  assert.deepEqual(filterConnectors(list, 'npx').map(c => c.name), ['files'], 'program')
  assert.deepEqual(filterConnectors(list, 'cal.example').map(c => c.name), ['calendar'], 'address')
  assert.deepEqual(filterConnectors(list, 'events').map(c => c.name), ['calendar'], 'tool')
  assert.deepEqual(filterConnectors(list, 'nothing-like-this'), [])
  assert.deepEqual(filterConnectors(null, 'x'), [])
})

test('an unreadable config file is explained in words for a person', () => {
  assert.equal(configProblem(''), '')
  assert.match(configProblem('failed to parse MCP config C:\\x\\mcp_servers.json: invalid character \'b\' looking for beginning of object key string'), /不是有效的 JSON/)
  assert.match(configProblem('open C:\\x: Access is denied.'), /没有权限/)
  assert.equal(configProblem('something else'), 'something else')
  assert.ok(configProblem('x'.repeat(400)).endsWith('…'))
})

test('a new form starts as an empty web address; an existing one starts as it is, with no secret in it', () => {
  const fresh = draftOf()
  assert.equal(fresh.kind, 'remote')
  assert.equal(fresh.enabled, true)
  assert.equal(fresh.name, '')

  const d = draftOf(local())
  assert.equal(d.name, 'files')
  assert.equal(d.argsText, '-y\n@x/files')
  assert.deepEqual(d.env.map(r => [r.key, r.value, r.saved]), [['ROOT_TOKEN', '', true]])
  assert.equal(d.transport, '', 'stdio is not a choice of the web form')

  const r = draftOf(conn({ transport: 'sse' }))
  assert.equal(r.url, '', 'the saved address may carry a key, so it is not handed back')
  assert.equal(r.token, '')
  assert.equal(r.transport, 'sse')
  assert.equal(draftOf(conn({ enabled: false })).enabled, false)
})

test('arguments come one per line, blank lines and Windows line ends ignored', () => {
  assert.deepEqual(parseArgs(' -y \r\n\r\n@x/files\n  \n'), ['-y', '@x/files'])
  assert.deepEqual(parseArgs(''), [])
})

test('the form is dirty only when something was changed or typed', () => {
  assert.equal(isDirty(undefined, draftOf()), false)
  const fresh = draftOf()
  fresh.name = 'a'
  assert.equal(isDirty(undefined, fresh), true)

  assert.equal(isDirty(local(), draftOf(local())), false)
  const typed = draftOf(conn())
  typed.token = 'new'
  assert.equal(isDirty(conn(), typed), true)
  const removed = draftOf(local())
  removed.env = []
  assert.equal(isDirty(local(), removed), true)
  const added = draftOf(local())
  added.env.push(newEnvRow('B'))
  assert.equal(isDirty(local(), added), true)
  const blankRow = draftOf(local())
  blankRow.env.push(newEnvRow())
  assert.equal(isDirty(local(), blankRow), false, 'an empty row is not a change')
  const off = draftOf(conn())
  off.enabled = false
  assert.equal(isDirty(conn(), off), true)
})

test('a name is checked for being empty, odd, or taken', () => {
  assert.match(nameProblem('  ', []), /起个名字/)
  assert.match(nameProblem('我的笔记', []), /英文字母/)
  assert.match(nameProblem('a b', []), /英文字母/)
  assert.match(nameProblem('a'.repeat(41), []), /40/)
  assert.match(nameProblem('notes', ['notes']), /同名/)
  assert.equal(nameProblem(' my-notes_2 ', ['notes']), '')
})

test('the form says the first thing wrong, and nothing when it can be sent', () => {
  const create = (d, taken = []) => problemOf(d, { create: true, taken })
  const web = (extra = {}) => ({ ...draftOf(), name: 'notes', url: 'https://x.test/mcp', ...extra })
  const prog = (extra = {}) => ({ ...draftOf(), name: 'files', kind: 'local', command: 'npx', ...extra })

  assert.equal(create(web()), '')
  assert.match(create(web({ name: '' })), /名字/, 'the name is checked first')
  assert.match(create(web(), ['notes']), /同名/)
  assert.match(create(web({ url: '' })), /服务地址/)
  assert.match(create(web({ url: 'ftp://x.test' })), /http/)
  assert.match(create(web({ url: 'https://x.test/a b' })), /空格/)
  assert.match(create(web({ description: '字'.repeat(201) })), /200/)
  // Editing keeps the saved address when the field is left empty.
  assert.equal(problemOf(web({ url: '' }), { create: false, taken: [], hasAddress: true }), '')
  assert.match(problemOf(web({ url: '' }), { create: false, taken: [], hasAddress: false }), /服务地址/)
  // Editing does not re-check the name (it cannot change).
  assert.equal(problemOf(web({ name: '' }), { create: false, taken: ['x'], hasAddress: true }), '')

  assert.equal(create(prog()), '')
  assert.match(create(prog({ command: ' ' })), /程序/)
  assert.match(create(prog({ command: 'npx -y @x/files' })), /参数/, 'arguments belong in their own box')
  assert.equal(create(prog({ command: 'C:\\Program Files\\node\\node.exe' })), '', 'a path with spaces is a program')
  assert.equal(create(prog({ command: '/usr/local/my tool/run' })), '')
})

test('environment variables are checked row by row', () => {
  const prog = env => ({ ...draftOf(), name: 'files', kind: 'local', command: 'npx', env })
  const check = env => problemOf(prog(env), { create: true, taken: [] })
  const row = (key, value, saved = false) => ({ ...newEnvRow(key, saved), value })

  assert.equal(check([row('TOKEN', 'abc')]), '')
  assert.equal(check([row('TOKEN', '', true)]), '', 'a saved value is kept when left empty')
  assert.equal(check([newEnvRow()]), '', 'an untouched row is ignored')
  assert.match(check([row('TOKEN', '')]), /请填写环境变量“TOKEN”的值/)
  assert.match(check([row('', 'abc')]), /缺少名字/)
  assert.match(check([row('1X', 'v')]), /环境变量名“1X”不对/)
  assert.match(check([row('A B', 'v')]), /不对/)
  assert.match(check([row('A', '1'), row('A', '2')]), /写了两次/)
})

test('the request carries only what belongs to the kind, and empty secrets mean "keep"', () => {
  const remote = { ...draftOf(), name: ' notes ', description: ' d ', url: ' https://x.test/mcp ', transport: 'sse', token: ' tok ', clearToken: true }
  assert.deepEqual(buildRequest(remote, true), {
    create: true, name: 'notes', kind: 'remote', description: 'd', command: '', args: [], env: {},
    url: 'https://x.test/mcp', transport: 'sse', token: 'tok', clear_token: true, enabled: true,
  })

  const prog = {
    ...draftOf(local()), name: 'files', argsText: '-y\n\n@x/files', url: 'https://ignored', token: 'ignored', clearToken: true,
    env: [{ ...newEnvRow('ROOT_TOKEN', true), value: '' }, { ...newEnvRow('B'), value: 'v' }, newEnvRow()],
  }
  assert.deepEqual(buildRequest(prog, false), {
    create: false, name: 'files', kind: 'local', description: '我的笔记', command: 'npx', args: ['-y', '@x/files'],
    env: { ROOT_TOKEN: '', B: 'v' }, url: '', transport: '', token: '', clear_token: false, enabled: true,
  })
})

test('a trial reports how many tools it found, or why it did not work', () => {
  assert.deepEqual(testText({ ok: true, error: '', transport: 'http', tools: ['a', 'b'] }, 'remote'), { ok: true, text: '连接成功，对方提供 2 个工具。' })
  assert.deepEqual(testText({ ok: true, error: '', transport: 'http', tools: [] }, 'remote'), { ok: true, text: '连接成功，但对方没有提供任何工具。' })
  const bad = testText({ ok: false, error: 'dial tcp: connection refused', transport: '', tools: [] }, 'remote')
  assert.equal(bad.ok, false)
  assert.match(bad.text, /对方没有响应/)
  assert.equal(testText({ ok: false, error: '', transport: '', tools: [] }, 'remote').text, '没有连上。')
})

test('the wording says 应用, the way the tab and the page call it', () => {
  assert.match(OTHER_SOURCE_NOTE, /^这个应用/)
  assert.match(BANNER_NOTE, /^应用提供的操作/)
  assert.equal(nameProblem('notes', ['notes']), '已经有同名的应用了，换个名字')
})

test('words for the page: kinds, and the notes about trust', () => {
  assert.equal(KIND_LABEL.remote, '网址')
  assert.equal(KIND_LABEL.local, '本机程序')
  assert.match(KIND_NOTE.remote, /OAuth/)
  assert.match(KIND_NOTE.local, /信任/)
  assert.equal(errorText(new Error(' 不行 ')), '不行')
  assert.equal(errorText({}), '操作没有成功，请稍后再试。')
})

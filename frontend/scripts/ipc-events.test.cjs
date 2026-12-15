const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const ts = require('typescript')

// Go → 前端的事件契约（清单 events 段由 Go 导出：事件名、engine 事件类型、载荷 key 上界）。
const ROOT = path.resolve(__dirname, '../..')
const events = JSON.parse(fs.readFileSync(path.join(ROOT, 'frontend/src/shared/ipc/ipc-manifest.json'), 'utf8')).events
const NAMES = new Set(events.names)
const TYPES = new Set(events.engineTypes)
const KEYS = new Set(events.payloadKeys)
const NAMESPACES = new Set(events.names.map(n => n.split(':')[0]))

function listSources(dir, out = []) {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    if (e.name === 'node_modules' || e.name === 'dist') continue
    const p = path.join(dir, e.name)
    if (e.isDirectory()) listSources(p, out)
    else if (/\.(ts|tsx)$/.test(e.name)) out.push(p)
  }
  return out
}
const SRC = [path.join(ROOT, 'frontend/src'), path.join(ROOT, 'products/mate/frontend/src')].flatMap(d => listSources(d))
const rel = f => path.relative(ROOT, f).replace(/\\/g, '/')
const parseText = (name, text) => ts.createSourceFile(name, text, ts.ScriptTarget.ES2020, true, name.endsWith('x') ? ts.ScriptKind.TSX : ts.ScriptKind.TS)

// 不是 Go 推送事件、只是长得像 "ns:name" 的字符串。必须写原因。
const NOT_EVENTS = {
  'ask:demo-run-9': '浏览器预览 mock 里的审批 ID，不是事件名',
}

// 前端字符串里落在“事件命名空间”（Go 事件的 ns:）里、却不是 Go 会发的事件名：多半是拼写错误。
function unknownEventNames(sf) {
  const bad = []
  const visit = n => {
    if (ts.isStringLiteralLike(n) && /^[a-z0-9]+:[A-Za-z0-9_.-]+$/.test(n.text)) {
      if (NAMESPACES.has(n.text.split(':')[0]) && !NAMES.has(n.text) && !NOT_EVENTS[n.text]) {
        const { line } = sf.getLineAndCharacterOfPosition(n.getStart())
        bad.push(sf.fileName + ':' + (line + 1) + ' ' + n.text)
      }
    }
    ts.forEachChild(n, visit)
  }
  visit(sf)
  return bad
}

// applyRuntimeEvent（engine:event 的唯一消费者）里的 event.type 分支取值与 p.<key> 读取。
function applyFnFacts(sf) {
  let fn
  const find = n => {
    if (ts.isVariableDeclaration(n) && ts.isIdentifier(n.name) && n.name.text === 'applyRuntimeEvent') fn = n.initializer
    ts.forEachChild(n, find)
  }
  find(sf)
  if (!fn) return null
  const types = new Set(), reads = new Set()
  const visit = n => {
    if (ts.isBinaryExpression(n) && n.operatorToken.kind === ts.SyntaxKind.EqualsEqualsEqualsToken) {
      if (n.left.getText(sf) === 'event.type' && ts.isStringLiteralLike(n.right)) types.add(n.right.text)
    }
    if (ts.isPropertyAccessExpression(n) && ts.isIdentifier(n.expression) && n.expression.text === 'p') reads.add(n.name.text)
    ts.forEachChild(n, visit)
  }
  visit(fn)
  return { types, reads }
}

test('events manifest comes from Go', () => {
  assert.ok(NAMES.size >= 15, 'too few event names: ' + NAMES.size)
  for (const n of ['engine:event', 'chat:paused', 'terminal:data', 'proactive:updated']) assert.ok(NAMES.has(n), n)
  for (const t of ['status', 'token', 'tool_call', 'tool_result', 'approval_request', 'done']) assert.ok(TYPES.has(t), t)
})

test('every event name the frontend mentions in an event namespace is a name Go really emits', () => {
  const bad = SRC.flatMap(f => unknownEventNames(parseText(f, fs.readFileSync(f, 'utf8'))).map(s => s.replace(f, rel(f))))
  assert.deepEqual(bad, [])
})

test('applyRuntimeEvent only branches on real engine event types and reads real payload keys', () => {
  const file = path.join(ROOT, 'frontend/src/stores/useChat.ts')
  const facts = applyFnFacts(parseText(file, fs.readFileSync(file, 'utf8')))
  assert.ok(facts, 'applyRuntimeEvent not found (renamed? update this test)')
  assert.ok(facts.types.size >= 6, 'did not find the event.type branches: ' + [...facts.types])
  assert.ok(facts.reads.size >= 10, 'did not find the payload reads: ' + [...facts.reads])
  assert.deepEqual([...facts.types].filter(t => !TYPES.has(t)), [], 'frontend branches on event types Go never emits')
  assert.deepEqual([...facts.reads].filter(k => !KEYS.has(k)), [], 'frontend reads payload keys Go never sets')
})

// 变异：把拼错的事件名 / 事件类型 / 载荷 key 放进合成源码，上面的提取器必须能看到它们。
test('the extractors would catch typos (mutation)', () => {
  const sf = parseText('probe.ts', [
    "const a = 'chat:chnuk'",
    "const ok = 'chat:paused'",
    "const applyRuntimeEvent = (st, event) => {",
    "  const p = event.payload || {}",
    "  if (event.type === 'tool_cal') { p.dleta }",
    "  else if (event.type === 'token') { p.delta }",
    "}",
  ].join('\n'))
  assert.deepEqual(unknownEventNames(sf).map(s => s.split(' ')[1]), ['chat:chnuk'])
  const f = applyFnFacts(sf)
  assert.deepEqual([...f.types].filter(t => !TYPES.has(t)), ['tool_cal'])
  assert.deepEqual([...f.reads].filter(k => !KEYS.has(k)), ['dleta'])
})

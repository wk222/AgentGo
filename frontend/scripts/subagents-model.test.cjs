// 子智能体管理模型单测：校验（含同名拦截）、保存载荷、排序、补齐内置、结论。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/extensions/subagentsModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

const def = (over = {}) => ({ id: 'sub_1', name: 'critic', system_prompt: 'p', enabled: true, created_at: 111, ...over })

test('校验：名字和系统提示必填', () => {
  assert.match(m.validateDraft({ ...m.emptyDraft(), system_prompt: 'x' }, []), /名字/)
  assert.match(m.validateDraft({ ...m.emptyDraft(), name: 'a', system_prompt: '  ' }, []), /系统提示/)
  assert.equal(m.validateDraft({ ...m.emptyDraft(), name: 'a', system_prompt: 'x' }, []), '')
})

test('校验：同名（忽略大小写和空格）拦截，因为删除是按名字匹配的', () => {
  const existing = [def({ id: 'sub_1', name: 'Critic' })]
  const err = m.validateDraft({ ...m.emptyDraft(), name: ' critic ', system_prompt: 'x' }, existing)
  assert.match(err, /同名的会一起被删/)
})

test('校验：编辑自己不算重名', () => {
  const existing = [def({ id: 'sub_1', name: 'critic' })]
  const draft = m.draftFrom(existing[0])
  assert.equal(m.validateDraft(draft, existing), '')
})

test('载荷：enabled 必带；更新时带回 created_at；文本已去空白', () => {
  const orig = def({ created_at: 999 })
  const body = JSON.parse(m.toPayload({ ...m.draftFrom(orig), name: ' critic ', enabled: false }, orig))
  assert.equal(body.enabled, false)
  assert.equal(body.created_at, 999)
  assert.equal(body.name, 'critic')
  assert.equal(body.id, 'sub_1')
  const fresh = JSON.parse(m.toPayload({ ...m.emptyDraft(), name: 'n', system_prompt: 'p' }))
  assert.equal(fresh.id, '')
  assert.equal('created_at' in fresh, false)
  assert.equal(fresh.enabled, true)
})

test('排序：启用的在前，同组按名字', () => {
  const list = [def({ id: '1', name: 'b', enabled: false }), def({ id: '2', name: 'z' }), def({ id: '3', name: 'a' })]
  assert.deepEqual(m.sortSubagents(list).map(d => d.id), ['3', '2', '1'])
  assert.deepEqual(m.sortSubagents(null), [])
})

test('补齐内置：列出缺的', () => {
  assert.deepEqual(m.missingBuiltins([]), m.BUILTIN_NAMES)
  const have = m.BUILTIN_NAMES.slice(0, 3).map((n, i) => def({ id: String(i), name: n }))
  assert.deepEqual(m.missingBuiltins(have), ['app_builder', 'rpa_orchestrator'])
  assert.equal(m.isBuiltin('critic'), true)
  assert.equal(m.isBuiltin('mine'), false)
})

test('结论文字', () => {
  assert.match(m.subagentsHeadline([]), /还没有子智能体/)
  assert.equal(
    m.subagentsHeadline([def(), def({ id: '2', enabled: false })]),
    '共 2 个，1 个启用。停用的不会被群体讨论（swarm）选用。',
  )
})

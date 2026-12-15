// 分支切换模型单测：解析（分离头指针、worktree 前缀）、过滤、切换前检查。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/workspace/branchModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

test('解析：当前分支排最前，其余按名字，重复去掉', () => {
  const r = m.normalizeBranches('master', ['dev', 'master', 'alpha', 'dev'])
  assert.deepEqual(r.items.map(b => b.name), ['master', 'alpha', 'dev'])
  assert.equal(r.items[0].current, true)
  assert.equal(r.current, 'master')
  assert.equal(r.detached, false)
})

test('解析：分离头指针——那一行不是分支，当前为空，没有任何一项标成当前', () => {
  const r = m.normalizeBranches('(HEAD detached at abc123)', ['(HEAD detached at abc123)', 'main'])
  assert.equal(r.detached, true)
  assert.equal(r.current, '')
  assert.deepEqual(r.items.map(b => b.name), ['main'])
  assert.equal(r.items.some(b => b.current), false)
})

test('解析：别的 worktree 里的分支（"+ " 前缀）去掉前缀并标记，不会把 "+ x" 当分支名', () => {
  const r = m.normalizeBranches('main', ['main', '+ feature'])
  const f = r.items.find(b => b.name === 'feature')
  assert.ok(f)
  assert.equal(f.elsewhere, true)
  assert.equal(r.items.some(b => b.name.startsWith('+')), false)
})

test('解析：空输入不抛错', () => {
  assert.deepEqual(m.normalizeBranches(undefined, null), { current: '', detached: false, items: [] })
})

test('过滤：不分大小写，空查询返回全部', () => {
  const items = m.normalizeBranches('a', ['Feature-X', 'fix-y', 'a']).items
  assert.deepEqual(m.filterBranches(items, 'FEAT').map(b => b.name), ['Feature-X'])
  assert.equal(m.filterBranches(items, '  ').length, 3)
})

const item = (over = {}) => ({ name: 'dev', current: false, elsewhere: false, ...over })

test('切换前：就是当前分支 / 在别的 worktree → 不许', () => {
  assert.match(m.preflight(item({ current: true }), 0, 0).blocked, /已经在/)
  assert.match(m.preflight(item({ elsewhere: true }), 0, 0).blocked, /worktree/)
})

test('切换前：有没保存的文件 → 不许，并说清为什么', () => {
  const p = m.preflight(item(), 2, 5)
  assert.match(p.blocked, /2 个文件还没保存/)
  assert.match(p.blocked, /写回来/)
  assert.equal(p.confirm, '')
})

test('切换前：只有未提交改动 → 允许但要确认；干净 → 直接过', () => {
  const p = m.preflight(item(), 0, 3)
  assert.equal(p.blocked, '')
  assert.match(p.confirm, /3 个未提交的改动/)
  assert.match(p.confirm, /「dev」/)
  assert.deepEqual(m.preflight(item(), 0, 0), { blocked: '', confirm: '' })
})

test('状态栏文字：分离头指针不显示假分支名', () => {
  assert.equal(m.branchLabel('main', false), 'main')
  assert.equal(m.branchLabel('', true), '分离的 HEAD')
  assert.equal(m.branchLabel('', false), 'git')
})

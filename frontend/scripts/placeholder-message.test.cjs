// 占位消息只认欢迎语/加载提示本身；正文里含"就绪"的真实回答必须保留。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/stores/chatRun.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod.filename = file
mod.paths = Module._nodeModulePaths(path.dirname(file))
mod._compile(out, file)
const { isPlaceholderMessage } = mod.exports

const say = (content, role = 'assistant') => ({ role, type: 'text', content })

test('欢迎语和加载提示是占位消息', () => {
  assert.equal(isPlaceholderMessage(say('新会话已就绪，输入消息开始对话。')), true)
  assert.equal(isPlaceholderMessage(say('加载会话…')), true)
})

test('正文里含"就绪"或"加载会话"的真实回答不是占位消息', () => {
  assert.equal(isPlaceholderMessage(say('任务图已全部完成，工具已就绪可用。')), false)
  assert.equal(isPlaceholderMessage(say('环境已就绪，可以开始了。')), false)
  assert.equal(isPlaceholderMessage(say('点“重新加载会话”可以刷新。')), false)
})

test('非助手消息从不算占位消息', () => {
  assert.equal(isPlaceholderMessage(say('新会话已就绪，输入消息开始对话。', 'user')), false)
})

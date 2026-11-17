// 待办清单的纯逻辑单测：从 TaskCreate / TaskUpdate / write_todos 的工具调用还原当前待办。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/chat/planTasks.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const { extractSessionPlanTasks } = mod.exports

const call = (toolName, args, content) => ({
  role: 'assistant', type: 'tool_call', toolName, arguments: JSON.stringify(args), content,
})

test('TaskCreate 按调用顺序建立待办：id 优先取结果文本，其次序号', () => {
  const tasks = extractSessionPlanTasks([
    call('TaskCreate', { subject: '读取周报' }, 'Task #7 created'),
    call('TaskCreate', { subject: '整理成 Word' }),
    call('TaskCreate', { id: 'draft', title: '先出提纲' }),
  ])
  assert.deepEqual(tasks, [
    { id: '7', subject: '读取周报', status: 'pending' },
    { id: '2', subject: '整理成 Word', status: 'pending' },
    { id: 'draft', subject: '先出提纲', status: 'pending' },
  ])
})

test('TaskUpdate 改状态与标题；deleted 删除；没见过的 id 先补一条', () => {
  const tasks = extractSessionPlanTasks([
    call('TaskCreate', { subject: 'A' }),
    call('TaskCreate', { subject: 'B' }),
    call('TaskUpdate', { taskId: '1', status: 'in_progress' }),
    call('TaskUpdate', { taskId: '1', status: 'completed', subject: 'A（改）' }),
    call('TaskUpdate', { taskId: '2', status: 'deleted' }),
    call('TaskUpdate', { taskId: '9', status: 'completed', subject: '临时' }),
    call('TaskUpdate', { taskId: '1', status: 'bogus' }),
  ])
  assert.deepEqual(tasks, [
    { id: '1', subject: 'A（改）', status: 'completed' },
    { id: '9', subject: '临时', status: 'completed' },
  ])
})

test('write_todos / todo_write 整张替换清单，未知状态按待办', () => {
  const tasks = extractSessionPlanTasks([
    call('TaskCreate', { subject: '旧的' }),
    call('write_todos', { todos: [{ content: 'a', status: 'completed' }, { content: 'b' }, { id: 'x', title: 'c', status: 'in_progress' }] }),
  ])
  assert.deepEqual(tasks, [
    { id: '1', subject: 'a', status: 'completed' },
    { id: '2', subject: 'b', status: 'pending' },
    { id: 'x', subject: 'c', status: 'in_progress' },
  ])
  assert.deepEqual(extractSessionPlanTasks([call('todo_write', { todos: [{ content: 'only' }] })]).map(t => t.subject), ['only'])
})

test('不是工具调用、没有参数、参数不是 JSON 的消息都被忽略', () => {
  const tasks = extractSessionPlanTasks([
    { role: 'user', type: 'text', content: 'TaskCreate' },
    { role: 'assistant', type: 'tool_call', toolName: 'TaskCreate' },
    { role: 'assistant', type: 'tool_call', toolName: 'TaskCreate', arguments: '{oops' },
    call('read_file', { path: 'a.txt' }),
    call('TaskCreate', { subject: '有效的' }),
  ])
  assert.deepEqual(tasks.map(t => t.subject), ['有效的'])
  assert.deepEqual(extractSessionPlanTasks([]), [])
})

const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { toolLabel, toolDetail, buildSteps, summarizeSteps, pendingInteraction, planLine } = loadTs('src/models/progressModel.ts')

const user = (content) => ({ role: 'user', type: 'text', content })
const call = (toolName, args, status = 'success', extra = {}) => ({
  role: 'assistant', type: 'tool_call', toolName, arguments: args === undefined ? undefined : JSON.stringify(args), status, ...extra,
})

test('tools get a plain-language label, unknown ones a readable fallback', () => {
  assert.equal(toolLabel('create_docx'), '生成 Word 文档')
  assert.equal(toolLabel('create_xlsx'), '生成 Excel 表格')
  assert.equal(toolLabel('read_file'), '读取文件')
  assert.equal(toolLabel('execute_bash'), '执行命令')
  assert.equal(toolLabel('deliver_file'), '交付文件')
  assert.equal(toolLabel('some_custom_tool'), 'some custom tool')
  assert.equal(toolLabel('FancyTool'), 'Fancy Tool')
  assert.equal(toolLabel(''), '执行操作')
})

test('the specific office tools win over the generic file rules', () => {
  // create_docx must not be swallowed by a /^create/ style catch-all, nor read_xlsx by read_file.
  assert.equal(toolLabel('read_xlsx'), '读取 Excel 表格')
  assert.equal(toolLabel('edit_xlsx'), '修改 Excel 表格')
  assert.equal(toolLabel('create_pptx'), '生成 PPT')
})

test('the engine\'s own tool names (as the real tool list has them) read as plain steps', () => {
  const expected = {
    list_workspace_dir: '浏览文件夹',
    code_view: '读取文件',
    code_write: '写入文件',
    code_edit: '修改文件',
    code_multiedit: '修改文件',
    code_glob: '查找文件',
    code_grep: '搜索文件内容',
    tool_search: '查找所需能力',
    search_documents: '搜索文档',
    analyze_xlsx: '读取 Excel 表格',
    inspect_pptx: '查看 PPT',
    read_session_history: '回看对话记录',
    browse_memory: '查看记忆',
    browser_open: '访问网页',
  }
  for (const [tool, label] of Object.entries(expected)) assert.equal(toolLabel(tool), label, tool)
  // A name that only starts like a mapped one is not swallowed by it.
  assert.equal(toolLabel('code_viewer_pro'), 'code viewer pro')
})

test('toolDetail picks the telling argument and tolerates junk', () => {
  assert.equal(toolDetail(JSON.stringify({ path: 'D:/work/周报.docx', content: 'x' })), 'D:/work/周报.docx')
  assert.equal(toolDetail(JSON.stringify({ command: 'dir   /b' })), 'dir /b')
  assert.equal(toolDetail(JSON.stringify({ path: '   ', url: 'https://a.test' })), 'https://a.test')
  assert.equal(toolDetail(JSON.stringify({ n: 1 })), '')
  assert.equal(toolDetail('not json'), '')
  assert.equal(toolDetail('[1,2]'), '')
  assert.equal(toolDetail(undefined), '')
  const long = toolDetail(JSON.stringify({ command: 'x'.repeat(200) }))
  assert.equal(long.length, 72)
  assert.ok(long.endsWith('…'))
})

test('only the latest turn is listed, in order, with statuses', () => {
  const msgs = [
    user('第一个问题'),
    call('read_file', { path: 'old.txt' }),
    { role: 'assistant', type: 'text', content: '好了' },
    user('请把周报整理成 Word'),
    call('read_file', { path: '周报.md' }, 'success', { _key: 'k1' }),
    call('create_docx', { title: '周报' }, 'running', { _key: 'k2' }),
    call('execute_bash', { command: 'soffice --convert' }, 'error', { _key: 'k3' }),
  ]
  const steps = buildSteps(msgs)
  assert.deepEqual(steps.map(s => [s.key, s.label, s.detail, s.status]), [
    ['k1', '读取文件', '周报.md', 'success'],
    ['k2', '生成 Word 文档', '周报', 'running'],
    ['k3', '执行命令', 'soffice --convert', 'error'],
  ])
})

test('history calls without a status count as finished, live ones as running', () => {
  const steps = buildSteps([user('q'), call('read_file', { path: 'a' }, undefined), call('read_file', { path: 'b' }, 'running')])
  assert.deepEqual(steps.map(s => s.status), ['success', 'running'])
})

test('to-do bookkeeping tools are not steps', () => {
  const steps = buildSteps([user('q'), call('TaskCreate', { subject: 'a' }), call('TaskUpdate', { taskId: '1', status: 'completed' }), call('write_todos', { todos: [] }), call('read_file', { path: 'a' })])
  assert.deepEqual(steps.map(s => s.tool), ['read_file'])
})

test('a pending approval or question shows as a waiting step; answered ones do not', () => {
  const msgs = [
    user('q'),
    { role: 'assistant', type: 'approval', toolName: 'execute_bash', status: 'pending', _key: 'a1' },
    { role: 'assistant', type: 'approval', toolName: 'write_file', status: 'approved', _key: 'a2' },
    { role: 'assistant', type: 'question', status: 'pending', _key: 'q1' },
    { role: 'assistant', type: 'question', status: 'pending', resolved: true, _key: 'q2' },
  ]
  const steps = buildSteps(msgs)
  assert.deepEqual(steps.map(s => [s.key, s.label, s.status]), [
    ['a1', '等待你确认', 'waiting'],
    ['q1', '等待你的回答', 'waiting'],
  ])
  assert.equal(steps[0].detail, '执行命令')
})

test('pendingInteraction points at the newest waiting card', () => {
  const msgs = [
    user('q'),
    { role: 'assistant', type: 'approval', toolName: 'execute_bash', status: 'pending' },
    { role: 'assistant', type: 'text', content: '…' },
    { role: 'assistant', type: 'question', status: 'pending' },
  ]
  assert.deepEqual(pendingInteraction(msgs), { index: 3, asking: true, plan: false })
  assert.equal(pendingInteraction([user('q'), call('read_file', { path: 'a' })]), null)
  assert.equal(pendingInteraction([]), null)
})

test('a plan waiting for approval is told apart from an ordinary question, and handing it over is no step', () => {
  const plan = { role: 'assistant', type: 'question', status: 'pending', data: { tool: 'ask_user', kind: 'plan', prompt: '## 目标' } }
  const ordinary = { role: 'assistant', type: 'question', status: 'pending', data: { tool: 'ask_user' } }
  assert.deepEqual(pendingInteraction([user('q'), plan]), { index: 1, asking: true, plan: true })
  assert.equal(pendingInteraction([user('q'), ordinary]).plan, false)
  // An answered plan is not waiting any more.
  assert.equal(pendingInteraction([user('q'), { ...plan, resolved: true }]), null)

  const steps = buildSteps([user('q'), call('read_file', { path: 'a' }), call('submit_plan', { title: 't', plan: 'p' }, 'running'), plan])
  assert.deepEqual(steps.map(s => s.tool), ['read_file', 'question'])
  assert.equal(steps[1].label, '等待你批准计划')
  assert.equal(buildSteps([user('q'), ordinary])[0].label, '等待你的回答')
})

test('with no user message at all every call belongs to the turn', () => {
  assert.equal(buildSteps([call('read_file', { path: 'a' })]).length, 1)
  assert.deepEqual(buildSteps([]), [])
})

test('summarizeSteps counts each status once', () => {
  const steps = [
    { status: 'success' }, { status: 'success' }, { status: 'running' }, { status: 'error' }, { status: 'waiting' },
  ]
  assert.deepEqual(summarizeSteps(steps), { total: 5, done: 2, running: 1, failed: 1, waiting: 1 })
  assert.deepEqual(summarizeSteps([]), { total: 0, done: 0, running: 0, failed: 0, waiting: 0 })
})

test('planLine names the step in progress, else the next one, and is silent when there is nothing to say', () => {
  const t = (subject, status) => ({ subject, status })
  assert.equal(planLine([t('读取', 'completed'), t('提炼', 'in_progress'), t('交付', 'pending')]), '第 2/3 步 · 提炼')
  // No step flagged in progress: point at the first one not done.
  assert.equal(planLine([t('读取', 'completed'), t('提炼', 'pending'), t('交付', 'pending')]), '第 2/3 步 · 提炼')
  assert.equal(planLine([t('读取', 'in_progress'), t('提炼', 'pending')]), '第 1/2 步 · 读取')
  // Done, a single step, or no plan at all.
  assert.equal(planLine([t('读取', 'completed'), t('提炼', 'completed')]), '')
  assert.equal(planLine([t('只有一步', 'in_progress')]), '')
  assert.equal(planLine([]), '')
  // A step without a title still gets its position.
  assert.equal(planLine([t('', 'in_progress'), t('b', 'pending')]), '第 1/2 步')
})

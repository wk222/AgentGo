const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { isWelcome, isPlanningCall, visibleMessages, hasConversation } = loadTs('src/models/transcript.ts')
const { APPROVE_MESSAGE, executeMessage } = loadTs('src/models/planModel.ts')

const welcome = { role: 'assistant', type: 'text', content: '新会话已就绪，输入消息开始对话。', _key: 'welcome_1' }
const user = { role: 'user', type: 'text', content: '你好' }
const streaming = { role: 'assistant', type: 'text', content: '', streaming: true }

test('the seeded welcome line is recognised by key or by text, and nothing else is', () => {
  assert.equal(isWelcome(welcome), true)
  assert.equal(isWelcome({ role: 'assistant', type: 'text', content: '新会话已就绪，输入消息开始对话。' }), true)
  assert.equal(isWelcome({ role: 'assistant', type: 'text', content: 'x', _key: 'welcome_9' }), true)
  assert.equal(isWelcome(user), false)
  // The word 就绪 inside a real answer must not hide it.
  assert.equal(isWelcome({ role: 'assistant', type: 'text', content: '环境已就绪，开始处理。' }), false)
  // Only an assistant text line can be the welcome line.
  assert.equal(isWelcome({ role: 'user', type: 'text', content: '新会话已就绪' }), false)
})

test('visibleMessages drops the welcome line and the to-do bookkeeping, and keeps order', () => {
  const tool = { role: 'assistant', type: 'tool_call', toolName: 'read_file' }
  assert.deepEqual(visibleMessages([welcome, user, tool]), [user, tool])
  assert.deepEqual(visibleMessages([welcome]), [])
  assert.deepEqual(visibleMessages([]), [])
  const plan = (toolName) => ({ role: 'assistant', type: 'tool_call', toolName })
  assert.deepEqual(visibleMessages([user, plan('TaskCreate'), tool, plan('TaskUpdate'), plan('write_todos')]), [user, tool])
})

test('the plan hand-over call stays out of the conversation, the plan card it leaves does not', () => {
  const handover = (toolName = 'submit_plan', type = 'tool_call') => ({ role: 'assistant', type, toolName })
  const card = { role: 'assistant', type: 'question', content: '## 目标', data: { kind: 'plan' } }
  assert.deepEqual(visibleMessages([user, handover(), card]), [user, card])
  assert.deepEqual(visibleMessages([user, handover(' submit_plan ')]), [user])
  // Other tools, and an approval for a tool of that name, are still shown.
  assert.deepEqual(visibleMessages([user, handover('submit_plans')]), [user, handover('submit_plans')])
  assert.deepEqual(visibleMessages([user, handover('submit_plan', 'approval')]), [user, handover('submit_plan', 'approval')])
})

test('the message that starts the work after a plan shows as its first line; the agent still gets the plan', () => {
  const sent = { role: 'user', type: 'text', content: executeMessage({ title: 't', body: '## 目标\n整理纪要', files: [] }) }
  assert.ok(sent.content.includes('## 目标'))
  // The line the transcript keeps is the one the plan card sends: if the two sentences drift apart this breaks.
  assert.deepEqual(visibleMessages([user, sent]), [user, { ...sent, content: APPROVE_MESSAGE }])
  // The stored message is not touched.
  assert.ok(sent.content.includes('## 目标'))
  // The line alone, the same words later in a message, and what an assistant or a card says are left as they are.
  const alone = { role: 'user', type: 'text', content: APPROVE_MESSAGE }
  const later = { role: 'user', type: 'text', content: `好的。${APPROVE_MESSAGE}\n\n详情` }
  const said = { ...sent, role: 'assistant' }
  const card = { ...sent, type: 'approval' }
  assert.deepEqual(visibleMessages([alone, later, said, card]), [alone, later, said, { ...card, content: sent.content }])
})

test('only the to-do tools count as bookkeeping, not tools that merely look like them', () => {
  const call = (toolName, type = 'tool_call') => ({ role: 'assistant', type, toolName })
  for (const name of ['TaskCreate', 'TaskUpdate', 'TaskList', 'write_todos', 'todo_write']) assert.equal(isPlanningCall(call(name)), true, name)
  assert.equal(isPlanningCall(call(' TaskCreate ')), true)
  for (const name of ['task_agent', 'create_docx', 'TaskCreateX', 'read_todos', '']) assert.equal(isPlanningCall(call(name)), false, name)
  // An approval card for one of them is still the user's business.
  assert.equal(isPlanningCall(call('TaskCreate', 'approval')), false)
})

test('an approval whose prompt is only the raw "等待审批: tool" line loses it; any other wording stays', () => {
  const approval = (content, extra = {}) => ({ role: 'assistant', type: 'approval', toolName: 'create_docx', approval_id: 'a1', content, ...extra })
  const [raw] = visibleMessages([approval('等待审批: create_docx')])
  assert.equal(raw.content, '')
  // Everything else about the card is carried over, resolved or not.
  assert.equal(raw.approval_id, 'a1')
  // Once answered, the line says what was decided; an answer of unknown kind keeps the card's own fallback.
  const answered = visibleMessages([approval('等待审批：create_docx', { resolved: true, status: 'approved' })])[0]
  assert.equal(answered.resolved, true)
  assert.equal(answered.content, '已获批准')
  assert.equal(visibleMessages([approval('等待审批: create_docx', { resolved: true, status: 'rejected' })])[0].content, '这一步没有执行')
  assert.equal(visibleMessages([approval('等待审批: create_docx', { resolved: true })])[0].content, '')
  // A prompt that says something more is the user's to read.
  const wordy = approval('这会覆盖现有的「周报.docx」，确认吗？')
  assert.equal(visibleMessages([wordy])[0], wordy)
  const longer = approval('等待审批: create_docx，需要联网')
  assert.equal(visibleMessages([longer])[0], longer)
  // Only approval cards are touched; the same words in a normal reply are left alone.
  const text = { role: 'assistant', type: 'text', content: '等待审批: create_docx' }
  assert.equal(visibleMessages([text])[0], text)
})

test('a reply that carries a failure is shown as its own words and a failure row; other replies are untouched', () => {
  const failed = { role: 'assistant', type: 'text', content: '好的，我先看一下\n\n错误: [NodeRunError] error, status code: 429, status: 429 Too Many Requests node path: [node_1, ChatModel]', _key: 'a' }
  const ok = { role: 'assistant', type: 'text', content: '整理好了' }
  const shown = visibleMessages([welcome, user, failed, ok])
  assert.deepEqual(shown.map(m => m.content), ['你好', '好的，我先看一下', '', '整理好了'])
  assert.equal(shown[2].meta.failure.kind, 'rate')
  assert.equal(shown[2].status, 'error')
  // The row that is not a failure is the very object it was, not a copy.
  assert.equal(shown[3], ok)
})

test('a conversation exists once anything but the welcome line is there, or while loading', () => {
  assert.equal(hasConversation([], false), false)
  assert.equal(hasConversation([welcome], false), false)
  assert.equal(hasConversation([welcome, user], false), true)
  // The user's message plus the empty streaming reply appear the instant they press send.
  assert.equal(hasConversation([user, streaming], false), true)
  assert.equal(hasConversation([welcome], true), true)
  assert.equal(hasConversation([], true), true)
})
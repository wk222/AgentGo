const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { isWelcome, isPlanningCall, visibleMessages, hasConversation, endsWithReply } = loadTs('src/models/transcript.ts')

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

test('a conversation exists once anything but the welcome line is there, or while loading', () => {
  assert.equal(hasConversation([], false), false)
  assert.equal(hasConversation([welcome], false), false)
  assert.equal(hasConversation([welcome, user], false), true)
  // The user's message plus the empty streaming reply appear the instant they press send.
  assert.equal(hasConversation([user, streaming], false), true)
  assert.equal(hasConversation([welcome], true), true)
  assert.equal(hasConversation([], true), true)
})

test('"go ahead" is only offered after the agent has said something in plain text', () => {
  const answer = { role: 'assistant', type: 'text', content: '打算这样做：1. 整理结论；2. 生成 Word。' }
  const toolCard = { role: 'assistant', type: 'tool_call', toolName: 'read_file' }
  const approval = { role: 'assistant', type: 'approval', content: '' }
  const todo = { role: 'assistant', type: 'tool_call', toolName: 'write_todos' }
  assert.equal(endsWithReply([user, answer]), true)
  // The welcome line is not a plan, and neither is an empty conversation or one the person spoke last.
  assert.equal(endsWithReply([welcome]), false)
  assert.equal(endsWithReply([]), false)
  assert.equal(endsWithReply([answer, user]), false)
  // Still working, waiting on an approval, or an empty streaming reply: nothing to go ahead with yet.
  assert.equal(endsWithReply([user, toolCard]), false)
  assert.equal(endsWithReply([user, answer, approval]), false)
  assert.equal(endsWithReply([user, streaming]), false)
  // The to-do bookkeeping after the reply does not hide it.
  assert.equal(endsWithReply([user, answer, todo]), true)
})

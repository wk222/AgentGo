const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const {
  PLAN_KIND, PLAN_TOOL, APPROVE_ANSWER, APPROVE_MESSAGE,
  isPlanToolRow, planOf, planStatus, pendingPlan, executeMessage,
} = loadTs('src/models/planModel.ts')

// What the engine hands the page: a question whose fields arrive in `data` (parsed) and in `arguments` (JSON).
const fields = (extra = {}) => ({
  tool: 'ask_user', kind: PLAN_KIND, title: '整理纪要', prompt: '## 目标\n整理会议纪要', files: ['会议记录.txt'], free_text: true, ...extra,
})
const plan = (extra = {}, over = {}) => ({
  role: 'assistant',
  type: 'question',
  content: '## 目标\n整理会议纪要',
  data: fields(extra),
  resolved: false,
  ...over,
})
const person = (content) => ({ role: 'user', type: 'text', content })
const agent = (content) => ({ role: 'assistant', type: 'text', content })

test('the approval answer is the exact word the engine reads', () => {
  assert.equal(APPROVE_ANSWER, 'approve')
  assert.equal(PLAN_TOOL, 'submit_plan')
})

test('a plan is a question of kind "plan"; every other message is not one', () => {
  assert.deepEqual(planOf(plan()), { title: '整理纪要', body: '## 目标\n整理会议纪要', files: ['会议记录.txt'] })
  // An ordinary question, a tool card, or text that only looks like a plan.
  assert.equal(planOf(plan({ kind: undefined })), null)
  assert.equal(planOf(plan({ kind: 'other' })), null)
  assert.equal(planOf({ ...plan(), type: 'tool_call', toolName: PLAN_TOOL }), null)
  assert.equal(planOf(agent('## 目标')), null)
})

test('the fields are also read from the arguments JSON when the question is not parsed yet', () => {
  const unparsed = { role: 'assistant', type: 'question', content: '## 目标\n整理会议纪要', arguments: JSON.stringify(fields()) }
  assert.deepEqual(planOf(unparsed), { title: '整理纪要', body: '## 目标\n整理会议纪要', files: ['会议记录.txt'] })
  // Plain text arguments (an old-style question) are no fields at all.
  assert.equal(planOf({ ...unparsed, arguments: '纪要要整理成哪种格式？' }), null)
  // Parsed data wins over the raw text.
  assert.equal(planOf({ ...unparsed, data: fields({ title: '新标题' }) }).title, '新标题')
})

test('a plan without a title borrows the first line of its text; without text it is no plan', () => {
  assert.equal(planOf(plan({ title: '', prompt: '## 目标\n整理会议纪要' })).title, '目标')
  assert.equal(planOf(plan({ title: undefined, prompt: '\n\n- 先读记录\n- 再写纪要' })).title, '先读记录')
  assert.equal(planOf(plan({ title: '', prompt: 'x'.repeat(100) })).title.length, 40)
  // The question's own text stands in for a missing prompt field.
  assert.equal(planOf(plan({ prompt: undefined }, { content: '1. 读\n2. 写' })).body, '1. 读\n2. 写')
  assert.equal(planOf(plan({ prompt: '' }, { content: '' })), null)
  assert.equal(planOf(plan({ prompt: ' \n\t ' }, { content: '' })), null)
})

test('only a list of files is taken as files', () => {
  assert.deepEqual(planOf(plan({ files: ['a.docx', ' ', 'b.txt'] })).files, ['a.docx', 'b.txt'])
  assert.deepEqual(planOf(plan({ files: '会议记录.txt' })).files, [])
  assert.deepEqual(planOf(plan({ files: undefined })).files, [])
})

test('the hand-over call itself is recognised so its tool row can stay out of the conversation', () => {
  assert.equal(isPlanToolRow({ role: 'assistant', type: 'tool_call', toolName: PLAN_TOOL }), true)
  assert.equal(isPlanToolRow({ role: 'assistant', type: 'tool_call', toolName: ' submit_plan ' }), true)
  assert.equal(isPlanToolRow({ role: 'assistant', type: 'tool_call', toolName: 'create_docx' }), false)
  assert.equal(isPlanToolRow(plan()), false)
})

test('a plan waits until it is answered; the go-ahead message after it means approved, anything else means not approved', () => {
  assert.equal(planStatus([person('整理纪要'), plan()], 1), 'pending')
  // The agent's closing sentence does not answer it.
  assert.equal(planStatus([person('整理纪要'), plan(), agent('计划已提交，等你确认。')], 1), 'pending')
  const answered = plan({}, { resolved: true })
  assert.equal(planStatus([answered, agent('收到'), person(APPROVE_MESSAGE)], 0), 'approved')
  assert.equal(planStatus([answered, person(`  ${APPROVE_MESSAGE}\n\n## 目标`)], 0), 'approved')
  assert.equal(planStatus([answered, agent('已按你的意见改了')], 0), 'revised')
  assert.equal(planStatus([answered, person('第二步改成先问我')], 0), 'revised')
  // Only what the person said counts, not the cards that follow.
  assert.equal(planStatus([plan(), { role: 'assistant', type: 'tool_call', toolName: 'read_file' }], 0), 'pending')
})

test('a newer plan replaces the older one, whatever came between', () => {
  const first = plan({ title: '第一版' }, { resolved: true })
  const second = plan({ title: '第二版' })
  const list = [person('整理纪要'), first, agent('好了'), person('再简单点'), second]
  assert.equal(planStatus(list, 1), 'superseded')
  assert.equal(planStatus(list, 4), 'pending')
  // A question that is not a plan replaces nothing.
  const ordinary = { role: 'assistant', type: 'question', content: '要加附件吗？', data: { tool: 'ask_user' }, resolved: false }
  assert.equal(planStatus([plan(), ordinary], 0), 'pending')
})

test('only the newest plan can be pending for the composer', () => {
  const first = plan({ title: '第一版' }, { resolved: true })
  const second = plan({ title: '第二版' })
  assert.equal(pendingPlan([]), null)
  assert.equal(pendingPlan([person('整理纪要'), agent('先看看')]), null)
  const waiting = pendingPlan([person('整理纪要'), second])
  assert.equal(waiting.index, 1)
  assert.equal(waiting.message, second)
  assert.equal(pendingPlan([first, person('再简单点'), second]).index, 2)
  assert.equal(pendingPlan([first, person(APPROVE_MESSAGE)]), null)
  assert.equal(pendingPlan([first]), null)
})

test('the message that starts the work carries the approval and the plan itself', () => {
  const text = executeMessage({ title: '整理纪要', body: '## 目标\n整理会议纪要', files: [] })
  assert.ok(text.startsWith(APPROVE_MESSAGE))
  assert.ok(text.includes('## 目标\n整理会议纪要'))
})

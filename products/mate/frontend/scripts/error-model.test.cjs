const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { describeFailure, splitFailure, failureOf, lastPrompt, movedOn, unansweredRow, DEGRADED_NOTE } = loadTs('src/models/errorModel.ts')

// What the real engine said, word for word, when the scripted model (devtools/fake_llm.py) failed on purpose.
const REAL = {
  401: '[NodeRunError] error, status code: 401, status: 401 Unauthorized, message: Incorrect API key provided: sk-fake***. You can find your API key at https://platform.openai.com/account/api-keys. node path: [node_1, ChatModel]',
  402: '[NodeRunError] error, status code: 402, status: 402 Payment Required, message: Insufficient Balance node path: [node_1, ChatModel]',
  404: '[NodeRunError] error, status code: 404, status: 404 Not Found, message: The model fake-office does not exist or you do not have access to it. node path: [node_1, ChatModel]',
  429: '[NodeRunError] exceeds max retries: last error: error, status code: 429, status: 429 Too Many Requests, message: Rate limit reached for fake-office in organization org-x on requests per min (RPM): Limit 3, Used 3, Requested 1. node path: [node_1, ChatModel]',
  500: '[NodeRunError] error, status code: 500, status: 500 Internal Server Error, message: The server had an error while processing your request. Sorry about that! node path: [node_1, ChatModel]',
  503: '[NodeRunError] exceeds max retries: last error: error, status code: 503, status: 503 Service Unavailable, message: The engine is currently overloaded, please try again later. node path: [node_1, ChatModel]',
  garbled: "failed to receive stream chunk: invalid character '<' looking for beginning of value",
}

const reply = (content, extra = {}) => ({ role: 'assistant', type: 'text', content, ...extra })
const person = (content, extra = {}) => ({ role: 'user', type: 'text', content, ...extra })

test('what the gateways really said is put into the right kind, with its fix', () => {
  const expect = { 401: ['auth', 'settings'], 402: ['quota', 'settings'], 404: ['model', 'settings'], 429: ['rate', 'retry'], 500: ['server', 'retry'], 503: ['server', 'retry'], garbled: ['network', 'retry'] }
  for (const [code, [kind, fix]] of Object.entries(expect)) {
    const f = describeFailure(REAL[code])
    assert.equal(f.kind, kind, code)
    assert.equal(f.fix, fix, code)
    assert.ok(f.title && f.hint, code)
    // The engine's words are kept, untouched, for the technical details.
    assert.equal(f.detail, REAL[code], code)
    assert.equal(f.degraded, false)
  }
})

test('the words can overrule the status: an empty account behind a 429, a prompt that is too long behind a 400', () => {
  assert.equal(describeFailure('status code: 429, message: You exceeded your current quota, please check your plan and billing details.').kind, 'quota')
  assert.equal(describeFailure("status code: 400, message: This model's maximum context length is 8192 tokens. However, your messages resulted in 9100 tokens.").kind, 'long')
  assert.equal(describeFailure('status code: 400, message: content_filter: the response was blocked by the content policy').kind, 'filtered')
  assert.equal(describeFailure('status code: 400, message: This model\'s maximum context length is 8192 tokens').fix, 'new')
})

test('failures without a status are read from the words, and unknown ones are still a card', () => {
  assert.equal(describeFailure('Post "https://api.example.com/v1/chat/completions": context deadline exceeded').kind, 'timeout')
  assert.equal(describeFailure('Post "https://api.example.com/v1/chat/completions": dial tcp: lookup api.example.com: no such host').kind, 'network')
  assert.equal(describeFailure('chat HTTP 401: {"error":"bad key"}').kind, 'auth')
  assert.equal(describeFailure('发送失败: 无法创建会话').kind, 'broken')
  assert.equal(describeFailure('something nobody has seen before').kind, 'broken')
  assert.equal(describeFailure('').kind, 'broken')
})

test('a failure inside a tool is not blamed on the key or the network', () => {
  const tool = '[NodeRunError] open C:\\a.docx: permission denied (Forbidden) node path: [node_1, ToolsNode]'
  assert.equal(describeFailure(tool).kind, 'broken')
  // The same words from the model call are about the model.
  assert.equal(describeFailure('[NodeRunError] 401 Unauthorized node path: [node_1, ChatModel]').kind, 'auth')
})

test('an error appended to a reply becomes the reply and a row for the failure', () => {
  const m = reply(`好的，我先看一下\n\n错误: ${REAL[401]}`, { _key: 's1_stream_1', html: '<p>old</p>' })
  const rows = splitFailure(m)
  assert.equal(rows.length, 2)
  assert.equal(rows[0].content, '好的，我先看一下')
  assert.equal(rows[0]._key, 's1_stream_1')
  // The stored html belonged to the old text; it must not be shown instead of the new one.
  assert.equal(rows[0].html, undefined)
  const f = failureOf(rows[1])
  assert.equal(f.kind, 'auth')
  assert.equal(rows[1]._key, 's1_stream_1_failure')
  assert.equal(rows[1].status, 'error')
  assert.equal(rows[1].content, '')
  // The stored message is not touched.
  assert.ok(m.content.includes('错误: '))
})

test('an error on its own is a single failure row', () => {
  const rows = splitFailure(reply(`错误: ${REAL[500]}`, { _key: 'k' }))
  assert.equal(rows.length, 1)
  assert.equal(failureOf(rows[0]).kind, 'server')
  assert.equal(failureOf(rows[0]).degraded, false)
})

test("the engine's degraded-answer notice becomes a failure row, then the answer on its own", () => {
  const notice = `[能力降级] 智能体运行失败（${REAL[401]}），以下回复由不带工具的纯聊天生成：没有调用任何工具，不代表任务已完成；失败前的步骤可能已部分执行。`
  const rows = splitFailure(reply(`${notice}\n\n会议纪要整理`, { _key: 'd' }))
  assert.equal(rows.length, 2)
  const f = failureOf(rows[0])
  assert.equal(f.kind, 'auth')
  assert.equal(f.degraded, true)
  assert.equal(f.detail, REAL[401])
  assert.ok(DEGRADED_NOTE.includes('没有用到任何工具'))
  assert.equal(rows[1].content, '会议纪要整理')
  assert.equal(rows[1]._key, 'd_answer')
  assert.equal(failureOf(rows[1]), null)
  // A reason the engine cut at 200 characters still reads.
  const cut = splitFailure(reply('[能力降级] 智能体运行失败（[NodeRunError] error, status code: 401, status: 401 Unauthorized, message: Incorrect API key provided: sk-fake***. ----------…），以下回复由不带工具的纯聊天生成：x。\n\nanswer'))
  assert.equal(failureOf(cut[0]).kind, 'auth')
  // ...without the dashes of a separator line that the cut left behind.
  assert.ok(failureOf(cut[0]).detail.endsWith('sk-fake***.…'), failureOf(cut[0]).detail)
  // No answer after the notice: the failure alone.
  assert.equal(splitFailure(reply(notice)).length, 1)
})

test('only finished assistant text is split; the rest, and words that merely look like an error, are left alone', () => {
  const same = m => assert.deepEqual(splitFailure(m), [m])
  same(reply('今天的会议纪要已经整理好了。'))
  same(person(`错误: ${REAL[401]}`))
  same(reply(`错误: ${REAL[401]}`, { streaming: true }))
  same(reply(`错误: ${REAL[401]}`, { type: 'approval' }))
  same({ role: 'assistant', type: 'tool_call', toolName: 'read_file', content: `错误: ${REAL[401]}` })
  // A report that has a line starting with 错误 in it is a report, not a failed run.
  same(reply('核对结果如下：\n\n错误: 第 3 行缺少金额'))
  same(reply('错误: 请先选择文件夹'))
  // The store always puts the error last, so whatever follows the marker is the error's own text (a gateway's
  // message can run over several lines).
  const multi = splitFailure(reply(`错误: ${REAL[401]}\n\n--------\nnode path: [node_1, ChatModel]`))
  assert.equal(multi.length, 1)
  assert.ok(failureOf(multi[0]).detail.endsWith('node path: [node_1, ChatModel]'))
})

test('rows without keys get none, so the transcript falls back to their position', () => {
  const rows = splitFailure(reply(`前文\n\n错误: ${REAL[500]}`))
  assert.equal(rows[1]._key, undefined)
  assert.equal(failureOf(reply('x')), null)
  assert.equal(failureOf(person('x', { meta: { failure: 'no' } })), null)
})

test('retrying sends the last thing the person asked, with its pictures; moving on retires the card', () => {
  const messages = [
    person('先整理会议纪要'),
    reply('整理好了'),
    person('再做一份汇报', { meta: { images: ['data:image/png;base64,AAA'] } }),
    { role: 'assistant', type: 'tool_call', toolName: 'read_file' },
    reply('', { status: 'error', meta: { failure: { kind: 'auth' } } }),
  ]
  const p = lastPrompt(messages, 4)
  assert.equal(p.text, '再做一份汇报')
  assert.deepEqual(p.images, ['data:image/png;base64,AAA'])
  assert.equal(lastPrompt(messages, 2).text, '先整理会议纪要')
  assert.equal(lastPrompt(messages, 0), null)
  assert.equal(lastPrompt([reply('x'), reply('y')], 1), null)
  // Cards and tool rows from the user's side are not questions.
  assert.equal(lastPrompt([person('a'), { role: 'user', type: 'approval', content: 'ok' }, reply('')], 2).text, 'a')

  assert.equal(movedOn(messages, 4), false)
  assert.equal(movedOn([...messages, reply('好的')], 4), false)
  assert.equal(movedOn([...messages, person('再试一次')], 4), true)
})

test('a task whose last word is the person\'s, with nothing under way, gets a quiet card; anything else adds nothing', () => {
  const asked = [person('先整理会议纪要', { _key: 'u1' })]
  const row = unansweredRow(asked, false)
  assert.equal(failureOf(row).kind, 'silent')
  assert.equal(failureOf(row).fix, 'retry')
  // Nothing is known about the cause, so there are no technical details and the turn rail is not told it went wrong.
  assert.equal(failureOf(row).detail, '')
  assert.equal(row.status, undefined)
  assert.equal(row._key, 'u1_silent')
  // A run, a load or a question still going on: it is not silent, it is busy.
  assert.equal(unansweredRow(asked, true), null)
  // It was answered, or there is nothing, or the last word was an approval rather than a question.
  assert.equal(unansweredRow([...asked, reply('好的')], false), null)
  assert.equal(unansweredRow([], false), null)
  assert.equal(unansweredRow([person('a'), { role: 'user', type: 'approval', content: 'ok' }], false), null)
  // Rows without keys still get one, and retrying finds the question.
  const bare = [reply('hi'), person('做一份汇报')]
  const tail = unansweredRow(bare, false)
  assert.equal(tail._key, 'n2_silent')
  assert.equal(lastPrompt([...bare, tail], 2).text, '做一份汇报')
})
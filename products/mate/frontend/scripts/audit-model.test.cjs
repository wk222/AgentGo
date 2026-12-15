const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const m = loadTs('src/models/auditModel.ts')

const NOW = new Date(2026, 10, 18, 15, 30, 0) // 2026-11-18 15:30 local
const at = (y, mo, d, h = 9, mi = 0) => Math.floor(new Date(y, mo - 1, d, h, mi, 0).getTime() / 1000)

const entry = (extra = {}) => ({
  id: 'e1', timestamp: at(2026, 11, 18, 14, 5), channel: 'governance', session_id: 's1', action: 'tool_invoke',
  tool_name: 'code_view', arguments: '{"path":"D:\\\\资料\\\\周报.docx"}', result: 'success', risk_level: 'LOW',
  explanation: 'Executed bypass (low risk, no approval required)', ...extra,
})

test('what became of a call follows the engine\'s action and result', () => {
  const c = m.classify
  assert.deepEqual(c('tool_invoke', 'success'), { outcome: 'done', failed: false })
  assert.deepEqual(c('tool_invoke', 'error: 访问超时'), { outcome: 'failed', failed: true })
  assert.deepEqual(c('approval_create', 'interrupted'), { outcome: 'asked', failed: false })
  assert.deepEqual(c('approval_approve', 'success'), { outcome: 'approved', failed: false })
  assert.deepEqual(c('approval_approve', 'error: x'), { outcome: 'approved', failed: true })
  assert.deepEqual(c('approval_reject', 'rejected'), { outcome: 'rejected', failed: false })
  assert.deepEqual(c('approval_remembered', 'success'), { outcome: 'remembered', failed: false })
  for (const a of ['policy_deny', 'validator_deny', 'execution_deny', 'approval_tamper']) {
    assert.deepEqual(c(a, 'denied'), { outcome: 'blocked', failed: false }, a)
  }
  assert.deepEqual(c('ungrounded_tool_failure_claim', 'flagged'), { outcome: 'note', failed: false })
  assert.deepEqual(c('something_new', ''), { outcome: 'note', failed: false })
})

test('a routine read is a quiet line: named in words, aimed at the file, not flagged', () => {
  const r = m.describeEntry(entry())
  assert.equal(r.what, '读取文件')
  assert.match(r.detail, /周报\.docx/)
  assert.equal(r.outcome, 'done')
  assert.equal(r.risk, 'low')
  assert.equal(r.why, '低风险操作，按设置直接执行')
  assert.equal(r.notable, false)
  assert.equal(r.result, '')
  assert.match(r.args, /周报\.docx/)
})

test('asking, approving, rejecting and blocking are all worth a look; a risky call that just ran is too', () => {
  const ask = m.describeEntry(entry({ action: 'approval_create', result: 'interrupted', risk_level: 'HIGH', tool_name: 'execute_bash', explanation: '[HIGH RISK] Tool call detected: execute_bash with arguments {}. Review required.' }))
  assert.equal(ask.outcome, 'asked')
  assert.equal(ask.notable, true)
  assert.match(ask.why, /风险较高/)
  assert.equal(ask.what, '执行命令')

  const no = m.describeEntry(entry({ action: 'approval_reject', result: 'rejected', explanation: 'Rejected by user' }))
  assert.equal(no.outcome, 'rejected')
  assert.equal(no.notable, true)
  assert.equal(no.why, '你拒绝了这次操作，没有执行')

  const deny = m.describeEntry(entry({ action: 'policy_deny', result: 'denied', risk_level: 'CRITICAL', explanation: 'Tool strictly blocked by static policy' }))
  assert.equal(deny.outcome, 'blocked')
  assert.equal(deny.notable, true)
  assert.equal(deny.risk, 'critical')

  const ranRisky = m.describeEntry(entry({ risk_level: 'HIGH', explanation: 'Executed bypass (policy does not require approval)' }))
  assert.equal(ranRisky.notable, true)
  assert.equal(ranRisky.why, '按当前的确认方式无需询问，直接执行')
  assert.equal(m.describeEntry(entry({ risk_level: 'MEDIUM' })).notable, false)
})

test('an approved call that then failed shows both, and a plain failure is notable with its error kept', () => {
  const approvedFail = m.describeEntry(entry({ action: 'approval_approve', result: 'error: 磁盘已满', risk_level: 'MEDIUM', explanation: 'Resume executed after user approval' }))
  assert.equal(approvedFail.outcome, 'approved')
  assert.equal(approvedFail.failed, true)
  assert.equal(approvedFail.result, 'error: 磁盘已满')
  const failed = m.describeEntry(entry({ result: 'error: 访问超时' }))
  assert.equal(failed.outcome, 'failed')
  assert.equal(failed.notable, true)
})

test('no English reason from the engine reaches the list, and a Chinese one is kept', () => {
  const english = [
    ['policy_deny', 'Tool strictly blocked by static policy'],
    ['policy_deny', 'policy pipeline denied'],
    ['validator_deny', 'path escapes the workspace'],
    ['execution_deny', 'execution budget exceeded'],
    ['approval_tamper', 'Tamper detected: Payload hash mismatch after approval'],
    ['approval_create', '[MEDIUM RISK] Tool call detected: code_write with arguments {}. Review required.'],
    ['approval_remembered', 'Executed under an earlier approval remembered for this session'],
    ['approval_approve', 'Resume executed after user approval'],
    ['tool_invoke', 'Executed pre-approved unconsumed request'],
    ['tool_invoke', 'Executed bypass (low risk, no approval required)'],
  ]
  for (const [action, explanation] of english) {
    const why = m.reasonOf(action, explanation, 'medium')
    assert.ok(why !== '', `${action}: has a reason`)
    assert.ok(!/[A-Za-z]/.test(why), `${action}: "${why}" must be Chinese only`)
  }
  assert.equal(m.reasonOf('policy_deny', '该命令会修改系统目录', 'high'), '该命令会修改系统目录')
  assert.equal(m.reasonOf('tool_invoke', 'something odd', 'low'), '')
  assert.match(m.reasonOf('armor_break_nudge', '破甲模式：…', 'low'), /内部/)
})

test('a call without a tool, or with odd arguments, still reads sensibly', () => {
  const note = m.describeEntry(entry({ action: 'ungrounded_tool_failure_claim', tool_name: '', arguments: '{"phrases":["x"]}', result: 'flagged', risk_level: 'LOW' }))
  assert.equal(note.what, '系统提示')
  assert.equal(note.outcome, 'note')
  assert.equal(note.notable, false)
  assert.equal(note.detail, '')
  const raw = m.describeEntry(entry({ arguments: 'not json at all' }))
  assert.equal(raw.args, 'not json at all')
  assert.equal(raw.detail, '')
  const long = m.describeEntry(entry({ arguments: JSON.stringify({ text: 'x'.repeat(9000) }) }))
  assert.ok(long.args.length < 4100 && long.args.endsWith('（已截断）'))
  assert.equal(m.describeEntry({ id: '', timestamp: 5, action: 'tool_invoke' }).what, '系统提示')
  assert.deepEqual(m.describeAll(undefined), [])
})

test('a session the engine records as "agentic:x" is the task x', () => {
  assert.equal(m.bareSession('agentic:abc'), 'abc')
  assert.equal(m.bareSession('abc'), 'abc')
  assert.equal(m.bareSession(''), '')
  assert.equal(m.describeEntry(entry({ session_id: 'agentic:s9' })).session, 's9')
})

test('the time ranges start at local midnight', () => {
  assert.equal(m.sinceFor('all', NOW), 0)
  assert.equal(m.sinceFor('today', NOW), at(2026, 11, 18, 0, 0))
  assert.equal(m.sinceFor('7d', NOW), at(2026, 11, 12, 0, 0))
  assert.equal(m.sinceFor('30d', NOW), at(2026, 10, 20, 0, 0))
})

test('the list narrows to notable rows and to what the search words mention', () => {
  const rows = m.describeAll([
    entry({ id: 'a' }),
    entry({ id: 'b', action: 'approval_create', result: 'interrupted', risk_level: 'HIGH', tool_name: 'execute_bash', arguments: '{"command":"del 旧文件"}' }),
    entry({ id: 'c', tool_name: 'web_fetch', arguments: '{"url":"https://example.com/report"}', session_id: 's2' }),
  ])
  assert.deepEqual(m.filterRows(rows, 'all', '').map(r => r.id), ['a', 'b', 'c'])
  assert.deepEqual(m.filterRows(rows, 'notable', '').map(r => r.id), ['b'])
  assert.deepEqual(m.filterRows(rows, 'all', '周报').map(r => r.id), ['a'])
  assert.deepEqual(m.filterRows(rows, 'all', ' EXAMPLE.com ').map(r => r.id), ['c'])
  assert.deepEqual(m.filterRows(rows, 'all', '执行命令').map(r => r.id), ['b'])
  assert.deepEqual(m.filterRows(rows, 'all', '等你确认').map(r => r.id), ['b'])
  assert.deepEqual(m.filterRows(rows, 'all', '季度汇报', s => (s === 's2' ? '季度汇报准备' : '')).map(r => r.id), ['c'])
  assert.deepEqual(m.filterRows(rows, 'all', '没有这个词'), [])
})

test('the summary counts asks, blocks and errors', () => {
  const rows = m.describeAll([
    entry({ id: '1' }),
    entry({ id: '2', action: 'approval_create', result: 'interrupted' }),
    entry({ id: '3', action: 'policy_deny', result: 'denied' }),
    entry({ id: '4', result: 'error: x' }),
    entry({ id: '5', action: 'approval_approve', result: 'error: y' }),
  ])
  assert.deepEqual(m.summarize(rows), { total: 5, asked: 1, blocked: 1, failed: 2 })
})

test('days are named, and rows group by day in order', () => {
  assert.equal(m.dayLabel(at(2026, 11, 18, 0, 5), NOW), '今天')
  assert.equal(m.dayLabel(at(2026, 11, 17, 23, 59), NOW), '昨天')
  assert.equal(m.dayLabel(at(2026, 11, 3), NOW), '11月3日')
  assert.equal(m.dayLabel(at(2025, 12, 30), NOW), '2025年12月30日')
  assert.equal(m.timeOf(at(2026, 11, 18, 9, 7)), '09:07')
  assert.equal(m.fullTime(at(2026, 11, 18, 9, 7) + 9), '2026-11-18 09:07:09')
  assert.equal(m.exportName(NOW), '操作记录-20261118.csv')
  const rows = m.describeAll([
    entry({ id: 'a', timestamp: at(2026, 11, 18, 14) }),
    entry({ id: 'b', timestamp: at(2026, 11, 18, 10) }),
    entry({ id: 'c', timestamp: at(2026, 11, 17, 22) }),
    entry({ id: 'd', timestamp: at(2026, 11, 3, 8) }),
  ])
  const groups = m.groupByDay(rows, NOW)
  assert.deepEqual(groups.map(g => [g.label, g.rows.map(r => r.id)]), [['今天', ['a', 'b']], ['昨天', ['c']], ['11月3日', ['d']]])
})

test('the exported table has plain headers, spreadsheet-safe cells and correct quoting', () => {
  const rows = m.describeAll([
    entry({ id: 'a', arguments: '{"path":"=cmd|calc"}', result: 'error: 失败，请重试' }),
    entry({ id: 'b', action: 'approval_approve', result: 'error: y', explanation: 'Resume executed after user approval' }),
  ])
  const table = m.tableOf(rows, s => (s === 's1' ? '周报,"整理"' : ''))
  assert.deepEqual(table[0], ['时间', '操作', '对象', '结果', '风险', '原因', '任务', '内部名称'])
  assert.equal(table.length, 3)
  assert.equal(table[1][0], '2026-11-18 14:05:00')
  assert.equal(table[1][2], "'=cmd|calc", 'a formula-looking value is quoted')
  assert.equal(table[1][3], '出错')
  assert.equal(table[2][3], '你已批准，但出错')

  const csv = m.toCsv(table)
  assert.ok(csv.startsWith('时间,操作,对象,结果,风险,原因,任务,内部名称\r\n'))
  assert.ok(csv.includes('"周报,""整理"""'), 'commas and quotes are escaped')

  const tsv = m.toTsv([['a\tb', 'c\nd'], ['e', 'f']])
  assert.equal(tsv, 'a b\tc d\ne\tf')
})

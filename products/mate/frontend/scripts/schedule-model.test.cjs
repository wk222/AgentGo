const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const m = loadTs('src/models/scheduleModel.ts')

// A fixed "now" in local time: 2026-11-17 15:30.
const NOW = new Date(2026, 10, 17, 15, 30, 0).getTime()
const sec = (y, mo, d, h = 9, mi = 0) => Math.floor(new Date(y, mo - 1, d, h, mi, 0).getTime() / 1000)

test('describeSpec turns cron into plain words', () => {
  assert.equal(m.describeSpec('cron:0 9 * * *'), '每天 09:00')
  assert.equal(m.describeSpec('cron:30 9 * * 1'), '每周一 09:30')
  assert.equal(m.describeSpec('cron:0 8 * * 0'), '每周日 08:00')
  assert.equal(m.describeSpec('cron:0 8 * * 7'), '每周日 08:00')
  assert.equal(m.describeSpec('0 18 * * 1-5'), '工作日 18:00')
  assert.equal(m.describeSpec('cron:*/15 * * * *'), '每 15 分钟')
  assert.equal(m.describeSpec('cron:0 */2 * * *'), '每 2 小时')
  assert.equal(m.describeSpec('cron:0 0 1 * *'), '按 cron 规则 0 0 1 * *')
})

test('describeSpec words English and Chinese forms the same way', () => {
  assert.equal(m.describeSpec('every 2h'), '每 2 小时')
  assert.equal(m.describeSpec('every 30m'), '每 30 分钟')
  assert.equal(m.describeSpec('daily 9:30'), '每天 09:30')
  assert.equal(m.describeSpec('weekdays 8:30'), '工作日 08:30')
  assert.equal(m.describeSpec('at:2026-11-20 09:30'), '2026-11-20 09:30（一次）')
  assert.equal(m.describeSpec('每天9:00'), '每天 09:00')
  assert.equal(m.describeSpec('每日18:00'), '每天 18:00')
  assert.equal(m.describeSpec('工作日 9点'), '工作日 09:00')
  assert.equal(m.describeSpec('每周一 9点半'), '每周一 09:30')
  assert.equal(m.describeSpec('每周五 17:00'), '每周五 17:00')
})

test('describeSpec leaves what it does not know as typed, and empty as empty', () => {
  assert.equal(m.describeSpec('每30分钟'), '每30分钟')
  assert.equal(m.describeSpec('  '), '')
})

test('whenText speaks of today, tomorrow, yesterday, a date, and a year only when it differs', () => {
  assert.equal(m.whenText(sec(2026, 11, 17, 9, 5), NOW), '今天 09:05')
  assert.equal(m.whenText(sec(2026, 11, 18, 0, 0), NOW), '明天 00:00')
  assert.equal(m.whenText(sec(2026, 11, 16, 23, 59), NOW), '昨天 23:59')
  assert.equal(m.whenText(sec(2026, 11, 20, 9, 30), NOW), '11月20日 09:30')
  assert.equal(m.whenText(sec(2027, 1, 3, 9, 0), NOW), '2027/1/3 09:00')
  assert.equal(m.whenText(0, NOW), '')
})

test('midnight is the boundary between today and tomorrow', () => {
  assert.equal(m.whenText(sec(2026, 11, 17, 23, 59), NOW), '今天 23:59')
  assert.equal(m.whenText(sec(2026, 11, 19, 0, 0), NOW), '11月19日 00:00')
})

const job = (o) => ({ id: 'a', title: 'T', spec: 'x', prompt: 'p', sessionId: '', nextRunAt: 0, lastRunAt: 0, enabled: true, fireCount: 0, ...o })

test('nextText and lastText say what the card needs', () => {
  assert.equal(m.nextText(job({ enabled: false, nextRunAt: sec(2026, 11, 18) }), NOW), '已暂停')
  assert.equal(m.nextText(job({ nextRunAt: 0 }), NOW), '没有下一次')
  assert.equal(m.nextText(job({ nextRunAt: sec(2026, 11, 18, 9, 0) }), NOW), '下次 明天 09:00')
  assert.equal(m.lastText(job({}), NOW), '还没运行过')
  assert.equal(m.lastText(job({ lastRunAt: sec(2026, 11, 17, 9, 0) }), NOW), '上次 今天 09:00')
})

test('the card says how the last run went, and that quiet hours postponed the next one', () => {
  const ran = { lastRunAt: sec(2026, 11, 17, 9, 0) }
  assert.equal(m.lastText(job({ ...ran, lastStatus: 'completed' }), NOW), '上次 今天 09:00 · 已完成')
  assert.equal(m.lastText(job({ ...ran, lastStatus: 'running' }), NOW), '上次 今天 09:00 · 运行中')
  assert.equal(m.lastText(job({ ...ran, lastStatus: 'interrupted' }), NOW), '上次 今天 09:00 · 中途中断')
  assert.equal(m.lastText(job({ ...ran, lastStatus: 'failed', lastError: '模型接口超时' }), NOW), '上次 今天 09:00 · 失败：模型接口超时')
  assert.equal(m.lastText(job({ ...ran, lastStatus: 'failed' }), NOW), '上次 今天 09:00 · 失败')
  // A status we do not know is not shown rather than shown raw.
  assert.equal(m.lastText(job({ ...ran, lastStatus: 'queued' }), NOW), '上次 今天 09:00')
  // Nothing to say about the outcome of a run that never happened.
  assert.equal(m.lastText(job({ lastStatus: 'completed' }), NOW), '还没运行过')
  const long = '错误'.repeat(40)
  assert.ok(m.lastText(job({ ...ran, lastStatus: 'failed', lastError: long }), NOW).endsWith('…'))
  assert.equal(m.lastDetail(job({ lastStatus: 'failed', lastError: long })), long)
  assert.equal(m.lastDetail(job({ lastStatus: 'completed', lastError: 'x' })), '')

  const next = sec(2026, 11, 18, 7, 0)
  assert.equal(m.nextText(job({ nextRunAt: next, heldUntil: next }), NOW), '免打扰，已推迟到 明天 07:00')
  assert.equal(m.nextText(job({ nextRunAt: next, heldUntil: 0 }), NOW), '下次 明天 07:00')
  // A stale hold (the next run is no longer the held one) is not shown as one.
  assert.equal(m.nextText(job({ nextRunAt: sec(2026, 11, 19, 9, 0), heldUntil: next }), NOW), '下次 11月19日 09:00')
  assert.equal(m.nextText(job({ enabled: false, nextRunAt: next, heldUntil: next }), NOW), '已暂停')
})

test('normalizeJobs reads the hold and the outcome the engine reports', () => {
  const [j] = m.normalizeJobs([{ id: 'a', title: 'T', prompt: 'p', enabled: true, held_until: 1800000000, last_status: ' failed ', last_error: ' 超时 ' }])
  assert.equal(j.heldUntil, 1800000000)
  assert.equal(j.lastStatus, 'failed')
  assert.equal(j.lastError, '超时')
  const [k] = m.normalizeJobs([{ id: 'b', enabled: true }])
  assert.deepEqual([k.heldUntil, k.lastStatus, k.lastError], [0, '', ''])
})

test('normalizeJobs keeps usable rows, fills gaps, and orders running jobs by next run', () => {
  const rows = [
    { id: 'paused', title: '暂停的', spec: '每天9:00', prompt: 'p', enabled: false, next_run_at: 100 },
    { id: 'later', title: '稍后', spec: 'every 2h', prompt: 'p', enabled: true, next_run_at: 500 },
    { id: 'soon', title: '', spec: 'every 1h', prompt: '汇总昨天的文件变化并写成简报，列出需要关注的事项', enabled: true, next_run_at: 200, session_id: ' s1 ', fire_count: 3 },
    { title: 'no id' },
    null,
    'junk',
    { id: 'spent', title: '一次性', spec: 'at:2020-01-01 00:00', prompt: 'p', enabled: true, next_run_at: 0 },
  ]
  const jobs = m.normalizeJobs(rows)
  assert.deepEqual(jobs.map(j => j.id), ['soon', 'later', 'spent', 'paused'])
  const soon = jobs[0]
  assert.equal(soon.title, '汇总昨天的文件变化并写成简报，列出需要关注的事项'.slice(0, 24))
  assert.equal(soon.sessionId, 's1')
  assert.equal(soon.fireCount, 3)
  assert.deepEqual(m.normalizeJobs('nope'), [])
  assert.deepEqual(m.normalizeJobs(undefined), [])
})

test('tabs count and filter', () => {
  const jobs = [job({ id: '1' }), job({ id: '2', enabled: false }), job({ id: '3' })]
  assert.deepEqual(m.tabCounts(jobs), { all: 3, on: 2, off: 1 })
  assert.deepEqual(m.filterJobs(jobs, 'on').map(j => j.id), ['1', '3'])
  assert.deepEqual(m.filterJobs(jobs, 'off').map(j => j.id), ['2'])
  assert.equal(m.filterJobs(jobs, 'all'), jobs)
})

test('a new job needs both a time and a task', () => {
  assert.equal(m.jobProblem('', '做点事'), '请写下什么时候做')
  assert.equal(m.jobProblem('每天9:00', '  '), '请写下要做的事')
  assert.equal(m.jobProblem('每天9:00', '做点事'), '')
})

test('every preset and example is something a person can read back', () => {
  for (const p of m.PRESETS) assert.ok(m.describeSpec(p.spec) !== '', p.label)
  for (const e of m.EXAMPLES) {
    assert.ok(e.title && e.spec && e.prompt)
    assert.equal(m.jobProblem(e.spec, e.prompt), '')
  }
})

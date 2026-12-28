const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const m = loadTs('src/models/teamModel.ts')

const bytes = s => Buffer.byteLength(s, 'utf8')
const saved = (extra = {}) => m.normalizeSaved({ styleId: 'steady', custom: [], memberIds: [], seeded: false, ...extra })

test('what is saved is made safe: junk dropped, an unknown style falls back, repeated ids merge', () => {
  const s = m.normalizeSaved({
    styleId: 'gone',
    custom: [
      null, 'x',
      { id: 'mine', name: '  我的风格 ', rules: '先问清楚，再动手，最后复核', tagline: '短' },
      { id: 'mine', name: '重复', rules: '同一个 id 只留第一个' },
      { id: 'steady', name: '冒名', rules: '不能顶替内置风格的 id' },
      { id: 'noname', name: '', rules: '没有名字' },
      { id: 'norules', name: '没有规则', rules: '  ' },
    ],
    memberIds: ['a', 'a', ' b ', '', null],
    seeded: 'yes',
  })
  assert.equal(s.styleId, 'steady')
  assert.deepEqual(s.custom.map(c => c.id), ['mine'])
  assert.equal(s.custom[0].name, '我的风格')
  assert.deepEqual(s.memberIds, ['a', 'b'])
  assert.equal(s.seeded, false)
  assert.deepEqual(m.normalizeSaved(null).memberIds, [])
  assert.equal(m.normalizeSaved('junk').styleId, 'steady')
})

test('a saved choice of a custom style is kept while it exists', () => {
  const s = m.normalizeSaved({ styleId: 'mine', custom: [{ id: 'mine', name: 'A', rules: '这是一条足够长的规则文字' }] })
  assert.equal(m.styleOf(s).id, 'mine')
  assert.equal(m.styleOf(m.normalizeSaved({ styleId: 'mine' })).id, 'steady')
})

test('the three built-in styles are there, unique, within the size the engine takes', () => {
  assert.deepEqual(m.BUILTIN_STYLES.map(s => s.id), ['steady', 'mega-cook', 'pstack'])
  assert.equal(new Set(m.BUILTIN_STYLES.map(s => s.name)).size, 3)
  for (const s of m.BUILTIN_STYLES) {
    assert.ok(s.builtin)
    assert.ok(Array.from(s.rules).length <= 1500, s.name)
    assert.ok(s.tagline)
  }
  assert.deepEqual(m.DEFAULT_MEMBERS.map(d => d.name), ['架构师', '工程师', '审查员'])
})

test('the manager file has the front matter the engine reads, the style and the roster', () => {
  const style = m.BUILTIN_STYLES[1]
  const text = m.managerMarkdown(style, [{ name: '架构师', role: '拆解方案' }, { name: '工程师', role: '' }])
  const [, front, body] = text.split(/^---$/m)
  assert.match(front, /^\nname: 团队助理\n/)
  assert.match(front, /summary: ".*Mega Cook.*"/)
  assert.match(front, /category: team/)
  assert.ok(body.includes('invoke_subagent'))
  assert.ok(body.includes('title'), 'the manager is told to give every dispatch a short title')
  assert.ok(body.includes('不能改同一个文件'), 'parallel dispatches must not touch one file')
  assert.ok(body.includes('未验证'), 'the four-part report with an unverified section')
  assert.ok(body.includes('## 当前风格'))
  assert.ok(body.includes(style.rules))
  assert.ok(body.includes('- 架构师：拆解方案'))
  assert.ok(body.includes('- 工程师：通用成员'))
})

test('a style name with YAML-special text cannot break the front matter', () => {
  const text = m.managerMarkdown({ id: 'c', name: 'a: b # c "d"', tagline: '', rules: '一条足够长的规则文字内容', builtin: false }, [])
  const line = text.split('\n').find(l => l.startsWith('summary: '))
  const value = JSON.parse(line.slice('summary: '.length))
  assert.ok(value.includes('a: b # c "d"'))
})

test('an empty team is said so, and a very long roster is cut to fit the engine\'s limit', () => {
  assert.ok(m.managerMarkdown(m.BUILTIN_STYLES[0], []).includes('还没有成员'))
  const many = Array.from({ length: 400 }, (_, i) => ({ name: `成员${i}`, role: '负责一件很具体的事情，写得比较长一些以便占满空间' }))
  const text = m.managerMarkdown(m.BUILTIN_STYLES[2], many)
  const body = text.split(/^---$/m)[2]
  assert.ok(bytes(body) <= 12000, `body ${bytes(body)} bytes`)
  assert.ok(body.includes('- 成员0：'))
  assert.ok(!body.includes('- 成员399：'))
})

test('a style needs a name, rules, and a name no other style has', () => {
  const s = saved({ custom: [{ id: 'mine', name: '我的', tagline: '', rules: '一条足够长的规则文字', builtin: false }] })
  const ok = { id: '', name: '新风格', tagline: '', rules: '先问清楚，再动手，最后复核。' }
  assert.equal(m.validateStyle(ok, s), '')
  assert.match(m.validateStyle({ ...ok, name: ' ' }, s), /名字/)
  assert.match(m.validateStyle({ ...ok, rules: '短' }, s), /规则|怎么管理/)
  assert.match(m.validateStyle({ ...ok, name: '稳健' }, s), /已经有/)
  assert.match(m.validateStyle({ ...ok, name: '我的' }, s), /已经有/)
  assert.equal(m.validateStyle({ ...ok, id: 'mine', name: '我的' }, s), '', 'editing a style keeps its own name')
  assert.match(m.validateStyle({ ...ok, rules: '字'.repeat(1501) }, s), /1500/)
  assert.match(m.validateStyle({ ...ok, name: '长'.repeat(21) }, s), /20/)
})

test('a style from a draft gets a fresh custom id unless it is being edited', () => {
  const a = m.styleFromDraft({ id: '', name: ' 风格 ', tagline: '', rules: ' 规则规则规则规则规则 ' })
  assert.ok(a.id.startsWith('custom-'))
  assert.equal(a.name, '风格')
  assert.equal(a.rules, '规则规则规则规则规则')
  assert.equal(a.builtin, false)
  assert.equal(m.styleFromDraft({ id: 'keep', name: 'x', tagline: '', rules: 'y' }).id, 'keep')
  assert.notEqual(m.newStyleId(1, 0.1), m.newStyleId(2, 0.1))
})

test('a member needs a name no sub-agent has, a short role and a prompt that says something', () => {
  const others = [{ id: 'a', name: '架构师' }]
  const ok = { id: '', name: '文案', role: '写文字', prompt: '你是团队里的文案，把材料写成清楚的文字。' }
  assert.equal(m.validateMember(ok, others), '')
  assert.match(m.validateMember({ ...ok, name: '' }, others), /名字/)
  assert.match(m.validateMember({ ...ok, name: ' 架构师 ' }, others), /已经有/)
  assert.equal(m.validateMember({ ...ok, id: 'a', name: '架构师' }, others), '', 'editing keeps its own name')
  assert.match(m.validateMember({ ...ok, role: '字'.repeat(61) }, others), /60/)
  assert.match(m.validateMember({ ...ok, prompt: '短' }, others), /怎么工作/)
  assert.match(m.validateMember({ ...ok, prompt: '字'.repeat(2001) }, others), /2000/)
})

test('an app member needs an app and one of its actions, not a prompt; its default args must be a JSON object', () => {
  const others = [{ id: 'a', name: '架构师' }]
  const ok = { id: '', name: '取数员', role: '按日期取数', prompt: '', kind: 'app', app: 'demo', action: 'fetch', args: '' }
  assert.equal(m.validateMember(ok, others), '')
  assert.equal(m.validateMember({ ...ok, args: '{"unit":"all"}' }, others), '')
  assert.match(m.validateMember({ ...ok, app: '' }, others), /应用/)
  assert.match(m.validateMember({ ...ok, action: '' }, others), /动作/)
  assert.match(m.validateMember({ ...ok, args: '[1]' }, others), /JSON 对象/)
  assert.match(m.validateMember({ ...ok, args: '{bad' }, others), /JSON/)
  assert.match(m.validateMember({ ...ok, name: '架构师' }, others), /已经有/, 'the name rule is the same as an agent\'s')
})

test('a tool member needs a tool, not a prompt; its tag is the one the backend writes', () => {
  const fs = require('node:fs')
  const path = require('node:path')
  const ok = { id: '', name: '取数工具', role: '按数据集取数', prompt: '', kind: 'tool', tool: 'data_fetch', args: '{"dataset":"reverse_stats"}' }
  assert.equal(m.validateMember(ok, []), '')
  assert.match(m.validateMember({ ...ok, tool: '  ' }, []), /工具/)
  assert.match(m.validateMember({ ...ok, args: '[1]' }, []), /JSON 对象/)
  assert.equal(m.isScriptedMember({ kind: 'tool' }), true)
  assert.equal(m.isScriptedMember({ kind: 'app' }), true)
  assert.equal(m.isScriptedMember({}), false)
  assert.equal(m.rosterRole({ role: '取数', system_prompt: 'x', kind: 'tool' }), `${m.TOOL_MEMBER_TAG}取数`)
  const go = fs.readFileSync(path.join(__dirname, '..', '..', '..', '..', 'internal', 'bridge', 'team_app_member.go'), 'utf8')
  assert.ok(go.includes(`toolMemberTag = "${m.TOOL_MEMBER_TAG}"`), 'the Go and TS tags must stay equal')
})

test('seeding the defaults keeps whoever is already on the roster, defaults first, nobody twice', () => {
  assert.deepEqual(m.rosterAfterSeeding(['d1', 'd2'], []), ['d1', 'd2'])
  assert.deepEqual(m.rosterAfterSeeding(['d1', 'd2'], ['x', 'd2']), ['d1', 'd2', 'x'])
})

test('avatar helpers are stable', () => {
  assert.equal(m.tintOf('abc'), m.tintOf('abc'))
  assert.ok(m.tintOf('abc') >= 0 && m.tintOf('abc') < 6)
  assert.equal(m.agentIconKey('架构师', '拆解方案、定接口和边界'), 'blocks')
  assert.equal(m.agentIconKey('工程师', '动手实现，并自己跑通'), 'code')
  assert.equal(m.agentIconKey('审查员', '独立复核，只找问题'), 'shield')
  assert.equal(m.agentIconKey('UI 设计师'), 'palette')
  assert.equal(m.agentIconKey('测试工程师'), 'flask', 'a test engineer is a tester first')
  assert.equal(m.agentIconKey('小助手', ''), 'bot')
  assert.equal(m.memberBlurb('', '你是团队里的工程师，按任务说明动手实现。'), '你是团队里的工程师，按任务说明动手实现。'.slice(0, 30))
  assert.equal(m.memberBlurb('写代码', 'x'), '写代码')
})

test('an app member is tagged in the roster, an agent is not; the tag is the one the backend writes', () => {
  const fs = require('node:fs')
  const path = require('node:path')
  assert.equal(m.rosterRole({ role: '写代码', system_prompt: 'x' }), '写代码')
  assert.equal(m.rosterRole({ role: '按日期取数', system_prompt: 'x', kind: 'app' }), `${m.APP_MEMBER_TAG}按日期取数`)
  const go = fs.readFileSync(path.join(__dirname, '..', '..', '..', '..', 'internal', 'bridge', 'team_app_member.go'), 'utf8')
  assert.ok(go.includes(`appMemberTag = "${m.APP_MEMBER_TAG}"`), 'the Go and TS tags must stay equal')
})

test('a member runs as its own expert: the id fits the engine and the file says it cannot hand work on', () => {
  assert.equal(m.memberExpertId('sub_9308ba9b'), 'team-m-sub-9308ba9b')
  assert.match(m.memberExpertId('Sub__X!'), /^team-m-sub-x$/)
  assert.equal(m.memberExpertId('___'), 'team-m-x')
  assert.ok(m.memberExpertId('a'.repeat(200)).length <= 48)
  assert.equal(m.agentExpertId('manager'), 'team-manager')
  assert.equal(m.agentExpertId('sub_1'), 'team-m-sub-1')

  const text = m.memberMarkdown({ name: '架构师', role: '拆解方案', system_prompt: '你是团队里的架构师，先弄清目标再给方案。' })
  assert.match(text, /^---\nname: "架构师"\n/)
  assert.match(text, /category: team/)
  assert.match(text, /先弄清目标再给方案/)
  assert.match(text, /不能把活再派给别人/)
  assert.ok(bytes(text) < 12000)
  const long = m.memberMarkdown({ name: 'x: "y"', system_prompt: '字'.repeat(2000) })
  assert.ok(bytes(long) < 12000, 'the longest allowed prompt still fits the engine limit')
  assert.match(long, /^---\nname: "x: \\"y\\""\n/)
})

test('busy members are the ones running or waiting on the person', () => {
  const row = (id, status, at) => ({ id, agent_id: 'a', agent_name: 'A', title: id, task: id, status, result: '', created_at: at, updated_at: at })
  assert.deepEqual([...m.busyMembers([row('1', 'running', 1), row('2', 'done', 2)])], ['a'])
  // a member waiting for the person still holds its conversation, so it stays busy
  assert.deepEqual([...m.busyMembers([row('1', 'waiting', 1)])], ['a'])
  assert.deepEqual([...m.busyMembers([row('1', 'done', 1)])], [])
})

test('a project profile lays over the custom styles of the person and nothing else leaks across projects', () => {
  const mine = saved({ custom: [{ id: 'mine', name: '我的', rules: '这是一条足够长的规则文字' }], memberIds: ['a'], brief: '旧项目', memberNotes: { a: '旧备注' } })
  const next = m.withProfile(mine, { style_id: 'mine', member_ids: ['b', 'c'], seeded: true, brief: '新项目', member_notes: { b: '注意 B', zzz: '不在名册' } })
  assert.deepEqual(next.memberIds, ['b', 'c'])
  assert.equal(next.styleId, 'mine')
  assert.equal(next.brief, '新项目')
  assert.deepEqual(next.memberNotes, { b: '注意 B' })
  assert.deepEqual(next.custom.map(c => c.id), ['mine'])
  const blank = m.blankSaved(mine)
  assert.deepEqual([blank.memberIds, blank.brief, blank.memberNotes, blank.seeded], [[], '', {}, false])
  assert.deepEqual(blank.custom.map(c => c.id), ['mine'])
  assert.deepEqual(m.toProfile(next), { style_id: 'mine', member_ids: ['b', 'c'], seeded: true, brief: '新项目', member_notes: { b: '注意 B' }, knowledge: {} })
  assert.equal(m.withProfile(mine, null).memberIds.length, 0)
  assert.equal(m.withProfile(mine, { style_id: 'gone' }).styleId, 'steady')
})

test('the project brief and a member note reach the agents and can never make the expert file too big', () => {
  const style = m.BUILTIN_STYLES[0]
  const roster = [{ name: '甲', role: '查数' }, { name: '乙', role: '写稿' }]
  const md = m.managerMarkdown(style, roster, '数据通报项目：每天发群', [{ name: '甲', note: '只读，不许发送' }, { name: '乙', note: '' }])
  assert.ok(md.includes('## 这个项目\n数据通报项目：每天发群'))
  assert.ok(md.includes('- 甲：只读，不许发送'))
  assert.ok(!md.split('## 成员在这个项目里')[1].includes('乙'), 'a member with no note has no line')
  assert.ok(!m.managerMarkdown(style, roster).includes('## 这个项目'), 'no brief, no section')

  const huge = '字'.repeat(4000)
  const crowded = m.managerMarkdown(style, roster, huge, roster.map(r => ({ name: r.name, note: huge })))
  assert.ok(bytes(crowded) <= 11600 + 200, `manager file ${bytes(crowded)}`)
  assert.ok(crowded.includes('## 团队名册') && crowded.includes('- 乙：写稿'), 'the roster is cut last')

  const member = { name: '甲', role: '查数', system_prompt: '你是甲。'.repeat(20) }
  const mm = m.memberMarkdown(member, '项目背景一句', '这位成员要注意的一句')
  assert.ok(mm.includes('## 你在这个项目里要注意的\n这位成员要注意的一句'))
  assert.ok(mm.includes('## 这个项目\n项目背景一句'))
  const big = m.memberMarkdown({ ...member, system_prompt: '长'.repeat(1900) }, huge, huge)
  assert.ok(bytes(big) <= 11600, `member file ${bytes(big)}`)
  assert.equal(m.memberMarkdown(member), m.memberMarkdown(member, '', ''), 'unchanged without a project text')
})

test('fitBytes cuts on a character and keeps within the budget with the ellipsis', () => {
  assert.equal(m.fitBytes('短', 100), '短')
  const cut = m.fitBytes('你好世界你好世界', 13)
  assert.ok(bytes(cut) <= 13 && cut.endsWith('…') && cut.length < 8, cut)
  assert.equal(m.fitBytes('任意', 0), '')
})

test('only a task that is being worked on or waits for the person can be stopped, and the confirmation says which', () => {
  for (const s of ['running', 'waiting']) assert.equal(m.canStopHandoff(s), true, s)
  for (const s of ['done', 'failed', 'canceled', 'anything else']) assert.equal(m.canStopHandoff(s), false, s)
  const running = m.stopHandoffWords({ title: '整理报告', agent_name: '工程师', status: 'running' })
  assert.match(running, /「工程师」的「整理报告」/)
  assert.match(running, /不会撤回/)
  const waiting = m.stopHandoffWords({ title: '', agent_name: '', status: 'waiting' })
  assert.match(waiting, /「成员」的「这项任务」/)
  assert.match(waiting, /等你批准/)
})

test('a graph reads as progress, its tasks as states, and canceling says what it stops', () => {
  const g = {
    run: { id: 'gr_1', goal: '审一遍改动', status: 'waiting', summary: '', max_concurrent: 3, created_at: 1, updated_at: 1 },
    tasks: [
      { id: 'gr_1:a', local_id: 'a', agent_id: 'm1', agent_name: '工程师', title: '读代码', task: 't', depends_on: [], status: 'done', handoff_id: 'h1', result: 'r', seq: 0 },
      { id: 'gr_1:b', local_id: 'b', agent_id: 'm2', agent_name: '审查员', title: '挑毛病', task: 't', depends_on: ['a'], status: 'waiting', handoff_id: 'h2', result: '', seq: 1 },
      { id: 'gr_1:c', local_id: 'c', agent_id: 'm1', agent_name: '工程师', title: '汇总', task: 't', depends_on: ['a', 'b'], status: 'pending', handoff_id: '', result: '', seq: 2 },
    ],
  }
  assert.equal(m.graphProgress(g), '1 / 3 已完成，1 项等你批准')
  assert.equal(m.graphDependsLine(g.tasks[0]), '')
  assert.equal(m.graphDependsLine(g.tasks[2]), '等 a、b')
  assert.equal(m.graphTaskState('pending'), 'pending')
  assert.equal(m.graphTaskState('skipped'), 'skipped')
  assert.equal(m.graphTaskState('running'), 'running')
  for (const s of ['running', 'waiting']) assert.equal(m.canCancelGraph(s), true, s)
  for (const s of ['done', 'failed', 'canceled']) assert.equal(m.canCancelGraph(s), false, s)
  const words = m.cancelGraphWords(g)
  assert.match(words, /「审一遍改动」/)
  assert.match(words, /1 项正在做或等你批准的会被停下/)
  assert.match(words, /1 项还没开始的不会再开始/)
  assert.equal(m.cancelGraphWords({ run: { ...g.run, goal: '' }, tasks: [] }), '取消这张任务图？')
})

test('a knowledge base is kept for the manager and the roster, cleaned, and reaches the agents within the engine limit', () => {
  const s = m.normalizeSaved({
    memberIds: ['a'],
    knowledge: {
      manager: [{ id: 'k1', title: ' 调度要点 ', body: ' 先看进度 ' }, { id: 'k1', title: '重名编号', body: '内容' }, { title: '没正文', body: ' ' }],
      a: [{ id: 'x', title: '口径', body: '按月' }],
      ghost: [{ id: 'g', title: '不在名册', body: '丢弃' }],
    },
  })
  assert.deepEqual(Object.keys(s.knowledge).sort(), ['a', 'manager'])
  assert.equal(s.knowledge.manager.length, 2)
  assert.equal(s.knowledge.manager[0].title, '调度要点')
  assert.notEqual(s.knowledge.manager[1].id, 'k1', 'a repeated id is renumbered, not lost')
  assert.deepEqual(m.toProfile(s).knowledge, s.knowledge)

  const style = m.BUILTIN_STYLES[0]
  const roster = [{ name: '甲', role: '查数' }]
  const md = m.managerMarkdown(style, roster, '', [], s.knowledge.manager)
  assert.ok(md.includes('## 你的知识库') && md.includes('### 调度要点\n先看进度'), 'what fits is written out whole')

  const huge = [{ id: 'h', title: '会议纪要', body: '字'.repeat(6000) }, { id: 's', title: '短要点', body: '一句话' }]
  const big = m.managerMarkdown(style, roster, '', [], huge)
  assert.ok(bytes(big) <= 12000, 'never over the engine limit')
  assert.ok(big.includes('「会议纪要」') && big.includes('「短要点」') && big.includes('team_profile'), 'what does not fit is named with where to read it')
  assert.ok(!big.includes('字'.repeat(50)), 'and is not cut in half')

  const mm = m.memberMarkdown({ name: '甲', system_prompt: '你是甲，负责查数。' }, '背景'.repeat(2500), '', huge)
  assert.ok(bytes(mm) <= 12000 && mm.includes('「会议纪要」'), 'a long brief cannot squeeze the knowledge names out of a member file')
})

test('a knowledge entry needs a title and text, and each agent has a limit', () => {
  assert.ok(m.validateKnowledge(' ', '内容', 0, false))
  assert.ok(m.validateKnowledge('标题', ' ', 0, false))
  assert.ok(m.validateKnowledge('标题', '字'.repeat(m.MAX_KNOWLEDGE_BODY_RUNES + 1), 0, false))
  assert.ok(m.validateKnowledge('标题', '内容', m.MAX_KNOWLEDGE_ITEMS, false), 'a new one over the limit is refused')
  assert.equal(m.validateKnowledge('标题', '内容', m.MAX_KNOWLEDGE_ITEMS, true), '', 'editing one at the limit is fine')
  assert.equal(m.validateKnowledge('标题', '内容', 0, false), '')
})

test('a role text longer than the engine allows is cut in a member file, so the file still loads', () => {
  const long = '字'.repeat(4000)
  const md = m.memberMarkdown({ name: '甲', system_prompt: long }, '项目背景', '备注', [{ id: 'k', title: '要点', body: '内容' }])
  assert.ok(bytes(md) <= 12000, 'under the limit')
  assert.ok(md.includes('角色设定太长') && md.includes('## 现在的情况') && md.includes('项目背景') && md.includes('### 要点'))
  const short = m.memberMarkdown({ name: '甲', system_prompt: '你是甲。' })
  assert.ok(!short.includes('角色设定太长'), 'a role that fits is untouched')
})

// The backend writes member expert files too (internal/bridge/team_experts.go); both sides must produce the same
// text, so they share this golden file. UPDATE_GOLDEN=1 rewrites it from this model.
test('member expert files match the golden file the backend checks against', () => {
  const fs = require('node:fs')
  const path = require('node:path')
  const file = path.join(__dirname, '..', '..', '..', '..', 'internal', 'bridge', 'testdata', 'member_expert_golden.json')
  const kb = [
    { id: 'k1', title: '口径', body: '  按月累计，\n不含县直。 ' },
    { id: 'k2', title: '样稿', body: '表头：分局 | 目标 | 完成' },
  ]
  const cases = [
    { name: 'short role', member: { name: '甲', role: '查数', system_prompt: '你是甲，负责查数。' }, brief: '', note: '', knowledge: [] },
    { name: 'brief note and knowledge', member: { name: '乙', role: '写稿', system_prompt: '你是乙。\n先读数据再写稿。' }, brief: '数据通报项目：每天发群', note: '只读，不许发送', knowledge: kb },
    { name: 'no role uses the prompt', member: { name: 'x: "y"', role: '', system_prompt: '  你是丙，负责复核，  只找问题，不做原作者。  ' }, brief: '背景', note: '', knowledge: [] },
    { name: 'role too long is cut', member: { name: '丁', role: '长文', system_prompt: '字'.repeat(4500) }, brief: '项目背景', note: '备注', knowledge: [{ id: 'k', title: '要点', body: '内容' }] },
    { name: 'long brief keeps knowledge names', member: { name: '戊', role: '', system_prompt: '你是戊，负责查数。' }, brief: '背景'.repeat(2500), note: '要注意的'.repeat(300), knowledge: [{ id: 'h', title: '会议纪要', body: '字'.repeat(6000) }, { id: 's', title: '短要点', body: '一句话' }] },
    { name: 'long name and emoji', member: { name: '名字特别特别特别特别长的成员甲乙丙丁戊己庚辛', role: '🌷职责🌷', system_prompt: '你是成员🌷。' }, brief: '', note: '', knowledge: kb },
  ]
  const got = cases.map(c => ({ ...c, want: m.memberMarkdown(c.member, c.brief, c.note, c.knowledge) }))
  if (process.env.UPDATE_GOLDEN === '1') fs.mkdirSync(path.dirname(file), { recursive: true })
  if (process.env.UPDATE_GOLDEN === '1') fs.writeFileSync(file, `${JSON.stringify({ cases: got }, null, 1)}\n`)
  assert.deepEqual(JSON.parse(fs.readFileSync(file, 'utf8')).cases, got)
})
// The management agent's file is written by the backend as well (internal/bridge/team_manager.go): the words come
// from a generated Go file, and the layout is held to this model's output by a golden file.
test('the backend copy of the management agent text is up to date', () => {
  const fs = require('node:fs')
  const gen = require('./gen-team-manager-go.cjs')
  assert.equal(fs.readFileSync(gen.target, 'utf8'), gen.render(), 'run: node scripts/gen-team-manager-go.cjs')
})

test('management agent files match the golden file the backend checks against', () => {
  const fs = require('node:fs')
  const path = require('node:path')
  const file = path.join(__dirname, '..', '..', '..', '..', 'internal', 'bridge', 'testdata', 'manager_expert_golden.json')
  const steady = m.BUILTIN_STYLES[0]
  const mine = { id: 'custom-x', name: '风格: "稳"', tagline: '', rules: '  先问清楚，再动手。\n最后复核一遍。  ', builtin: false }
  const roster = [{ name: '甲', role: '查数' }, { name: '乙', role: '写稿，只写不发' }, { name: '丙', role: '' }]
  const notes = [{ name: '甲', note: '只读，不许发送' }, { name: '乙', note: '  两行\n   备注  ' }, { name: '丙', note: '' }]
  const kb = [{ id: 'k1', title: '调度要点', body: ' 先看进度，再派活 ' }, { id: 'k2', title: '口径', body: '按月累计' }]
  const odd = [
    { name: 'a: "b"', role: '带 "引号" 和: 冒号' },
    { name: '🌷花\n名', role: '职责🌷\n换行   空格' },
    { name: '名字特别特别特别特别长的成员甲乙丙丁戊己庚辛', role: '长'.repeat(80) },
    { name: '空职责', role: '' },
  ]
  const hugeKb = [{ id: 'h', title: '会议纪要', body: '字'.repeat(6000) }, { id: 's', title: '短要点', body: '一句话' }]
  const many = Array.from({ length: 400 }, (_, i) => ({ name: `成员${i}`, role: '负责一件很具体的事情，写得比较长一些以便占满空间' }))
  const cases = [
    { name: 'default style', style: steady, roster, brief: '数据通报项目：每天发群', notes, knowledge: kb },
    { name: 'custom style', style: mine, roster, brief: '', notes: [], knowledge: [] },
    { name: 'special characters in the roster', style: m.BUILTIN_STYLES[1], roster: odd, brief: '', notes: [{ name: odd[1].name, note: 'x\n\ny' }], knowledge: [] },
    { name: 'knowledge too long is named', style: steady, roster, brief: '背景'.repeat(2000), notes: roster.map(r => ({ name: r.name, note: '要注意的'.repeat(500) })), knowledge: hugeKb },
    { name: 'empty team', style: m.BUILTIN_STYLES[2], roster: [], brief: '', notes: [], knowledge: [] },
    { name: 'very long roster is cut', style: steady, roster: many, brief: '', notes: [], knowledge: kb },
  ]
  const got = cases.map(c => ({ ...c, want: m.managerMarkdown(c.style, c.roster, c.brief, c.notes, c.knowledge) }))
  if (process.env.UPDATE_GOLDEN === '1') fs.writeFileSync(file, `${JSON.stringify({ cases: got }, null, 1)}\n`)
  assert.deepEqual(JSON.parse(fs.readFileSync(file, 'utf8')).cases, got)
})
// ---- Rounds, revision chains and structured report-backs (shapes observed in a real production deployment) ----

const ho = (id, title, created, status = 'done', agent = 'a1') => ({
  id, agent_id: agent, agent_name: '成员' + agent, title, task: '', status, result: '', created_at: created, updated_at: created,
})

test('handoffs cluster into rounds by time gaps, newest round first, dispatch order inside', () => {
  // day 1: three close together; 3 hours later two more = second round; next day one = third round
  const rows = [
    ho('h5', '写稿', 1020000),
    ho('h1', '取数', 1000000),
    ho('h3', '复核', 1000000 + 3400),
    ho('h2', '写稿', 1000000 + 1800),
    ho('h4', '发送', 1000000 + 3500),
  ]
  const rounds = m.handoffRounds(rows)
  assert.equal(rounds.length, 2)
  assert.deepEqual(rounds[0].items.map(r => r.id), ['h5']) // newest first
  assert.deepEqual(rounds[1].items.map(r => r.id), ['h1', 'h2', 'h3', 'h4']) // dispatch order inside
  assert.equal(rounds[1].start, 1000000 * 1000)
  // exactly at the gap boundary it is still the same round
  const tight = m.handoffRounds([ho('a', 'x', 1000000), ho('b', 'y', 1000000 + 7200)])
  assert.equal(tight.length, 1)
  assert.equal(m.handoffRounds([ho('a', 'x', 1000000), ho('b', 'y', 1000000 + 7201)]).length, 2)
  assert.equal(m.handoffRounds([]).length, 0)
})

test('chainBase strips version tails, repeatedly, and leaves plain titles alone', () => {
  assert.equal(m.chainBase('写装维线通报稿'), '写装维线通报稿')
  assert.equal(m.chainBase('写装维线通报稿v3'), '写装维线通报稿')
  assert.equal(m.chainBase('写装维线通报稿（修订）'), '写装维线通报稿')
  assert.equal(m.chainBase('重预检千兆提速稿v3'), '重预检千兆提速稿')
  assert.equal(m.chainBase('通报稿v2修订'), '通报稿')
  assert.equal(m.chainBase('出考核发力清单 终版'), '出考核发力清单')
  assert.equal(m.chainBase('复核发展线通报稿第二版'), '复核发展线通报稿')
  assert.equal(m.chainBase(''), '')
})

test('roundEntries collapses revisions into one entry in first-dispatch order', () => {
  const items = [
    ho('h1', '写通报稿', 1000, 'done'),
    ho('h2', '取数', 1001, 'done'),
    ho('h3', '写通报稿v2', 1002, 'done'),
    ho('h4', '写通报稿v3', 1003, 'failed'),
  ]
  const entries = m.roundEntries(items)
  assert.equal(entries.length, 2)
  const chain = entries.find(e => e.items.length > 1)
  assert.equal(chain.base, '写通报稿')
  assert.deepEqual(chain.items.map(r => r.id), ['h1', 'h3', 'h4'])
  assert.equal(entries[0].base, '写通报稿') // first dispatch order: 写通报稿 before 取数
})

test('roundCounts and roundMembers describe a round for its header', () => {
  const round = { items: [ho('h1', 'a', 1, 'done', 'x'), ho('h2', 'b', 2, 'running', 'y'), ho('h3', 'c', 3, 'done', 'x')] }
  const counts = m.roundCounts(round)
  assert.equal(counts.done, 2)
  assert.equal(counts.running, 1)
  assert.deepEqual(m.roundMembers(round).map(r => r.id), ['x', 'y'])
})

test('resultSections reads the four-part report-back; unstructured text stays plain', () => {
  const real = [
    '### 结论', '', '预检通过，receipt=abc。', '', '### 验证', '', '- 调用工具 x1', '', '### 未验证的地方', '', '- 下轮补', '', '### 产物', '', 'text: 正文',
  ].join('\n')
  const sections = m.resultSections(real)
  assert.deepEqual(sections.map(s => s.key), ['结论', '验证', '未验证', '产物'])
  assert.equal(sections[0].text, '预检通过，receipt=abc。')
  assert.equal(sections[3].text, 'text: 正文')
  // leading text before the first header is kept under 开头
  const withIntro = m.resultSections('先说一句。\n\n## 结论\n行')
  assert.equal(withIntro[0].key, '开头')
  assert.equal(withIntro[0].text, '先说一句。')
  assert.equal(withIntro[1].key, '结论')
  // decoration variants: bold, colon, plain
  assert.equal(m.resultSections('**结论**\n行')?.[0].key, '结论')
  assert.equal(m.resultSections('验证：\n行')?.[0].key, '验证')
  // no structure -> null, the page renders it as plain text
  assert.equal(m.resultSections('就是一段话，没有分段标题。'), null)
  assert.equal(m.resultSections(''), null)
  // a header word inside prose is not a section head
  assert.equal(m.resultSections('我验证了一下没有问题，结论明天给。'), null)
})

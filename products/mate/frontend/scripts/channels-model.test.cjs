const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const {
  ALLOW_ALL_CONFIRM, COMMANDS, SAFETY_NOTE, blurbOf, buildRequest, channelOf, connectedCount, draftOf, errorText, friendlyProblem,
  isDirty, labelOf, markOf, notesOf, orderPlatforms, safeQr, statusOf, toggleRequest,
} = loadTs('src/models/channelsModel.ts')

const tg = { id: 'telegram', label: 'Telegram', qr_login: false, fields: [{ key: 'bot_token', label: 'Bot Token', secret: true }] }
const wecom = {
  id: 'wecom', label: '企业微信', qr_login: false,
  fields: [{ key: 'bot_id', label: 'Bot ID', secret: false }, { key: 'secret', label: 'Secret', secret: true }, { key: 'webhook_url', label: 'Webhook', secret: false }],
}
const wx = { id: 'weixin', label: '微信（iLink）', qr_login: true, fields: null }
const chan = (extra = {}) => ({ platform: 'telegram', enabled: true, running: true, allow_all: false, allow_from: ['10086'], fields: {}, secrets_set: { bot_token: true }, logged_in: false, ...extra })

test('a technical suffix on the platform label is dropped for people, but never the whole name', () => {
  assert.equal(labelOf(wx), '微信')
  assert.equal(labelOf(tg), 'Telegram')
  assert.equal(labelOf({ ...tg, label: 'Foo (beta)' }), 'Foo')
  assert.equal(labelOf({ ...tg, label: '（内测）' }), '（内测）')
})

test('platforms come in office order, unknown ones last in the engine\'s order, and a bad list is empty', () => {
  const extra1 = { id: 'zulip', label: 'Zulip', qr_login: false, fields: [] }
  const extra2 = { id: 'matrix', label: 'Matrix', qr_login: false, fields: [] }
  const engine = [tg, extra1, { id: 'feishu', label: '飞书', qr_login: false, fields: [] }, wx, extra2, wecom, { id: 'dingtalk', label: '钉钉', qr_login: false, fields: [] }, { id: 'discord', label: 'Discord', qr_login: false, fields: [] }]
  assert.deepEqual(orderPlatforms(engine).map(p => p.id), ['weixin', 'wecom', 'dingtalk', 'feishu', 'telegram', 'discord', 'zulip', 'matrix'])
  assert.deepEqual(engine.map(p => p.id).slice(0, 2), ['telegram', 'zulip'], 'the engine\'s list is not reordered in place')
  assert.deepEqual(orderPlatforms(null), [])
  assert.deepEqual(orderPlatforms(undefined), [])
})

test('every known platform has its own line and tile; an unknown one gets a plain line and its first character', () => {
  for (const p of [tg, wecom, wx]) {
    assert.ok(blurbOf(p).length > 8)
    assert.ok(markOf(p).length >= 1)
  }
  assert.notEqual(blurbOf(wx), blurbOf(tg))
  assert.equal(markOf(wx), '微')
  assert.equal(markOf(tg), 'T')
  const other = { id: 'zulip', label: 'Zulip (x)', qr_login: false, fields: [] }
  assert.equal(markOf(other), 'Z')
  assert.ok(blurbOf(other).includes('机器人'))
})

test('a channel is found by platform id, whatever the list is', () => {
  const c = chan()
  assert.equal(channelOf([c], 'telegram'), c)
  assert.equal(channelOf([c], 'weixin'), undefined)
  assert.equal(channelOf(null, 'telegram'), undefined)
})

test('each state of a card says one plain thing', () => {
  assert.deepEqual(statusOf(tg, undefined), { tone: 'off', text: '还没有连接' })
  assert.equal(statusOf(tg, chan({ problems: ['bot_token is required'] })).tone, 'bad')
  assert.ok(statusOf(tg, chan({ problems: ['a', 'b'] })).text.includes('a；b'))
  assert.deepEqual(statusOf(tg, chan({ enabled: false })), { tone: 'off', text: '已暂停' })
  assert.equal(statusOf(wx, chan({ platform: 'weixin', logged_in: false })).text, '还没有扫码登录')
  assert.equal(statusOf(tg, chan({ allow_from: [] })).tone, 'warn')
  assert.ok(statusOf(tg, chan({ allow_from: [] })).text.includes('拒绝'))
  assert.equal(statusOf(tg, chan({ running: false })).tone, 'warn')
  assert.deepEqual(statusOf(tg, chan()), { tone: 'ok', text: '已连接，1 位用户可用' })
  assert.equal(statusOf(tg, chan({ allow_from: ['a', 'b', 'c'] })).text, '已连接，3 位用户可用')
})

test('what the engine complains about is put in words when it is a missing field, and left alone otherwise', () => {
  const feishu = { id: 'feishu', label: '飞书', qr_login: false, fields: [{ key: 'app_id', label: 'App ID', secret: false }, { key: 'app_secret', label: 'App Secret', secret: true }] }
  assert.equal(friendlyProblem(tg, 'telegram: bot_token is required'), '请填写「Bot Token」')
  assert.equal(friendlyProblem(tg, 'bot_token is required'), '请填写「Bot Token」')
  assert.equal(friendlyProblem(feishu, 'app_id is required；app_secret is required'), '请填写「App ID」；请填写「App Secret」')
  assert.equal(friendlyProblem(feishu, 'feishu: app_id and app_secret are required'), '请填写「App ID」和「App Secret」')
  assert.equal(friendlyProblem(wecom, 'bot_id is required'), '请填写「Bot ID」')
  assert.ok(friendlyProblem(wecom, 'wecom: bot_id+secret (aibot) or webhook_key/webhook_url (group robot) is required').includes('群机器人'))
  assert.equal(friendlyProblem(tg, 'dial tcp 1.2.3.4:443: i/o timeout'), 'dial tcp 1.2.3.4:443: i/o timeout')
  assert.equal(friendlyProblem(tg, 'nope_key is required'), 'nope_key is required', 'a key the platform does not have is not guessed at')
  assert.equal(friendlyProblem(tg, ''), '')
  assert.equal(friendlyProblem(wx, 'weixin: something odd'), 'weixin: something odd')
  assert.ok(statusOf(tg, chan({ problems: ['bot_token is required'] })).text.includes('请填写「Bot Token」'))
})

test('"anyone can use it" is never shown as a calm green state', () => {
  const s = statusOf(tg, chan({ allow_all: true, allow_from: [] }))
  assert.equal(s.tone, 'warn')
  assert.ok(s.text.includes('任何人'))
})

test('problems outrank the switch being off, and a paused channel is not "waiting for a scan"', () => {
  assert.equal(statusOf(tg, chan({ enabled: false, problems: ['x'] })).tone, 'bad')
  assert.equal(statusOf(wx, chan({ platform: 'weixin', enabled: false, logged_in: false })).text, '已暂停')
})

test('only switched-on, running, problem-free channels are counted as connected', () => {
  const list = [wx, wecom, tg]
  const channels = [
    chan(),
    chan({ platform: 'wecom', running: false }),
    chan({ platform: 'weixin', enabled: false }),
  ]
  assert.equal(connectedCount(list, channels), 1)
  assert.equal(connectedCount(list, [chan({ problems: ['x'] })]), 0)
  assert.equal(connectedCount(list, null), 0)
})

test('a draft starts from what is saved, with secrets empty, and from "on" for a new channel', () => {
  const fresh = draftOf(tg, undefined)
  assert.deepEqual(fresh, { enabled: true, allowAll: false, allowList: [], values: { bot_token: '' } })
  const saved = draftOf(wecom, chan({ platform: 'wecom', enabled: false, allow_all: true, allow_from: ['u1', 'u2'], fields: { bot_id: 'b1', webhook_url: 'https://h/x' } }))
  assert.deepEqual(saved, { enabled: false, allowAll: true, allowList: ['u1', 'u2'], values: { bot_id: 'b1', secret: '', webhook_url: 'https://h/x' } })
  const list = ['x']
  const c = chan({ allow_from: list })
  draftOf(tg, c).allowList.push('y')
  assert.deepEqual(list, ['x'], 'the draft does not edit the saved list')
  assert.deepEqual(draftOf(wx, undefined).values, {}, 'a platform without fields has no values')
})

test('the draft is "changed" for any edit and "not changed" when put back', () => {
  const c = chan({ platform: 'wecom', fields: { bot_id: 'b1' }, allow_from: ['u1'] })
  const d = draftOf(wecom, c)
  assert.equal(isDirty(wecom, c, d), false)
  assert.equal(isDirty(wecom, c, { ...d, enabled: false }), true)
  assert.equal(isDirty(wecom, c, { ...d, allowAll: true }), true)
  assert.equal(isDirty(wecom, c, { ...d, allowList: ['u1', 'u2'] }), true)
  assert.equal(isDirty(wecom, c, { ...d, allowList: [] }), true)
  assert.equal(isDirty(wecom, c, { ...d, values: { ...d.values, bot_id: 'b2' } }), true)
  assert.equal(isDirty(wecom, c, { ...d, values: { ...d.values, bot_id: ' b1 ' } }), false, 'spaces around a value are not an edit')
  assert.equal(isDirty(wecom, c, { ...d, values: { ...d.values, secret: 'new' } }), true, 'typing a secret is an edit')
  assert.equal(isDirty(wecom, c, { ...d, values: { ...d.values, secret: '   ' } }), false)
})

test('saving sends trimmed values, and a secret left empty is left out so the saved one stays', () => {
  const d = { enabled: true, allowAll: false, allowList: ['u1'], values: { bot_id: ' b1 ', secret: '', webhook_url: '' } }
  assert.deepEqual(buildRequest(wecom, d), {
    platform: 'wecom', enabled: true, allow_all: false, allow_from: ['u1'], fields: { bot_id: 'b1', webhook_url: '' },
  })
  const typed = { ...d, values: { ...d.values, secret: ' s3cret ' } }
  assert.equal(buildRequest(wecom, typed).fields.secret, 's3cret')
  const req = buildRequest(wecom, d)
  req.allow_from.push('x')
  assert.deepEqual(d.allowList, ['u1'], 'the request does not share the draft\'s list')
})

test('switching a saved channel sends its plain fields back (the engine clears a missing one) and no secret', () => {
  const c = chan({ platform: 'wecom', allow_from: ['u1'], fields: { bot_id: 'b1', webhook_url: 'https://h/x' }, secrets_set: { secret: true } })
  const req = toggleRequest(c, false)
  assert.deepEqual(req, { platform: 'wecom', enabled: false, allow_all: false, allow_from: ['u1'], fields: { bot_id: 'b1', webhook_url: 'https://h/x' } })
  assert.ok(!('secret' in req.fields))
  req.allow_from.push('x')
  req.fields.bot_id = 'changed'
  assert.deepEqual(c.allow_from, ['u1'])
  assert.equal(c.fields.bot_id, 'b1')
})

test('before saving: open-to-all is a danger, an empty list is a warning, and a WeChat channel waits for its scan', () => {
  const base = draftOf(tg, undefined)
  const open = notesOf(tg, undefined, { ...base, allowAll: true })
  assert.equal(open.length, 1)
  assert.equal(open[0].tone, 'danger')
  const empty = notesOf(tg, undefined, base)
  assert.equal(empty.length, 1)
  assert.equal(empty[0].tone, 'warn')
  assert.deepEqual(notesOf(tg, undefined, { ...base, allowList: ['u1'] }), [])
  assert.deepEqual(notesOf(tg, undefined, { ...base, enabled: false }), [], 'a switched-off channel needs no list yet')
  const wxDraft = draftOf(wx, undefined)
  assert.deepEqual(notesOf(wx, undefined, wxDraft), [], 'not scanned yet: the scan fills the person in')
  assert.equal(notesOf(wx, chan({ platform: 'weixin', logged_in: true, allow_from: [] }), draftOf(wx, chan({ platform: 'weixin', logged_in: true, allow_from: [] }))).length, 1)
  assert.equal(notesOf(tg, undefined, { ...base, allowAll: true, allowList: [] }).length, 1, 'one note, the stronger one')
})

test('the question asked before opening a bot to everyone names what it risks and has a safe default wording', () => {
  assert.ok(ALLOW_ALL_CONFIRM.title.includes('任何人'))
  assert.ok(ALLOW_ALL_CONFIRM.message.includes('文件'))
  assert.ok(ALLOW_ALL_CONFIRM.message.includes('命令'))
  assert.notEqual(ALLOW_ALL_CONFIRM.okText, ALLOW_ALL_CONFIRM.cancelText)
})

test('the safety line says who may use the bot by default and what the bot can touch', () => {
  assert.ok(SAFETY_NOTE.includes('默认'))
  assert.ok(SAFETY_NOTE.includes('文件'))
  assert.ok(SAFETY_NOTE.includes('命令'))
})

test('a scan image is put on the page only when it is an inline picture', () => {
  assert.equal(safeQr('data:image/png;base64,iVBORw0KGgo='), 'data:image/png;base64,iVBORw0KGgo=')
  assert.equal(safeQr('data:image/gif;base64,R0lGODlhAQABAAAAACw='), 'data:image/gif;base64,R0lGODlhAQABAAAAACw=')
  assert.equal(safeQr('https://example.com/qr.png'), '')
  assert.equal(safeQr('javascript:alert(1)'), '')
  assert.equal(safeQr('data:text/html;base64,PHNjcmlwdD4='), '')
  assert.equal(safeQr('data:image/svg+xml;base64,PHN2Zz4='), '')
  assert.equal(safeQr('data:image/png;base64,abc" onerror="x'), '')
  assert.equal(safeQr(''), '')
  assert.equal(safeQr(undefined), '')
})

test('the guide lists the commands the bot understands', () => {
  assert.deepEqual(COMMANDS.map(c => c.cmd), ['/new', '/stop', '/approve', '/deny', '/help'])
  assert.ok(COMMANDS.every(c => c.text.length > 2))
})

test('an error from the engine is shown as its text, or as a plain line when it has none', () => {
  assert.equal(errorText(new Error('  bot_token is required ')), 'bot_token is required')
  assert.equal(errorText('连接失败'), '连接失败')
  assert.ok(errorText(new Error('')).includes('没有成功'))
  assert.ok(errorText(undefined).includes('没有成功'))
  assert.ok(errorText({ code: 1 }).includes('没有成功'))
})

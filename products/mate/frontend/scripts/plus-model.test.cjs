const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { conversationFiles, folderName, folderOf, skillAsk, withSkill } = loadTs('src/models/plusModel.ts')

// What parseArtifact would make of a deliver_file row: the test only needs the record, so the "content" is its id.
const records = {
  a: { id: 'a', path: 'E:/work/会议纪要.docx', name: '会议纪要.docx', status: 'new' },
  b: { id: 'b', path: 'E:\\work\\预算.xlsx', name: '预算.xlsx', status: 'new_version' },
  c: { id: 'c', path: 'E:/work/旧稿.docx', name: '旧稿.docx', status: 'removed' },
}
const parse = content => records[content] ?? null
const delivered = id => ({ role: 'assistant', type: 'tool_call', toolName: 'deliver_file', content: id })
const said = (content, extra = {}) => ({ role: 'user', type: 'text', content, ...extra })

test('delivered files come first, newest first, without the ones the person removed', () => {
  const files = conversationFiles([said('开始'), delivered('a'), delivered('c'), delivered('b')], parse)
  assert.deepEqual(files.map(f => [f.name, f.source]), [['预算.xlsx', 'delivered'], ['会议纪要.docx', 'delivered']])
  // Paths are kept with forward slashes, like the composer's.
  assert.equal(files[0].path, 'E:/work/预算.xlsx')
})

test('files the person named with an @ follow, from the latest message back, each once', () => {
  const messages = [
    said('@E:/docs/甲.xlsx 请汇总'),
    delivered('a'),
    said('@"E:/my docs/乙 报告.pdf" 和 @E:\\docs\\丙.csv 对比一下'),
    said('再看一次 @E:/docs/甲.xlsx'),
  ]
  const files = conversationFiles(messages, parse)
  assert.deepEqual(files.map(f => f.name), ['会议纪要.docx', '甲.xlsx', '乙 报告.pdf', '丙.csv'])
  assert.deepEqual(files.map(f => f.source), ['delivered', 'attached', 'attached', 'attached'])
  assert.equal(files[2].path, 'E:/my docs/乙 报告.pdf')
  assert.equal(files[3].path, 'E:/docs/丙.csv')
})

test('a file delivered and then mentioned is one entry, whatever the slashes and case', () => {
  const files = conversationFiles([delivered('a'), said('@e:\\WORK\\会议纪要.docx 再改改')], parse)
  assert.equal(files.length, 1)
  assert.equal(files[0].source, 'delivered')
})

test('words that only look like mentions are not files', () => {
  const files = conversationFiles([
    said('@张三 请看一下，邮箱是 zhang@example.com，还有 @李四.'),
    said('这是别人的话', { role: 'assistant' }),
    { role: 'user', type: 'approval', content: '@E:/x/y.docx' },
  ], parse)
  assert.deepEqual(files, [])
})

test('nothing in the conversation, nothing to point at', () => {
  assert.deepEqual(conversationFiles([], parse), [])
  assert.deepEqual(conversationFiles([said('你好')], parse), [])
})

test('the folder of a file, whatever the slashes', () => {
  assert.equal(folderOf('E:/work/会议纪要.docx'), 'E:/work')
  assert.equal(folderOf('E:\\my docs\\乙.pdf'), 'E:/my docs')
  assert.equal(folderOf('/home/me/a.txt'), '/home/me')
  assert.equal(folderOf('/a.txt'), '/')
  assert.equal(folderOf('a.txt'), '')
  assert.equal(folderName('E:/work/samples/会议纪要.docx'), 'samples')
  assert.equal(folderName('E:\\my docs\\乙.pdf'), 'my docs')
  assert.equal(folderName('/a.txt'), '')
  assert.equal(folderName('a.txt'), '')
})

test('a renamed skill is asked for by its name and its id; one without a rename by its own name', () => {
  assert.equal(skillAsk('office-xlsx', 'Excel 表格'), '请使用「Excel 表格」技能（office-xlsx）：')
  assert.equal(skillAsk('my-flow', 'my-flow'), '请使用「my-flow」技能：')
  assert.equal(skillAsk('my-flow', ''), '请使用「my-flow」技能：')
})

test('asking for a skill puts the phrase first, swaps another skill\'s, and keeps what was written', () => {
  const xlsx = skillAsk('office-xlsx', 'Excel 表格')
  const report = skillAsk('office-report', '数据分析与通报')
  const mine = skillAsk('my-flow', 'my-flow')
  assert.equal(withSkill('', xlsx), xlsx)
  assert.equal(withSkill('整理本周工作', xlsx), `${xlsx}整理本周工作`)
  // Another skill's phrase, with or without the id in brackets, is swapped.
  assert.equal(withSkill(`${report}整理一下`, xlsx), `${xlsx}整理一下`)
  assert.equal(withSkill(`${mine}整理一下`, xlsx), `${xlsx}整理一下`)
  assert.equal(withSkill(`${xlsx}整理一下`, mine), `${mine}整理一下`)
  // The same skill again changes nothing.
  assert.equal(withSkill(`${xlsx}整理一下`, xlsx), `${xlsx}整理一下`)
  // A skill is not swapped in the middle of a sentence.
  assert.equal(withSkill(`先看看${report}怎么用`, xlsx), `${xlsx}先看看${report}怎么用`)
})

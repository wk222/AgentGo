const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { plainText } = loadTs('src/models/copyModel.ts')

test('emphasis, code ticks and heading marks come off; the words stay', () => {
  assert.equal(plainText('**要点概览**'), '要点概览')
  assert.equal(plainText('## 本周计划'), '本周计划')
  assert.equal(plainText('这是*强调*的文字，这是__加粗__，这是~~作废~~，这是`code`'), '这是强调的文字，这是加粗，这是作废，这是code')
  assert.equal(plainText('> 引用的话'), '引用的话')
})

test('bullets and numbers survive, with the bold inside them gone', () => {
  const md = '**要点概览**\n- **会议结论**：10 月销售同比增长 12%\n* 待办事项：共 3 项\n+ 风险\n1. 第一步\n2. **第二步**'
  assert.equal(plainText(md), '要点概览\n- 会议结论：10 月销售同比增长 12%\n- 待办事项：共 3 项\n- 风险\n1. 第一步\n2. 第二步')
})

test('words that only look like markup are left alone', () => {
  assert.equal(plainText('文件名 deliver_file 和 snake_case_name'), '文件名 deliver_file 和 snake_case_name')
  assert.equal(plainText('算式 2*3*4 等于 24，3 * 4 = 12'), '算式 2*3*4 等于 24，3 * 4 = 12')
  assert.equal(plainText('完成率 100%（共 3 项）'), '完成率 100%（共 3 项）')
})

test('a table becomes tab-separated rows without the divider, so it pastes into Excel as cells', () => {
  const md = '| 姓名 | 金额 |\n|---|---:|\n| **张三** | 100 |\n| 李四 | 2,300 |'
  assert.equal(plainText(md), '姓名\t金额\n张三\t100\n李四\t2,300')
  assert.equal(plainText('| a | b |\n| --- | :---: |\n| 1 | 2 |'), 'a\tb\n1\t2')
  // A rule line is not a table divider, and goes.
  assert.equal(plainText('前\n\n---\n\n后'), '前\n\n后')
})

test('links keep their address, images keep their description', () => {
  assert.equal(plainText('详见[公司网站](https://example.com/a)了解'), '详见公司网站（https://example.com/a）了解')
  assert.equal(plainText('[https://example.com](https://example.com)'), 'https://example.com')
  assert.equal(plainText('![流程图](a.png)'), '流程图')
})

test('a code block is kept exactly, without its fences', () => {
  const md = '示例：\n\n```js\nconst a = **2**\n# not a heading\n```\n\n结束'
  assert.equal(plainText(md), '示例：\n\nconst a = **2**\n# not a heading\n\n结束')
})

test('blank lines are squeezed, windows line ends are read, and nothing in gives nothing out', () => {
  assert.equal(plainText('甲\r\n\r\n\r\n\r\n乙\r\n'), '甲\n\n乙')
  assert.equal(plainText(''), '')
  assert.equal(plainText(undefined), '')
})

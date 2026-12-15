const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { isReadOnlyCall, exploreTitle, exploreKind, exploreTarget, exploreNames } = loadTs('src/models/exploreModel.ts')

const call = (toolName, args, status = 'success') => ({
  role: 'assistant', type: 'tool_call', toolName, status, arguments: args === undefined ? undefined : JSON.stringify(args),
})

test('the tools a mate task reads with are read-only, whatever their name starts with', () => {
  // The shared rule matched on a name prefix, so code_view / code_glob / code_grep (the tools a task reads files
  // with) were never folded. Here the set is the real one.
  for (const name of ['code_view', 'code_glob', 'code_grep', 'read_xlsx', 'analyze_xlsx', 'inspect_pptx', 'search_documents',
    'read_document_neighbors', 'read_learned_neighbors', 'list_indexed_documents', 'list_workspace_dir', 'read_file',
    'read_session_history', 'browse_memory', 'fetch_spill_content', 'web_search', 'web_fetch']) {
    assert.equal(isReadOnlyCall(call(name, {})), true, name)
  }
})

test('anything that writes, runs, hands over or asks is never folded away', () => {
  // The line a person must be able to see at a glance: this one changed a file, ran something, sent something, or is
  // waiting for them. Folding it into "读取了 N 份资料" would hide it.
  for (const name of ['code_write', 'code_edit', 'code_multiedit', 'create_docx', 'create_xlsx', 'edit_xlsx', 'create_pptx',
    'deliver_file', 'send_file', 'ask_user', 'execute_bash', 'run_command', 'computer_use', 'run_workflow', 'schedule_task',
    'invoke_subagent', 'mw_send_message', 'some_unknown_tool']) {
    assert.equal(isReadOnlyCall(call(name, {})), false, name)
  }
})

test('a read that failed stays on its own line, and only tool calls fold', () => {
  assert.equal(isReadOnlyCall(call('code_view', { path: 'a.txt' }, 'error')), false)
  assert.equal(isReadOnlyCall(call('code_view', { path: 'a.txt' }, 'failed')), false)
  assert.equal(isReadOnlyCall({ role: 'assistant', type: 'text', content: 'hi' }), false)
  assert.equal(isReadOnlyCall({ role: 'assistant', type: 'approval', toolName: 'code_view' }), false)
})

test('a read still going counts as read-only: the group shows it running', () => {
  assert.equal(isReadOnlyCall(call('code_view', { path: 'a.txt' }, 'running')), true)
})

test('the tools sort into reading, searching and looking around', () => {
  assert.equal(exploreKind('code_view'), 'read')
  assert.equal(exploreKind('read_xlsx'), 'read')
  assert.equal(exploreKind('inspect_pptx'), 'read')
  assert.equal(exploreKind('code_grep'), 'search')
  assert.equal(exploreKind('search_documents'), 'search')
  assert.equal(exploreKind('web_search'), 'search')
  assert.equal(exploreKind('code_glob'), 'list')
  assert.equal(exploreKind('list_workspace_dir'), 'list')
  assert.equal(exploreKind('browse_memory'), 'other')
})

test('the group title says what was looked at, in plain words', () => {
  const reads = [call('code_view', { path: 'a.txt' }), call('read_xlsx', { path: 'b.xlsx' })]
  assert.equal(exploreTitle(reads), '读取了 2 份资料（a.txt、b.xlsx）')
  // Searching is not reading: "读取了 3 份资料" for a grep would say something that did not happen.
  assert.equal(exploreTitle([call('code_grep', { pattern: 'x' }), call('search_documents', { query: 'y' })]), '搜索了 2 次')
  assert.equal(exploreTitle([call('code_glob', { pattern: '*.md' }), call('list_workspace_dir', { path: '.' })]), '查看了 2 处文件夹')
})

test('a mixed group gives each kind its own count, reading first', () => {
  const mixed = [call('code_glob', {}), call('code_view', { path: 'a' }), call('code_view', { path: 'b' }), call('code_grep', {})]
  assert.equal(exploreTitle(mixed), '读取了 2 份资料（a、b），搜索了 1 次，查看了 1 处文件夹')
})

test('a group with a call still going says so', () => {
  const running = [call('code_view', { path: 'a' }), call('code_view', { path: 'b' }, 'running')]
  assert.equal(exploreTitle(running), '正在读取 2 份资料')
})

test('calls that are neither reading nor searching nor listing are counted as looking things up', () => {
  assert.equal(exploreTitle([call('browse_memory', {}), call('tool_search', {})]), '查询了 2 项信息')
})

test('what a call looked at is read from its arguments, as a file name rather than a full path', () => {
  assert.equal(exploreTarget(call('code_view', { path: 'C:\\Users\\me\\Documents\\季度报告.docx' })), '季度报告.docx')
  assert.equal(exploreTarget(call('read_xlsx', { file_path: 'data/销售明细.xlsx' })), '销售明细.xlsx')
  assert.equal(exploreTarget(call('code_grep', { pattern: '营收增长' })), '营收增长')
  assert.equal(exploreTarget(call('search_documents', { query: '合同条款' })), '合同条款')
  assert.equal(exploreTarget(call('code_glob', { pattern: '*.md' })), '*.md')
})

test('a call with nothing worth naming gives nothing, never a guess', () => {
  assert.equal(exploreTarget(call('browse_memory', {})), '')
  assert.equal(exploreTarget(call('code_view', undefined)), '')
  assert.equal(exploreTarget({ role: 'assistant', type: 'tool_call', toolName: 'code_view', arguments: '{not json' }), '')
  assert.equal(exploreTarget(call('code_view', { path: 42 })), '')
})

test('a long search term is cut, not allowed to push the line off the screen', () => {
  const long = '甲'.repeat(80)
  const got = exploreTarget(call('search_documents', { query: long }))
  assert.equal(got.length, 40)
  assert.ok(got.endsWith('…'))
})

test('the names of what was read are listed once each, in the order they were read', () => {
  const items = [
    call('code_view', { path: 'a/报告.docx' }),
    call('read_xlsx', { path: 'b/表.xlsx' }),
    call('code_view', { path: 'a/报告.docx' }),
    call('code_grep', { pattern: '营收' }),
  ]
  // Searches are not "things read": only reads name a file in the list, and the same file twice is one file.
  assert.deepEqual(exploreNames(items), ['报告.docx', '表.xlsx'])
})

test('a group that read one file says which, since that is all there is to say', () => {
  assert.equal(exploreTitle([call('code_view', { path: 'a/报告.docx' }), call('code_grep', { pattern: 'x' })]), '读取了 1 份资料（报告.docx），搜索了 1 次')
})

test('a group that read several lists the first few and counts the rest', () => {
  const four = ['a.txt', 'b.txt', 'c.txt', 'd.txt'].map(p => call('code_view', { path: p }))
  assert.equal(exploreTitle(four), '读取了 4 份资料（a.txt、b.txt 等）')
  const two = ['a.txt', 'b.txt'].map(p => call('code_view', { path: p }))
  assert.equal(exploreTitle(two), '读取了 2 份资料（a.txt、b.txt）')
})

const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const {
  normalizeWorkspaceEntries,
  visibleEntries,
  breadcrumbsOf,
  toWorkspacePreviewRecord,
} = loadTs('src/models/filesModel.ts')

test('normalizeWorkspaceEntries sorts directories first and resolves paths cleanly', () => {
  const entries = normalizeWorkspaceEntries([
    null,
    { name: '' },
    { name: '周报.docx', path: 'docs/周报.docx', is_dir: false, size: 2048 },
    { name: '.git', path: 'docs/.git', is_dir: true, size: 0 },
    { name: 'node_modules', path: 'docs/node_modules', is_dir: true, size: 0 },
    { name: '附件', path: 'docs/附件', is_dir: true, size: 0 },
  ], 'docs', 'D:\\Work')

  assert.equal(entries.length, 4)
  assert.equal(entries[0].isDir, true)
  assert.equal(entries[entries.length - 1].name, '周报.docx')
  assert.equal(entries[entries.length - 1].path, 'D:\\Work\\docs\\周报.docx')
  assert.equal(entries[entries.length - 1].relPath, 'docs/周报.docx')

  // Hidden folders (.git, node_modules) are tucked away unless showHidden=true.
  assert.deepEqual(visibleEntries(entries, '', false).map(e => e.name), ['附件', '周报.docx'])
  assert.equal(visibleEntries(entries, '', true).length, 4)
  assert.deepEqual(visibleEntries(entries, '周报', false).map(e => e.name), ['周报.docx'])
})

test('breadcrumbsOf and toWorkspacePreviewRecord produce valid navigation and preview records', () => {
  assert.deepEqual(breadcrumbsOf(''), [{ label: '根目录', relPath: '' }])
  assert.deepEqual(breadcrumbsOf('2026/Q4/周报'), [
    { label: '根目录', relPath: '' },
    { label: '2026', relPath: '2026' },
    { label: 'Q4', relPath: '2026/Q4' },
    { label: '周报', relPath: '2026/Q4/周报' },
  ])

  const rec = toWorkspacePreviewRecord({
    name: '预算.xlsx',
    path: 'D:\\Work\\预算.xlsx',
    relPath: '预算.xlsx',
    isDir: false,
    size: 1024,
    hidden: false,
  })
  assert.equal(rec.url, 'workspace:预算.xlsx')
  assert.equal(rec.status, 'unchanged')
  assert.equal(rec.path, 'D:\\Work\\预算.xlsx')
})

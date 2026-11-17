const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { collectArtifacts, mergeArtifacts, fileKind } = loadTs('src/models/artifactsModel.ts')

const rec = (over = {}) => ({
  id: 'a', path: 'C:/w/a.docx', name: 'a.docx', title: '', size: 1, sha256: 'x', version: 1, status: 'new',
  snapshot: '', url: '/attachments/a', at: '2026-11-17T08:00:00Z', attached: true, note: '', ...over,
})
// A parser that reads our fake JSON the way the shared parseArtifact would.
const parse = (content) => {
  try {
    const raw = JSON.parse(content)
    return raw && raw.success !== false && raw.id ? raw : null
  } catch {
    return null
  }
}
const delivered = (r, extra = {}) => ({ role: 'assistant', type: 'tool_call', toolName: 'deliver_file', status: 'success', content: JSON.stringify({ success: true, ...r }), ...extra })

test('collects delivered files, newest first', () => {
  const list = collectArtifacts([
    delivered(rec({ id: 'a', name: 'a.docx' })),
    { role: 'assistant', type: 'text', content: 'ok' },
    delivered(rec({ id: 'b', name: 'b.xlsx' })),
  ], parse)
  assert.deepEqual(list.map(r => r.id), ['b', 'a'])
})

test('a file delivered twice appears once, with its latest record, at the newest position', () => {
  const list = collectArtifacts([
    delivered(rec({ id: 'a', version: 1 })),
    delivered(rec({ id: 'b' })),
    delivered(rec({ id: 'a', version: 2, status: 'new_version' })),
  ], parse)
  assert.deepEqual(list.map(r => [r.id, r.version]), [['a', 2], ['b', 1]])
})

test('failed deliveries, other tools and unparseable results are skipped', () => {
  const list = collectArtifacts([
    delivered(rec({ id: 'a' }), { status: 'error' }),
    { role: 'assistant', type: 'tool_call', toolName: 'read_file', status: 'success', content: JSON.stringify(rec({ id: 'x' })) },
    { role: 'assistant', type: 'tool_call', toolName: 'deliver_file', status: 'success', content: 'not json' },
    { role: 'assistant', type: 'tool_call', toolName: 'deliver_file', status: 'success' },
    delivered(rec({ id: 'ok' })),
  ], parse)
  assert.deepEqual(list.map(r => r.id), ['ok'])
})

test('the live record wins on state, the transcript fills the gaps, newest first by time', () => {
  const fromChat = [rec({ id: 'new', at: '2026-11-17T10:00:00Z', name: 'new.docx' }), rec({ id: 'old', at: '2026-11-17T08:00:00Z', name: 'old.docx' })]
  const live = [rec({ id: 'old', at: '2026-11-17T08:00:00Z', name: 'old.docx', status: 'removed' })]
  const merged = mergeArtifacts(live, fromChat)
  assert.deepEqual(merged.map(r => [r.id, r.status]), [['new', 'new'], ['old', 'removed']])
})

test('files only the live list knows about are kept; a live-only list works alone', () => {
  const merged = mergeArtifacts([rec({ id: 'only', at: '2026-11-17T09:00:00Z' })], [])
  assert.deepEqual(merged.map(r => r.id), ['only'])
  assert.deepEqual(mergeArtifacts([], []), [])
})

test('records without a usable time keep their gathered order', () => {
  const merged = mergeArtifacts([], [rec({ id: 'p', at: '' }), rec({ id: 'q', at: 'junk' })])
  assert.deepEqual(merged.map(r => r.id), ['p', 'q'])
})

test('fileKind groups by extension and tags the icon', () => {
  assert.deepEqual(fileKind('周报.docx'), { kind: 'doc', label: 'DOCX' })
  assert.deepEqual(fileKind('对账.XLSX'), { kind: 'sheet', label: 'XLSX' })
  assert.deepEqual(fileKind('data.csv'), { kind: 'sheet', label: 'CSV' })
  assert.deepEqual(fileKind('deck.pptx'), { kind: 'slide', label: 'PPTX' })
  assert.deepEqual(fileKind('a.pdf'), { kind: 'pdf', label: 'PDF' })
  assert.deepEqual(fileKind('notes.md'), { kind: 'text', label: 'MD' })
  assert.deepEqual(fileKind('p.jpeg'), { kind: 'image', label: 'JPEG' })
  assert.deepEqual(fileKind('archive.tar.gz'), { kind: 'other', label: 'GZ' })
  assert.deepEqual(fileKind('Makefile'), { kind: 'other', label: 'FILE' })
  assert.deepEqual(fileKind('.gitignore'), { kind: 'other', label: 'FILE' })
  assert.deepEqual(fileKind('trailing.'), { kind: 'other', label: 'FILE' })
  assert.deepEqual(fileKind('long.extension'), { kind: 'other', label: 'EXTE' })
})

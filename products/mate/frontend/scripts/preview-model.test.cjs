const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const {
  extOf, previewKind, mimeOf, tooLarge, decodeText, prettyJson, csvDelimiter, parseCsv, previewBounds, previewWidth, fitZoom,
} = loadTs('src/models/previewModel.ts')

test('the extension is what follows the last dot of the file name, in lower case', () => {
  assert.equal(extOf('会议纪要.DOCX'), 'docx')
  assert.equal(extOf('a.b.c.txt'), 'txt')
  assert.equal(extOf('reports/2026/summary.xlsx'), 'xlsx')
  assert.equal(extOf('C:\\work\\notes.md'), 'md')
  assert.equal(extOf('Makefile'), '')
  assert.equal(extOf('.gitignore'), '')
  assert.equal(extOf('trailing.'), '')
  // a dot in a folder name is not an extension
  assert.equal(extOf('v1.2/readme'), '')
})

test('every kind of file the panel opens is told apart by its extension; the rest are not previewed', () => {
  const want = {
    'a.md': 'markdown', 'a.txt': 'text', 'a.json': 'text', 'a.py': 'text', 'a.csv': 'csv', 'a.tsv': 'csv', 'a.html': 'html',
    'a.htm': 'html', 'a.png': 'image', 'a.JPG': 'image', 'a.svg': 'image', 'a.pdf': 'pdf', 'a.docx': 'docx', 'a.xlsx': 'xlsx',
    'a.xlsm': 'xlsx', 'a.pptx': 'pptx', 'a.mp3': 'audio', 'a.mp4': 'video',
    // old binary Office formats and archives cannot be drawn here
    'a.doc': 'none', 'a.xls': 'none', 'a.ppt': 'none', 'a.zip': 'none', 'a': 'none', 'a.exe': 'none',
  }
  for (const [name, kind] of Object.entries(want)) assert.equal(previewKind(name), kind, name)
})

test('a viewer gets the media type of the file, whatever type the server sent it with', () => {
  assert.equal(mimeOf('报告.PDF'), 'application/pdf')
  assert.equal(mimeOf('a.jpg'), 'image/jpeg')
  assert.equal(mimeOf('a.svg'), 'image/svg+xml')
  assert.equal(mimeOf('a.mp4'), 'video/mp4')
  assert.equal(mimeOf('a.bin'), 'application/octet-stream')
})

test('a file past the limit of its kind is offered for download instead', () => {
  const MB = 1024 * 1024
  assert.equal(tooLarge('text', 1 * MB), false)
  assert.equal(tooLarge('text', 3 * MB), true)
  assert.equal(tooLarge('xlsx', 20 * MB), false)
  assert.equal(tooLarge('xlsx', 30 * MB), true)
  assert.equal(tooLarge('docx', 0), false)
})

test('text is read as UTF-8, with or without a BOM, UTF-16 with a BOM, or the Chinese ANSI code page', () => {
  const enc = new TextEncoder()
  assert.equal(decodeText(enc.encode('会议纪要 ok')), '会议纪要 ok')
  assert.equal(decodeText(new Uint8Array([0xef, 0xbb, 0xbf, ...enc.encode('带BOM')])), '带BOM')
  assert.equal(decodeText(new Uint8Array([0xff, 0xfe, 0x60, 0x4f, 0x7d, 0x59])), '你好') // UTF-16LE
  assert.equal(decodeText(new Uint8Array([0xc4, 0xe3, 0xba, 0xc3])), '你好') // GBK
})

test('a .json file is laid out with indentation when it parses and left alone when it does not', () => {
  assert.equal(prettyJson('a.json', '{"a":1,"b":[1,2]}'), '{\n  "a": 1,\n  "b": [\n    1,\n    2\n  ]\n}')
  assert.equal(prettyJson('a.json', '{oops'), '{oops')
  assert.equal(prettyJson('a.txt', '{"a":1}'), '{"a":1}')
})

test('delimited text: the separator is found, quotes and line breaks inside quotes are kept, and long files are cut', () => {
  assert.equal(csvDelimiter('a.csv', 'a,b,c\n1,2,3'), ',')
  assert.equal(csvDelimiter('a.csv', 'a;b;c\n1;2;3'), ';')
  assert.equal(csvDelimiter('a.txt', 'a\tb\tc'), '\t')
  assert.equal(csvDelimiter('a.tsv', 'a b'), '\t')
  assert.equal(csvDelimiter('a.csv', 'single'), ',')

  assert.deepEqual(parseCsv('a,b\r\n1,2\r\n').rows, [['a', 'b'], ['1', '2']])
  assert.deepEqual(parseCsv('\ufeffname,note\n"张, 三","说""好"""\n"两\n行",x').rows, [['name', 'note'], ['张, 三', '说"好"'], ['两\n行', 'x']])
  assert.deepEqual(parseCsv('a,,c\n').rows, [['a', '', 'c']])
  assert.deepEqual(parseCsv('').rows, [])
  const long = Array.from({ length: 10 }, (_, i) => `r${i},x`).join('\n')
  const cut = parseCsv(long, ',', 4)
  assert.equal(cut.rows.length, 4)
  assert.equal(cut.truncated, true)
  assert.equal(parseCsv(long, ',', 50).truncated, false)
})

test('the preview column has a usual width, can be dragged within bounds and widens to leave the conversation room', () => {
  // 1440 px window, sidebar open (264 px): the conversation keeps at least 360 px when the preview is as wide as it goes
  const b = previewBounds(1440, 264)
  assert.equal(b.min, 400)
  assert.equal(b.max, 1440 - 264 - 360)
  assert.ok(b.normal >= b.min && b.normal <= b.max)
  assert.equal(previewWidth(0, false, 1440, 264), b.normal)
  assert.equal(previewWidth(NaN, false, 1440, 264), b.normal)
  assert.equal(previewWidth(100, false, 1440, 264), b.min) // dragged too narrow
  assert.equal(previewWidth(5000, false, 1440, 264), b.max) // dragged too wide
  assert.equal(previewWidth(520, false, 1440, 264), 520)
  assert.equal(previewWidth(520, true, 1440, 264), b.max) // expanded wins over a dragged width
  // a small window never gets a column narrower than the minimum, and a huge one is capped
  assert.equal(previewBounds(900, 0).max, 540)
  assert.equal(previewBounds(700, 264).max, 400)
  assert.equal(previewBounds(3840, 0).max, 1000)
})

test('a page is shrunk to fit and never magnified', () => {
  assert.equal(fitZoom(800, 400), 0.5)
  assert.equal(fitZoom(800, 1600), 1)
  assert.equal(fitZoom(800, 10), 0.2)
  assert.equal(fitZoom(0, 400), 1)
  assert.equal(fitZoom(800, 0), 1)
})

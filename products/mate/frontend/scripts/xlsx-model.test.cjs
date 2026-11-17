const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { formatNumber, formatCodeOf } = loadTs('src/models/numFmtModel.ts')
const { workbookSheets, workbookContext, parseSheet, colIndex, colName } = loadTs('src/models/xlsxModel.ts')

test('numbers: decimals, thousands, percent, currency, padding and scaling', () => {
  const f = formatNumber
  assert.equal(f(1234.5, '#,##0.00'), '1,234.50')
  assert.equal(f(1234567, '#,##0'), '1,234,567')
  assert.equal(f(999.999, '0.00'), '1000.00')
  assert.equal(f(0.1234, '0.00%'), '12.34%')
  assert.equal(f(0.5, '0%'), '50%')
  assert.equal(f(-5, '0.00'), '-5.00')
  assert.equal(f(-1234, '#,##0;(#,##0)'), '(1,234)')
  assert.equal(f(-1234, '#,##0.00;[Red]-#,##0.00'), '-1,234.00')
  assert.equal(f(0, '#,##0;-#,##0;"-"'), '-')
  assert.equal(f(1234.5, '¥#,##0.00'), '¥1,234.50')
  assert.equal(f(1234.5, '[$¥-804]#,##0.00'), '¥1,234.50')
  assert.equal(f(1234.5, '"$"#,##0.0'), '$1,234.5')
  assert.equal(f(88, '0"元"'), '88元')
  assert.equal(f(12345, '0.0,"K"'), '12.3K')
  assert.equal(f(7, '000'), '007')
  assert.equal(f(0.5, '.00'), '.50')
  assert.equal(f(3.14159, '0.0#'), '3.14')
  assert.equal(f(3, '0.0#'), '3.0')
  assert.equal(f(13912345678, '000-0000-0000'), '139-1234-5678')
  assert.equal(f(1234.5678, '0.00E+00'), '1.23E+03')
})

test('General shows up to ten digits and goes scientific for the very large and small', () => {
  assert.equal(formatNumber(100, 'General'), '100')
  assert.equal(formatNumber(0.1 + 0.2, 'General'), '0.3')
  assert.equal(formatNumber(1 / 3, 'General'), '0.3333333333')
  assert.equal(formatNumber(1234567890123, 'General'), '1.23457E+12')
  assert.equal(formatNumber(2e-10, 'General'), '2E-10')
  assert.equal(formatNumber(5, ''), '5')
  assert.equal(formatNumber(5, '@'), '5')
})

test('dates and times: serial numbers, Chinese and English patterns, 12-hour clocks and elapsed time', () => {
  const f = formatNumber
  assert.equal(f(45000, 'yyyy-mm-dd'), '2023-03-15')
  assert.equal(f(45000.75, 'yyyy-mm-dd hh:mm:ss'), '2023-03-15 18:00:00')
  assert.equal(f(45000, 'yyyy"年"m"月"d"日"'), '2023年3月15日')
  assert.equal(f(45000, 'mmm d, yyyy'), 'Mar 15, 2023')
  assert.equal(f(45000, 'dddd'), 'Wednesday')
  assert.equal(f(45000, 'aaa'), '周三')
  assert.equal(f(0.5, 'h:mm AM/PM'), '12:00 PM')
  assert.equal(f(0.75, 'h:mm'), '18:00')
  assert.equal(f(0.75, 'mm:ss'), '00:00')
  assert.equal(f(1.5, '[h]:mm'), '36:00')
  assert.equal(f(1, 'yyyy-mm-dd'), '1900-01-01')
  assert.equal(f(61, 'yyyy-mm-dd'), '1900-03-01')
  assert.equal(f(1, 'yyyy-mm-dd', true), '1904-01-02')
  // "m" is a month next to a day or year and a minute next to an hour or second
  assert.equal(f(45000.5 + 30 / 1440, 'm/d h:mm'), '3/15 12:30')
})

test('built-in format numbers resolve to a code, and a code the file defines wins', () => {
  assert.equal(formatCodeOf(2, {}), '0.00')
  assert.equal(formatCodeOf(10, {}), '0.00%')
  assert.equal(formatCodeOf(14, {}), 'yyyy/m/d')
  assert.equal(formatCodeOf(31, {}), 'yyyy"年"m"月"d"日"')
  assert.equal(formatCodeOf(164, { 164: '0.0' }), '0.0')
  assert.equal(formatCodeOf(999, {}), 'General')
  assert.equal(formatCodeOf(2, { 2: 'custom' }), 'custom')
})

test('column letters and numbers convert both ways', () => {
  assert.equal(colIndex('A'), 0)
  assert.equal(colIndex('Z'), 25)
  assert.equal(colIndex('AA'), 26)
  assert.equal(colIndex('b'), 1)
  assert.equal(colName(0), 'A')
  assert.equal(colName(25), 'Z')
  assert.equal(colName(26), 'AA')
  assert.equal(colName(701), 'ZZ')
  assert.equal(colName(702), 'AAA')
})

const workbook = '<workbook xmlns:r="x"><workbookPr date1904="0"/><sheets>'
  + '<sheet name="销售" sheetId="1" r:id="rId1"/><sheet name="隐藏 &amp; 备份" sheetId="2" state="hidden" r:id="rId2"/>'
  + '<sheet name="孤儿" sheetId="3" r:id="rId9"/></sheets></workbook>'
const rels = '<Relationships><Relationship Id="rId1" Type="x/worksheet" Target="worksheets/sheet1.xml"/>'
  + '<Relationship Id="rId2" Type="x/worksheet" Target="/xl/worksheets/sheet2.xml"/></Relationships>'
const shared = '<sst><si><t>产品</t></si><si><t>金额</t></si><si><r><t>A</t></r><r><t xml:space="preserve"> &amp; B</t></r></si>'
  + '<si><t>名</t><rPh sb="0" eb="1"><t>ming</t></rPh></si></sst>'
const styles = '<styleSheet>'
  + '<numFmts count="1"><numFmt numFmtId="164" formatCode="&quot;¥&quot;#,##0.00"/></numFmts>'
  + '<fonts count="3"><font><sz val="11"/><color theme="1"/></font><font><b/><color rgb="FFFFFFFF"/></font><font><i val="0"/><b val="0"/><color rgb="FFC00000"/></font></fonts>'
  + '<fills count="3"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill>'
  + '<fill><patternFill patternType="solid"><fgColor rgb="FF4472C4"/><bgColor indexed="64"/></patternFill></fill></fills>'
  + '<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0"/></cellStyleXfs>'
  + '<cellXfs count="5"><xf numFmtId="0" fontId="0" fillId="0"/>'
  + '<xf numFmtId="0" fontId="1" fillId="2"><alignment horizontal="center" wrapText="1"/></xf>'
  + '<xf numFmtId="164" fontId="0" fillId="0"/><xf numFmtId="10" fontId="2" fillId="0"/><xf numFmtId="14" fontId="0" fillId="0"/></cellXfs>'
  + '</styleSheet>'
const sheet1 = '<worksheet><sheetViews><sheetView><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews>'
  + '<cols><col min="1" max="1" width="12" customWidth="1"/><col min="2" max="3" width="10" customWidth="1"/><col min="4" max="4" width="9" hidden="1"/></cols>'
  + '<sheetData>'
  + '<row r="1" ht="30" customHeight="1"><c r="A1" s="1" t="s"><v>0</v></c><c r="B1" s="1" t="s"><v>1</v></c><c r="C1" s="1"/></row>'
  + '<row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2" s="2"><v>1234.5</v></c><c r="C2" s="3"><v>0.256</v></c><c r="D2" s="4"><v>45000</v></c></row>'
  + '<row r="3"><c r="A3" t="inlineStr"><is><t>合计</t></is></c><c r="B3" s="2"><f>SUM(B2:B2)</f><v>1234.5</v></c><c r="C3"><f>B3*2</f></c></row>'
  + '<row r="4" hidden="1"><c r="A4" t="b"><v>1</v></c><c r="B4" t="e"><v>#DIV/0!</v></c><c r="C4" t="str"><f>"x"</f><v>结果</v></c></row>'
  + '<row r="6"><c r="A6" t="s"><v>3</v></c></row>'
  + '</sheetData><mergeCells count="1"><mergeCell ref="A1:C1"/></mergeCells></worksheet>'

test('the worksheets come in order with their zip paths, hidden ones marked, and sheets without a part dropped', () => {
  const { sheets, date1904 } = workbookSheets(workbook, rels)
  assert.equal(date1904, false)
  assert.deepEqual(sheets, [
    { name: '销售', path: 'xl/worksheets/sheet1.xml', hidden: false },
    { name: '隐藏 & 备份', path: 'xl/worksheets/sheet2.xml', hidden: true },
  ])
  assert.equal(workbookSheets('<workbookPr date1904="1"/>', '').date1904, true)
})

test('a sheet keeps its text, number formats, styling, widths, merges and frozen header', () => {
  const ctx = workbookContext({ workbook, rels, shared, styles })
  const s = parseSheet(sheet1, ctx, '销售')
  assert.equal(s.name, '销售')
  // header: shared string, bold white on blue, centred and wrapped
  assert.deepEqual(s.rows[0][0], { t: '产品', b: true, c: '#ffffff', bg: '#4472c4', al: 'center', wrap: true })
  assert.equal(s.rows[0][1].t, '金额')
  assert.equal(s.rows[0][2].t, '') // an empty cell keeps its fill
  assert.equal(s.rows[0][2].bg, '#4472c4')
  // rich text runs join; phonetic guides are dropped
  assert.equal(s.rows[1][0].t, 'A & B')
  assert.equal(ctx.shared[3], '名')
  // formats: currency, percent in a coloured font (a false bold/italic flag means off), date
  assert.equal(s.rows[1][1].t, '¥1,234.50')
  assert.equal(s.rows[1][1].al, 'right')
  assert.equal(s.rows[1][2].t, '25.60%')
  assert.equal(s.rows[1][2].c, '#c00000')
  assert.equal(s.rows[1][2].b, undefined)
  assert.equal(s.rows[1][2].i, undefined)
  assert.equal(s.rows[1][3].t, '2023/3/15') // built-in format 14, a date
  // formulas: the stored result wins; with none, the formula itself shows
  assert.equal(s.rows[2][0].t, '合计')
  assert.equal(s.rows[2][1].t, '¥1,234.50')
  assert.deepEqual(s.rows[2][2], { t: '=B3*2', f: true })
  // booleans, errors and formula strings
  assert.deepEqual(s.rows[3][0], { t: 'TRUE', al: 'center' })
  assert.deepEqual(s.rows[3][1], { t: '#DIV/0!', err: true, al: 'center' })
  assert.equal(s.rows[3][2].t, '结果')
  // sizes: widths in px (a hidden column is 0), a custom row height (30 pt = 40 px), a hidden row
  assert.deepEqual(s.cols, [84, 70, 70, 0])
  assert.equal(s.heights[0], 40)
  assert.equal(s.heights[3], 0)
  // a gap in the row numbers is an empty row; the last row has the fifth shared string's neighbour
  assert.deepEqual(s.rows[4], [])
  assert.equal(s.rows[5][0].t, '名')
  assert.equal(s.rowCount, 6)
  assert.equal(s.colCount, 4)
  assert.deepEqual(s.merges, [{ r: 0, c: 0, rows: 1, cols: 3 }])
  assert.equal(s.frozenRows, 1)
  assert.equal(s.frozenCols, 0)
  assert.equal(s.truncated, false)
})

test('rows and columns past the limits are left out and flagged', () => {
  const ctx = workbookContext({ workbook, rels })
  const rows = Array.from({ length: 5 }, (_, i) => `<row r="${i + 1}"><c r="A${i + 1}"><v>${i}</v></c><c r="C${i + 1}"><v>9</v></c></row>`).join('')
  const xml = `<worksheet><sheetData>${rows}</sheetData></worksheet>`
  const cut = parseSheet(xml, ctx, 'x', { rows: 3, cols: 2 })
  assert.equal(cut.rowCount, 3)
  assert.equal(cut.colCount, 1)
  assert.equal(cut.truncated, true)
  assert.equal(cut.rows[2][0].t, '2')
  const whole = parseSheet(xml, ctx, 'x')
  assert.equal(whole.truncated, false)
  assert.equal(whole.rowCount, 5)
  assert.equal(whole.colCount, 3)
})

test('cells without references fall in order, and a workbook without styles or shared strings still reads', () => {
  const ctx = workbookContext({ workbook, rels })
  const xml = '<worksheet><sheetData><row><c t="inlineStr"><is><t>a</t></is></c><c><v>2</v></c></row><row><c><v>3.5</v></c></row></sheetData></worksheet>'
  const s = parseSheet(xml, ctx, 'x')
  assert.equal(s.rows[0][0].t, 'a')
  assert.equal(s.rows[0][1].t, '2')
  assert.equal(s.rows[1][0].t, '3.5')
  assert.equal(s.rowCount, 2)
  assert.deepEqual(parseSheet('<worksheet/>', ctx, 'empty').rows, [])
})

test('theme colours (with a tint) and indexed colours are resolved; the theme file overrides the Office defaults', () => {
  const sheetXml = '<worksheet><sheetData><row><c r="A1" s="1"><v>1</v></c><c r="B1" s="2"><v>2</v></c></row></sheetData></worksheet>'
  const stylesXml = '<styleSheet><fonts><font/></fonts>'
    + '<fills><fill><patternFill patternType="none"/></fill>'
    + '<fill><patternFill patternType="solid"><fgColor theme="4" tint="0.7999816888943144"/></patternFill></fill>'
    + '<fill><patternFill patternType="solid"><fgColor indexed="10"/></patternFill></fill></fills>'
    + '<cellXfs><xf numFmtId="0" fontId="0" fillId="0"/><xf numFmtId="0" fontId="0" fillId="1"/><xf numFmtId="0" fontId="0" fillId="2"/></cellXfs></styleSheet>'
  const light = parseSheet(sheetXml, workbookContext({ workbook, rels, styles: stylesXml }), 'x')
  // Office's "Accent 1, lighter 80%" is #d9e2f3; the lightness maths here lands within a step of it
  const tinted = light.rows[0][0].bg.slice(1).match(/../g).map(h => parseInt(h, 16))
  assert.ok([0xd9, 0xe2, 0xf3].every((v, i) => Math.abs(tinted[i] - v) <= 2), light.rows[0][0].bg)
  assert.equal(light.rows[0][1].bg, '#ff0000')
  const theme = '<a:theme><a:clrScheme name="x"><a:dk1><a:sysClr val="windowText" lastClr="000000"/></a:dk1><a:lt1><a:sysClr val="window" lastClr="FFFFFF"/></a:lt1>'
    + '<a:dk2><a:srgbClr val="0E2841"/></a:dk2><a:lt2><a:srgbClr val="E8E8E8"/></a:lt2><a:accent1><a:srgbClr val="156082"/></a:accent1>'
    + '<a:accent2><a:srgbClr val="E97132"/></a:accent2><a:accent3><a:srgbClr val="196B24"/></a:accent3><a:accent4><a:srgbClr val="0F9ED5"/></a:accent4>'
    + '<a:accent5><a:srgbClr val="A02B93"/></a:accent5><a:accent6><a:srgbClr val="4EA72E"/></a:accent6><a:hlink><a:srgbClr val="467886"/></a:hlink>'
    + '<a:folHlink><a:srgbClr val="96607D"/></a:folHlink></a:clrScheme></a:theme>'
  const plain = '<styleSheet><fonts><font/></fonts><fills><fill/><fill><patternFill patternType="solid"><fgColor theme="4"/></patternFill></fill></fills>'
    + '<cellXfs><xf fontId="0" fillId="0"/><xf fontId="0" fillId="1"/></cellXfs></styleSheet>'
  const own = parseSheet(sheetXml, workbookContext({ workbook, rels, styles: plain, theme }), 'x')
  assert.equal(own.rows[0][0].bg, '#156082')
})

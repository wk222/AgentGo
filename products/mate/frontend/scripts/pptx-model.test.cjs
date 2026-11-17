const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { blankChartTitle, isChartPart } = loadTs('src/models/pptxModel.ts')

const NS = 'xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"'
const AXIS_TITLE = '<c:valAx><c:title><c:tx><c:rich><a:p><a:r><a:t>万元</a:t></a:r></a:p></c:rich></c:tx></c:title></c:valAx>'

test('chart parts are told apart from the other parts of a deck', () => {
  assert.equal(isChartPart('ppt/charts/chart1.xml'), true)
  assert.equal(isChartPart('ppt/charts/chart12.xml'), true)
  assert.equal(isChartPart('ppt/charts/_rels/chart1.xml.rels'), false)
  assert.equal(isChartPart('ppt/slides/slide1.xml'), false)
  assert.equal(isChartPart('xl/charts/chart1.xml'), false)
})

test('a chart with no title of its own gets a blank one, as the first child of c:chart', () => {
  const xml = `<c:chartSpace ${NS}><c:date1904 val="0"/><c:chart><c:autoTitleDeleted val="1"/><c:plotArea>${AXIS_TITLE}</c:plotArea></c:chart></c:chartSpace>`
  const out = blankChartTitle(xml)
  assert.notEqual(out, xml)
  assert.ok(out.includes('<c:chart><c:title><c:tx><c:rich><a:bodyPr/><a:p><a:r><a:t>\u200b</a:t>'), 'blank title opens the chart')
  assert.ok(out.indexOf('<c:title>') < out.indexOf('<c:autoTitleDeleted'), 'schema order: title before autoTitleDeleted')
  assert.ok(out.includes(AXIS_TITLE), 'the axis title is left alone')
})

test('a chart that has its own title is left exactly as it is (an axis title does not count as one)', () => {
  const own = `<c:chartSpace ${NS}><c:chart>\n  <c:title><c:tx><c:rich><a:p><a:r><a:t>销售额</a:t></a:r></a:p></c:rich></c:tx></c:title><c:plotArea/></c:chart></c:chartSpace>`
  assert.equal(blankChartTitle(own), own)
  const attrs = `<c:chartSpace ${NS}><c:chart xmlns:x="u"><c:title/><c:plotArea/></c:chart></c:chartSpace>`
  assert.equal(blankChartTitle(attrs), attrs)
})

test('XML that is not a chart is returned unchanged, and the repair is applied once', () => {
  const other = '<p:sld><p:cSld/></p:sld>'
  assert.equal(blankChartTitle(other), other)
  const xml = `<c:chartSpace ${NS}><c:chart><c:plotArea/></c:chart></c:chartSpace>`
  const once = blankChartTitle(xml)
  assert.equal(blankChartTitle(once), once)
  assert.equal(once.split('<c:title>').length - 1, 1)
})

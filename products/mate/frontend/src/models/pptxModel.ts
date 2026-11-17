// Small repairs to a deck's chart parts before the previewer reads them.

/** The title pptx-preview makes up for a chart that has none, so every such chart would be headed "图表标题". A title
 * made of one zero-width space is truthy to it and shows nothing. */
const BLANK_TITLE =
  '<c:title><c:tx><c:rich><a:bodyPr/><a:p><a:r><a:t>\u200b</a:t></a:r></a:p></c:rich></c:tx><c:overlay val="0"/></c:title>'

const CHART_OPEN = /<c:chart(\s[^>]*)?>/
/** The chart's own title is the first child of c:chart; a c:title further in belongs to an axis. */
const OWN_TITLE = /<c:chart(\s[^>]*)?>\s*<c:title[\s/>]/

export function isChartPart(path: string): boolean {
  return /^ppt\/charts\/chart\d+\.xml$/.test(path)
}

/** The chart part with a blank title when it has no title of its own; any other XML comes back unchanged. */
export function blankChartTitle(xml: string): string {
  if (!CHART_OPEN.test(xml) || OWN_TITLE.test(xml)) return xml
  return xml.replace(CHART_OPEN, open => open + BLANK_TITLE)
}

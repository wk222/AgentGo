// What a reply says once the markup around it is taken off: for pasting into a chat box or a text field, where
// "**要点**" and "| a | b |" would show up as they are. (Word and similar get the formatted version as HTML next to it.)
// Pure, so it is unit-tested.

// A table's divider row: pipes, dashes, colons and spaces only, with at least one pipe and one dash.
const TABLE_DIVIDER = /^\s*\|?[\s:-]*-[\s:-]*(\|[\s:-]*)+$/
const TABLE_ROW = /^\s*\|.*\|\s*$/

/** The words of one line without emphasis, code ticks, image syntax; a link keeps its address in brackets. */
function inline(s: string): string {
  return s
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\(\s*([^)\s]+)[^)]*\)/g, (_, text: string, url: string) => (text === url ? text : `${text}（${url}）`))
    .replace(/(\*\*|__)(?=\S)(.+?)(?<=\S)\1/g, '$2')
    .replace(/(^|[^\w*])\*(?=\S)(.+?)(?<=\S)\*(?!\w)/g, '$1$2')
    .replace(/(^|[^\w_])_(?=\S)(.+?)(?<=\S)_(?!\w)/g, '$1$2')
    .replace(/~~(?=\S)(.+?)(?<=\S)~~/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
}

/**
 * Markdown as plain text: headings and quotes lose their marks, bullets become "- ", rules vanish, and a table becomes
 * tab-separated rows, which is what Excel and Word turn back into cells when pasted.
 */
export function plainText(markdown: string): string {
  const out: string[] = []
  let fenced = false
  for (const raw of String(markdown ?? '').replace(/\r\n?/g, '\n').split('\n')) {
    if (/^\s*(```|~~~)/.test(raw)) {
      fenced = !fenced
      continue
    }
    // The inside of a code block is what it says, character for character.
    if (fenced) {
      out.push(raw)
      continue
    }
    if (TABLE_DIVIDER.test(raw)) continue
    if (TABLE_ROW.test(raw)) {
      out.push(raw.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map(cell => inline(cell.trim())).join('\t'))
      continue
    }
    if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(raw)) {
      out.push('')
      continue
    }
    out.push(inline(
      raw
        .replace(/^\s{0,3}#{1,6}\s+/, '')
        .replace(/^\s{0,3}>\s?/, '')
        .replace(/^(\s*)[*+]\s+/, '$1- '),
    ))
  }
  return out.join('\n').replace(/\n{3,}/g, '\n\n').trim()
}

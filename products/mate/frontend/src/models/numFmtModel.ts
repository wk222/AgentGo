// How a spreadsheet shows a number: "0.00%", "#,##0.00", "yyyy-mm-dd", "¥#,##0". Turns a stored value into the text a person
// sees in Excel. Pure (no runtime imports), so it is unit-tested. It covers the formats offices actually use; a format it
// cannot read falls back to the plain number instead of failing.

/** Formats an xlsx refers to by number without defining them (the Chinese-locale ones included). */
const BUILTIN: Record<number, string> = {
  0: 'General', 1: '0', 2: '0.00', 3: '#,##0', 4: '#,##0.00', 9: '0%', 10: '0.00%', 11: '0.00E+00', 12: '# ?/?', 13: '# ??/??',
  14: 'yyyy/m/d', 15: 'd-mmm-yy', 16: 'd-mmm', 17: 'mmm-yy', 18: 'h:mm AM/PM', 19: 'h:mm:ss AM/PM', 20: 'h:mm', 21: 'h:mm:ss',
  22: 'yyyy/m/d h:mm', 27: 'yyyy"年"m"月"', 28: 'm"月"d"日"', 29: 'm"月"d"日"', 30: 'm/d/yy', 31: 'yyyy"年"m"月"d"日"',
  32: 'h"时"mm"分"', 33: 'h"时"mm"分"ss"秒"', 34: 'h"时"mm"分"', 35: 'h"时"mm"分"ss"秒"', 36: 'yyyy"年"m"月"',
  37: '#,##0;(#,##0)', 38: '#,##0;[Red](#,##0)', 39: '#,##0.00;(#,##0.00)', 40: '#,##0.00;[Red](#,##0.00)',
  45: 'mm:ss', 46: '[h]:mm:ss', 47: 'mm:ss.0', 48: '##0.0E+0', 49: '@', 50: 'yyyy"年"m"月"', 51: 'm"月"d"日"',
  52: 'yyyy"年"m"月"', 53: 'm"月"d"日"', 54: 'm"月"d"日"', 55: 'h"时"mm"分"', 56: 'h"时"mm"分"ss"秒"', 57: 'yyyy"年"m"月"', 58: 'm"月"d"日"',
}

/** The format code of a style: one the file defines, else a built-in one, else General. */
export function formatCodeOf(id: number, defined: Record<number, string>): string {
  return defined[id] ?? BUILTIN[id] ?? 'General'
}

const pad = (n: number, width: number) => String(n).padStart(width, '0')

function scientific(v: number, decimals: number, expDigits: number): string {
  const [m, e] = v.toExponential(decimals).split('e')
  const exp = Number(e)
  return `${m}E${exp < 0 ? '-' : '+'}${pad(Math.abs(exp), expDigits)}`
}

/** What Excel's "General" shows: up to 10 significant digits, scientific for the very large and very small. */
export function general(v: number): string {
  if (!Number.isFinite(v)) return String(v)
  if (v === 0) return '0'
  const a = Math.abs(v)
  if (a >= 1e11 || a < 1e-9) return scientific(v, 5, 2).replace(/(\.\d*?)0+E/, '$1E').replace('.E', 'E')
  return String(parseFloat(v.toPrecision(10)))
}

/** Splits a format code at its unquoted semicolons: positive; negative; zero; text. */
function sections(code: string): string[] {
  const out: string[] = []
  let cur = ''
  let quoted = false
  let bracket = false
  for (let i = 0; i < code.length; i++) {
    const ch = code[i]
    if (ch === '\\') { cur += ch + (code[i + 1] ?? ''); i++; continue }
    if (ch === '"') quoted = !quoted
    else if (!quoted && ch === '[') bracket = true
    else if (!quoted && ch === ']') bracket = false
    if (ch === ';' && !quoted && !bracket) { out.push(cur); cur = '' } else cur += ch
  }
  out.push(cur)
  return out
}

type Part = { k: 'lit' | 'pat'; v: string }

/** One section as literal text and runs of number placeholders (0 # ? , . % E+). Colours, conditions and padding marks go. */
function parts(section: string): Part[] {
  const out: Part[] = []
  const add = (k: Part['k'], v: string) => {
    const last = out[out.length - 1]
    if (last && last.k === k) last.v += v
    else out.push({ k, v })
  }
  for (let i = 0; i < section.length; i++) {
    const ch = section[i]
    if (ch === '"') {
      const end = section.indexOf('"', i + 1)
      add('lit', section.slice(i + 1, end < 0 ? section.length : end))
      i = end < 0 ? section.length : end
    } else if (ch === '\\') {
      add('lit', section[i + 1] ?? '')
      i++
    } else if (ch === '_') {
      add('lit', ' ')
      i++
    } else if (ch === '*') {
      i++
    } else if (ch === '[') {
      const end = section.indexOf(']', i)
      const inner = section.slice(i + 1, end < 0 ? section.length : end)
      if (inner.startsWith('$')) add('lit', inner.slice(1).split('-')[0]) // [$¥-804]: a currency sign
      i = end < 0 ? section.length : end
    } else if ((ch === 'E' || ch === 'e') && /[+-]/.test(section[i + 1] ?? '')) {
      let j = i + 2
      while (section[j] === '0') j++
      add('pat', section.slice(i, j))
      i = j - 1
    } else if ('0#?.,%'.includes(ch)) {
      add('pat', ch)
    } else if (ch !== '@') {
      add('lit', ch)
    }
  }
  return out
}

/** Whether a section is a date or time format: it has y, m, d, h or s outside quotes, brackets and escapes. */
function isDateFormat(section: string): boolean {
  const bare = section
    .replace(/"[^"]*"/g, '') // quoted text
    .replace(/\[(?![hms]+\])[^\]]*\]/gi, '') // [Red], [$¥-804], [>100]; elapsed time ([h]) stays
    .replace(/\\./g, '') // escaped characters
    .replace(/[_*]./g, '') // padding marks
    .replace(/E[+-]/gi, '') // exponent
  return /[ymdhs]/i.test(bare) || /aaa/i.test(bare)
}

function groupThousands(digits: string): string {
  return digits.replace(/\B(?=(\d{3})+(?!\d))/g, ',')
}

/** The digits of one run of placeholders: percent, scaling commas, decimals, grouping and minimum digits applied. */
function digitsFor(abs: number, pat: string): string {
  const percents = (pat.match(/%/g) || []).length
  let v = abs * 100 ** percents
  const clean = pat.replace(/%/g, '')
  const sci = /E[+-]/i.exec(clean)
  if (sci) {
    const dec = (clean.slice(0, sci.index).split('.')[1] || '').replace(/[^0#?]/g, '').length
    return scientific(v, dec, Math.max(1, (clean.slice(sci.index + 2).match(/0/g) || []).length))
  }
  const scale = (clean.match(/,+$/) || [''])[0].length // 0.0,"K": each trailing comma divides by a thousand
  const [intPat = '', fracPat = ''] = (scale ? clean.slice(0, -scale) : clean).split('.')
  v /= 1000 ** scale
  const minDec = (fracPat.match(/0/g) || []).length
  const maxDec = fracPat.replace(/[^0#?]/g, '').length
  let text = v.toFixed(maxDec)
  if (maxDec > minDec) {
    // optional digits (#) lose their trailing zeros, but never below the zeros the format insists on
    const [i, f = ''] = text.split('.')
    let end = f.length
    while (end > minDec && f[end - 1] === '0') end--
    text = end > 0 ? `${i}.${f.slice(0, end)}` : i
  }
  const [rawInt, frac] = text.split('.')
  const minInt = (intPat.match(/0/g) || []).length
  let ip = minInt === 0 && rawInt === '0' ? '' : rawInt
  ip = ip.padStart(minInt, '0')
  if (intPat.includes(',')) ip = groupThousands(ip)
  return (frac !== undefined ? `${ip}.${frac}` : ip) + '%'.repeat(percents)
}

function formatDigits(abs: number, section: string, negative: boolean): string {
  const ps = parts(section)
  const runs = ps.filter(p => p.k === 'pat')
  const sign = negative ? '-' : ''
  if (runs.length === 0) return sign + ps.map(p => p.v).join('')
  // Several runs of plain placeholders (000-0000-0000): the digits fill them from the right.
  if (runs.length > 1 && runs.every(r => /^[0#?]+$/.test(r.v))) {
    let rest = String(Math.round(abs))
    const done = new Map<Part, string>()
    for (const r of [...runs].reverse()) {
      const take = rest.slice(-r.v.length)
      rest = rest.slice(0, rest.length - take.length)
      done.set(r, take.padStart((r.v.match(/0/g) || []).length, '0'))
    }
    done.set(runs[0], rest + (done.get(runs[0]) || ''))
    return sign + ps.map(p => done.get(p) ?? p.v).join('')
  }
  const first = ps.findIndex(p => p.k === 'pat')
  const body = digitsFor(abs, runs.map(r => r.v).join(''))
  return sign + ps.map((p, i) => (i === first ? body : p.k === 'pat' ? '' : p.v)).join('')
}

type DateTok =
  | { k: 'lit'; v: string }
  | { k: 'y' | 'm' | 'd' | 'h' | 's' | 'wd'; n: number; elapsed?: boolean }
  | { k: 'ap'; v: string }
  | { k: 'frac'; n: number }

const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December']
const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']
const CN_DAY = ['日', '一', '二', '三', '四', '五', '六']
const AMPM = /^(am\/pm|a\/p)/i

function dateTokens(section: string): DateTok[] {
  const out: DateTok[] = []
  for (let i = 0; i < section.length; i++) {
    const ch = section[i]
    const low = ch.toLowerCase()
    const rest = section.slice(i)
    if (ch === '"') {
      const end = section.indexOf('"', i + 1)
      out.push({ k: 'lit', v: section.slice(i + 1, end < 0 ? section.length : end) })
      i = end < 0 ? section.length : end
    } else if (ch === '\\') {
      out.push({ k: 'lit', v: section[i + 1] ?? '' })
      i++
    } else if (ch === '_') {
      out.push({ k: 'lit', v: ' ' })
      i++
    } else if (ch === '*') {
      i++
    } else if (ch === '[') {
      const end = section.indexOf(']', i)
      const inner = section.slice(i + 1, end < 0 ? section.length : end).toLowerCase()
      if (/^(h+|m+|s+)$/.test(inner)) out.push({ k: inner[0] as 'h' | 'm' | 's', n: inner.length, elapsed: true })
      i = end < 0 ? section.length : end
    } else if (AMPM.test(rest)) {
      const word = (AMPM.exec(rest) as RegExpExecArray)[0]
      out.push({ k: 'ap', v: word })
      i += word.length - 1
    } else if ('ymdhs'.includes(low) || low === 'e') {
      let n = 1
      while (section[i + n]?.toLowerCase() === low) n++
      out.push(low === 'e' ? { k: 'y', n: 4 } : { k: low as 'y' | 'm' | 'd' | 'h' | 's', n })
      i += n - 1
    } else if (low === 'a' && /^aaa/i.test(rest)) {
      const n = /^aaaa/i.test(rest) ? 4 : 3
      out.push({ k: 'wd', n })
      i += n - 1
    } else if (ch === '.' && /^\.0+/.test(rest) && out.length > 0 && out[out.length - 1].k === 's') {
      const n = (/^\.(0+)/.exec(rest) as RegExpExecArray)[1].length
      out.push({ k: 'frac', n })
      i += n
    } else {
      out.push({ k: 'lit', v: ch })
    }
  }
  return out
}

function formatDate(serial: number, section: string, date1904: boolean): string {
  let days = Math.floor(serial)
  let ms = Math.round((serial - days) * 86400000)
  if (ms >= 86400000) { days++; ms -= 86400000 }
  // Excel counts a 29 February 1900 that never existed, so dates before March 1900 sit one day later in its calendar.
  const epoch = date1904 ? Date.UTC(1904, 0, 1) : days < 61 ? Date.UTC(1899, 11, 31) : Date.UTC(1899, 11, 30)
  const dt = new Date(epoch + days * 86400000)
  const hour = Math.floor(ms / 3600000)
  const minute = Math.floor(ms / 60000) % 60
  const second = Math.floor(ms / 1000) % 60
  const toks = dateTokens(section)
  const twelve = toks.some(t => t.k === 'ap')
  const out: string[] = []
  toks.forEach((t, idx) => {
    switch (t.k) {
      case 'lit': out.push(t.v); break
      case 'ap': {
        const text = t.v.length === 3 ? (hour < 12 ? 'A' : 'P') : (hour < 12 ? 'AM' : 'PM')
        out.push(t.v[0] === t.v[0].toLowerCase() ? text.toLowerCase() : text)
        break
      }
      case 'frac': out.push(String(ms % 1000).padStart(3, '0').slice(0, Math.min(3, t.n))); break
      case 'wd': out.push(`${t.n === 4 ? '星期' : '周'}${CN_DAY[dt.getUTCDay()]}`); break
      case 'y': out.push(t.n >= 3 ? pad(dt.getUTCFullYear(), 4) : pad(dt.getUTCFullYear() % 100, 2)); break
      case 'd':
        if (t.n <= 2) out.push(t.n === 2 ? pad(dt.getUTCDate(), 2) : String(dt.getUTCDate()))
        else out.push(t.n === 3 ? DAYS[dt.getUTCDay()].slice(0, 3) : DAYS[dt.getUTCDay()])
        break
      case 'h': {
        const v = t.elapsed ? Math.floor(serial * 24) : twelve ? hour % 12 || 12 : hour
        out.push(t.n >= 2 ? pad(v, 2) : String(v))
        break
      }
      case 's': {
        const v = t.elapsed ? Math.floor(serial * 86400) : second
        out.push(t.n >= 2 ? pad(v, 2) : String(v))
        break
      }
      case 'm': {
        if (t.elapsed) { out.push(pad(Math.floor(serial * 1440), t.n)); break }
        // m is a minute right after an hour or right before a second, otherwise a month
        const before = toks.slice(0, idx).reverse().find(x => x.k !== 'lit')
        const after = toks.slice(idx + 1).find(x => x.k !== 'lit')
        if (before?.k === 'h' || after?.k === 's') { out.push(t.n >= 2 ? pad(minute, 2) : String(minute)); break }
        const mo = dt.getUTCMonth()
        if (t.n === 1) out.push(String(mo + 1))
        else if (t.n === 2) out.push(pad(mo + 1, 2))
        else if (t.n === 3) out.push(MONTHS[mo].slice(0, 3))
        else if (t.n === 4) out.push(MONTHS[mo])
        else out.push(MONTHS[mo][0])
        break
      }
    }
  })
  return out.join('')
}

/** The text a cell with this number format shows for a stored number. */
export function formatNumber(value: number, code: string, date1904 = false): string {
  const fmt = (code || '').trim()
  if (fmt === '' || /^general$/i.test(fmt) || fmt === '@') return general(value)
  if (!Number.isFinite(value)) return String(value)
  const secs = sections(fmt)
  let section = secs[0]
  let negative = value < 0
  if (negative && secs.length >= 2) { section = secs[1]; negative = false } // the negative section carries its own sign marks
  else if (value === 0 && secs.length >= 3) section = secs[2]
  if (isDateFormat(section)) return value < 0 ? general(value) : formatDate(value, section, date1904)
  if (/\?+\/[?\d]+/.test(section.replace(/"[^"]*"/g, ''))) return general(value) // fractions are not drawn
  return formatDigits(Math.abs(value), section, negative)
}

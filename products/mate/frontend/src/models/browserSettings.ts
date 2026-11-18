// Pure helpers for the 浏览器 settings page: the allowed intranet hosts as a list, and what to tell the person about
// the browser that will be used. The engine owns the real rules (the list is normalised and checked there).

/** The saved comma-separated host list as an array, without blanks or repeats. */
export function hostList(csv: string | undefined | null): string[] {
  const out: string[] = []
  for (const h of String(csv || '').split(/[,;，；\s]+/)) {
    const v = h.trim().toLowerCase()
    if (v && !out.includes(v)) out.push(v)
  }
  return out
}

export const joinHosts = (hosts: string[]): string => hosts.join(',')

export const withoutHost = (hosts: string[], host: string): string[] => hosts.filter(h => h !== host)

/** `typed` may hold several addresses and may be a whole URL; the engine strips it to host names. */
export function withTypedHosts(hosts: string[], typed: string): string[] {
  return hostList([...hosts, ...String(typed || '').split(/[,;，；\s]+/)].join(','))
}

export interface BrowserState {
  path?: string
  detected?: { path: string; found: boolean }
  effective?: { path: string; found: boolean }
}

export type BrowserTone = 'ok' | 'warn'

/** One line about the browser the assistant will drive, and whether it is a problem. */
export function browserLine(s: BrowserState): { tone: BrowserTone; text: string } {
  const eff = s.effective
  if (eff?.found) {
    return { tone: 'ok', text: s.path ? `将使用你指定的浏览器：${eff.path}` : `将使用自动找到的浏览器：${eff.path}` }
  }
  if (s.path) return { tone: 'warn', text: `指定的位置找不到浏览器：${s.path}。请检查路径是否正确。` }
  return { tone: 'warn', text: '没有自动找到 Chrome 或 Edge。公司用的是别的浏览器（如奇安信）的话，请在下面填它的程序路径。' }
}

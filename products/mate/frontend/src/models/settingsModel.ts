// The sections of the settings dialog, in the order the list shows them. Pure, so which ones appear and where a
// request to "open settings at X" lands can be tested without the dialog.

export type SectionId = 'general' | 'model' | 'account' | 'memory' | 'proactive' | 'security' | 'browser' | 'usage' | 'about'

export interface SectionDef {
  id: SectionId
  /** In the list on the left. */
  label: string
  /** The heading of the page. */
  title: string
  /** One line under the heading. */
  hint: string
}

export const SECTIONS: SectionDef[] = [
  { id: 'general', label: '通用', title: '通用', hint: '外观和输入习惯。' },
  { id: 'account', label: '账号', title: '账号', hint: '用工作账号登录，直接使用单位提供的模型。' },
  { id: 'model', label: '模型', title: '模型', hint: '连接 AI 模型服务；没有账号时，用服务商给的地址和密钥。' },
  { id: 'memory', label: '记忆', title: '记忆', hint: '助理记住了什么：看一看、改一改，或者让它忘掉。' },
  { id: 'proactive', label: '主动搭档', title: '主动搭档', hint: '让助理在后台留意工作进展、提前准备草稿，或在离座时把重要提醒转到手机。' },
  { id: 'security', label: '安全中心', title: '安全中心', hint: '决定 AI 改文件、执行命令前要不要问你，并查看它做过的操作。' },
  { id: 'browser', label: '浏览器', title: '浏览器', hint: '让 AI 操作网页用哪个浏览器，以及允许它打开哪些公司内网地址。' },
  { id: 'usage', label: '用量与诊断', title: '用量与诊断', hint: '用了多少，以及出问题时怎样把情况交给维护人员。' },
  { id: 'about', label: '关于', title: '关于', hint: '版本和数据保存的位置。' },
]

export function isSectionId(value: unknown): value is SectionId {
  return typeof value === 'string' && SECTIONS.some(s => s.id === value)
}

/** The sections to list: "账号" only where an account card exists on this machine. */
export function visibleSections(hasAccount: boolean): SectionDef[] {
  return SECTIONS.filter(s => s.id !== 'account' || hasAccount)
}

/** Where a request to open settings lands: the wanted section if it is listed, else `fallback` if that is, else the first. */
export function resolveSection(wanted: unknown, hasAccount: boolean, fallback: SectionId = 'general'): SectionId {
  const listed = visibleSections(hasAccount)
  if (isSectionId(wanted) && listed.some(s => s.id === wanted)) return wanted
  return listed.some(s => s.id === fallback) ? fallback : listed[0].id
}

// The words of "关于": what build this is and where it keeps its data. Pure, so the wording is tested.
import type { AppInfo } from '@agentgo/shared/ipc/types'

export function hostName(host?: string): string {
  return host === 'web' ? '浏览器版' : host === 'desktop' ? '桌面版' : host || '未知'
}

const OS_NAMES: Record<string, string> = { windows: 'Windows', darwin: 'macOS', linux: 'Linux' }

/** "Windows 10.0.26300 · amd64" */
export function systemText(info: Pick<AppInfo, 'os' | 'os_version' | 'arch'>): string {
  return [OS_NAMES[info.os] || info.os, info.os_version, info.arch].filter(Boolean).join(' · ')
}

/** When the last abnormal exit happened, as the person reads it; '时间未知' for anything that is not a time. */
export function crashWhen(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return '时间未知'
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

/** The few lines a person pastes to whoever helps them: product, version, system, where the data is. */
export function versionReport(info: AppInfo, productName: string): string {
  const lines = [
    `${productName} ${info.version}`.trim(),
    `运行方式：${hostName(info.host)}`,
    `系统：${systemText(info)}`,
  ]
  if (info.data_dir) lines.push(`数据文件夹：${info.data_dir}`)
  return lines.join('\n')
}

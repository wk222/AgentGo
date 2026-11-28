// 插件卡片的纯逻辑：一个插件此刻能做哪些操作。
//
// 后端的语义（internal/bridge/plugins_ipc.go、internal/plugin/host.go）：
//   - 重载：重启该插件和依赖它的所有插件；失败的也会重试。
//   - 停止：停掉它和依赖它的所有插件，直到再次重载；核心（protected）插件不能停。
//   - 两者只改当前进程。重启 AgentGo 后以清单文件为准。
// 因此：被清单关闭（disabled）的插件在这里点不起来——它不是出了故障，是被配置关了，
// 把它"重载"起来会和清单打架，下次启动又变回关闭，让人以为是 bug。

export interface PluginLike {
  name: string
  state: string
  disabled?: boolean
  protected?: boolean
  inject?: string[]
}

export type PluginAction = 'reload' | 'stop'

/** 这个插件现在可以做的操作，按界面上从左到右的顺序。 */
export function pluginActions(p: PluginLike): PluginAction[] {
  if (!p || p.disabled || p.state === 'disabled') return []
  if (p.protected) return p.state === 'running' ? [] : ['reload']
  if (p.state === 'running') return ['reload', 'stop']
  return ['reload']
}

/** 按钮上的字。失败的插件叫"重试"，比"重载"更说明意图。 */
export function actionLabel(action: PluginAction, state: string): string {
  if (action === 'stop') return '停止'
  return state === 'failed' || state === 'skipped' ? '重试' : '重载'
}

/**
 * 停止一个插件会连带停掉谁：所有直接或间接依赖它提供的服务的插件。
 * 确认框里要把名单列出来，否则"停一个"会变成"悄悄停了一串"。
 * provides/inject 来自后端 Status；这里只做图的可达性，不碰 DOM。
 */
export function dependentsOf(name: string, all: Array<PluginLike & { provides?: string[] }>): string[] {
  const byName = new Map(all.map(p => [p.name, p]))
  const root = byName.get(name)
  if (!root) return []
  const stopped = new Set<string>([name])
  let grew = true
  while (grew) {
    grew = false
    const provided = new Set<string>()
    for (const n of stopped) for (const s of byName.get(n)?.provides ?? []) provided.add(s)
    for (const p of all) {
      if (stopped.has(p.name)) continue
      if ((p.inject ?? []).some(s => provided.has(s))) {
        stopped.add(p.name)
        grew = true
      }
    }
  }
  stopped.delete(name)
  return [...stopped].sort()
}

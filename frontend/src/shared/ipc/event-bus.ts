// 内存事件总线：mock 后端（动态加载）用它把假事件派发回页面。
// 放在 mock/ 之外，是为了 runtime.ts 能在不静态引入任何 mock 数据模块的前提下保持
// `wailsEvents()` 同步可用；真正的 mock 实现改由 import() 懒加载。
export type EventHandler = (payload: any) => void

export const mockHandlers = new Map<string, Set<EventHandler>>()

export const mockEvents = {
  On(event: string, cb: EventHandler) {
    const set = mockHandlers.get(event) || new Set<EventHandler>()
    set.add(cb)
    mockHandlers.set(event, set)
    return () => set.delete(cb)
  },
}

export function emitMock(event: string, payload: any = {}) {
  const set = mockHandlers.get(event)
  if (!set?.size) return
  for (const cb of Array.from(set)) {
    try { cb(payload) } catch (e) { console.error('[AgentGo] mock event handler:', e) }
  }
}

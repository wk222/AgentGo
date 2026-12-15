// 事件订阅的重连屏障：runtime 还没起来时先挂起，等 runtimeStatus 变成 ready 自动重跑订阅。
// 以前 waitForWailsEvents 超时后直接 return，靠 mockEvents 兜底；mock 收口后必须自己恢复，
// 否则「先 unavailable、后 ready」会让整场没有订阅。
import type { RuntimeStatus } from './runtime'

export type EventsChannel = { On: (...a: any[]) => any }
export type RuntimeStatusListener = (status: RuntimeStatus) => void

export interface EventsReadyOptions {
  /** 等待事件通道；超时返回 null。 */
  wait: (maxMs?: number) => Promise<EventsChannel | null>
  /** 订阅 runtime 状态变化，返回取消函数。 */
  watch: (listener: RuntimeStatusListener) => () => void
  /** 事件通道可用后执行真正的订阅。 */
  setup: (events: EventsChannel) => void
  /** wait 拿不到通道时调用（通常是 runtime 还没起来）。 */
  onUnavailable?: () => void
  maxMs?: number
}

export interface EventsReadyHandle {
  /** 第一次尝试结束（订阅成功或确认不可用）后 resolve，不等待后续重连。 */
  ready: Promise<void>
  /** 卸载/重设时解除挂起；已建立的订阅由调用方的 cleanup 负责。 */
  stop: () => void
}

export function setupEventsWhenReady(opts: EventsReadyOptions): EventsReadyHandle {
  let stopped = false
  let done = false
  let pendingOff: (() => void) | null = null
  let running = false

  const attempt = async () => {
    if (stopped || done || running) return
    running = true
    try {
      const events = await opts.wait(opts.maxMs)
      if (stopped || done) return
      if (events?.On) {
        done = true
        pendingOff?.()
        pendingOff = null
        opts.setup(events)
        return
      }
      opts.onUnavailable?.()
      // 已经挂着监听（或已被 stop）就不重复注册。
      if (stopped || pendingOff) return
      pendingOff = opts.watch(status => {
        if (done || stopped || status.mode !== 'ready') return
        pendingOff?.()
        pendingOff = null
        void attempt()
      })
    } finally {
      running = false
    }
  }

  const ready = attempt()
  return {
    ready,
    stop: () => {
      stopped = true
      pendingOff?.()
      pendingOff = null
    },
  }
}

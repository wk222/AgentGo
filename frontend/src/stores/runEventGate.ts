// 一个会话的界面要不要接收某个运行事件。
//
// 会话在一次运行里只认这一次运行的事件：别的运行的迟到片段、重放，不能串进当前这一轮。
// 但运行结束后会话是空闲的，这时来了一个新 run_id，就是别处发起的运行（成员获批后继续、
// 任务图在后台跑完后写回经理会话、IM、自动化）：它要被接上，否则这些结果只有刷新页面才看得到。

export interface RunGateState {
  /** 上一次（或当前）运行的 id；运行结束后不清空。 */
  runID: string
  /** 一次运行正在进行。 */
  sending: boolean
  /** 本页刚发起运行、run_id 还没回来。 */
  starting: boolean
}

export function takesRunEvent(st: RunGateState, eventRunID: string, replayed?: boolean): boolean {
  if (!st.runID || eventRunID === st.runID) return true
  // 另一个 run_id：在本页运行进行中是串话；回放的旧事件任何时候都不当作新运行。
  return !(st.sending || st.starting || replayed)
}

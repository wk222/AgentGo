// 模型调用失败后要重试时，后端发 notice 事件（kind=model_retry）。这里把它的结构化字段说成状态栏上的一句话：
// 限流最长要等两分钟半，不说一声，界面就像卡住了。纯函数，方便不加载 Vue 组件就测。

export interface RetryNoticePayload {
  kind?: string
  text?: string
  attempt?: number
  max_attempts?: number
  wait_seconds?: number
  reason?: string
}

/** 返回状态栏文字；不是重试通知（或没有可说的）时返回空串。 */
export function retryStatusLine(p: RetryNoticePayload | undefined | null): string {
  if (!p || p.kind !== 'model_retry') return ''
  const attempt = Number(p.attempt) || 0
  const max = Number(p.max_attempts) || 0
  const wait = Number(p.wait_seconds) || 0
  const count = attempt > 0 && max > 0 ? `（第 ${attempt}/${max} 次）` : ''
  if (p.reason === 'rate_limited') {
    return wait > 0 ? `模型限流，${wait} 秒后重试${count}…` : `模型限流，稍后重试${count}…`
  }
  return `模型服务异常，正在重试${count}…`
}

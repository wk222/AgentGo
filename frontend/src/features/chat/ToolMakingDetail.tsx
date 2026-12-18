// 审批卡里“造工具”那一块：把代码原文、要读的环境变量、代码里的可疑写法摆出来，不折叠、不截断。
import { toolMakingDetail } from './toolMakingModel'

export function ToolMakingDetail(props: { toolName?: string; args?: string }) {
  const d = toolMakingDetail(props.toolName, props.args)
  if (!d) return null
  return (
    <div class="tool-making">
      {d.description && <div class="tool-making-desc">{d.description}</div>}
      {d.usageGuide && <div class="tool-making-desc">用法：{d.usageGuide}</div>}
      <div class="tool-making-row">
        <span class="tool-making-label">环境变量</span>
        {d.envVars.length === 0 ? (
          <span class="tool-making-none">不读任何环境变量</span>
        ) : (
          d.envVars.map((n) => (
            <code key={n} class={['tool-making-env', d.secretEnvVars.includes(n) && 'is-secret']}>{n}</code>
          ))
        )}
      </div>
      {d.secretEnvVars.length > 0 && (
        <div class="tool-making-warn">⚠ 这个工具要读 {d.secretEnvVars.join('、')}，看起来是密钥；批准后它的代码就能拿到。</div>
      )}
      {d.signals.length > 0 && (
        <div class="tool-making-warn">⚠ 代码里有：{d.signals.join('、')}。请对着下面的代码确认这是你要的。</div>
      )}
      {d.template && !d.code && <div class="tool-making-desc">用模板「{d.template}」生成，代码来自模板文件。</div>}
      {d.code && (
        <div>
          <div class="tool-making-label">代码（批准后会原样在本机运行）</div>
          <pre class="tool-making-code">{d.code}</pre>
        </div>
      )}
    </div>
  )
}

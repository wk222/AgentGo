// 审批卡要说的那句话。纯函数，不依赖 Vue，所以能单测。
//
// The engine words an approval as "等待审批: <tool name>", or as the English
// "[HIGH RISK] Tool call detected: ... Review required." with the policy's own
// explanation after it. The tool name alone tells the person nothing, so when the
// text is one of those two raw forms this uses a sentence about the actual call
// (shared with the mate product). A policy reason the engine already wrote
// ("访问工作区以外的路径：...") is kept as-is: it explains why the card is there,
// which a tool-specific sentence cannot.
import { approvalPhrase } from '../../shared/approvalPhrase'

const RAW_APPROVAL_PROMPT = /^等待审批[:：]\s*[\w.-]+\s*$/
const RAW_ENGLISH_PROMPT = /^\[\w+ RISK\] Tool call detected:/i

export function approvalDisplayText(
  content: string | undefined,
  toolName: string | undefined,
  rawArgs: string | undefined,
): string {
  const said = String(content || '').trim()
  const raw = !said || RAW_APPROVAL_PROMPT.test(said) || RAW_ENGLISH_PROMPT.test(said)
  if (raw) {
    // Never fall back to the raw form we just decided not to show: a tool this table does not
    // describe gets the card's own neutral wording instead.
    return approvalPhrase(toolName, rawArgs) || '需要您的批准才能继续'
  }
  return said
}

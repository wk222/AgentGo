// A host can show a tool under a friendlier name than the one the model calls it by ("读取文件" for
// "read_file"). Without a provider the name is shown as it is, which is what AgentGo's own UI does.
import { inject, provide } from 'vue'

export type ToolNamer = (tool: string) => string

const KEY = Symbol('agentgo.toolNamer')
const asIs: ToolNamer = tool => tool

export function provideToolNamer(namer: ToolNamer): void {
  provide(KEY, namer)
}

export function useToolNamer(): ToolNamer {
  return inject<ToolNamer>(KEY, asIs)
}

// Which tool calls are folded into one "explore" line, and what that line says. AgentGo's own screen uses the
// built-in rule (a read-like name prefix, an engineering title). A product that knows its own tools can provide a
// stricter or friendlier one, the same way it provides a tool namer (toolDisplay.ts): the shared transcript only lays
// the groups out, it does not decide what is a read.
import { inject, provide } from 'vue'
import type { Message } from '../../stores/useChat'

export interface ExploreStrategy {
  /** Whether this message is a read-only call that may be folded into a group. */
  isExplore: (msg: Message) => boolean
  /** The line a folded group shows, or '' to keep the built-in one. */
  title?: (items: Message[]) => string
}

const KEY = Symbol('agentgo.exploreStrategy')

export function provideExploreStrategy(strategy: ExploreStrategy): void {
  provide(KEY, strategy)
}

/** The strategy a product provided, or undefined for the built-in rule. */
export function useExploreStrategy(): ExploreStrategy | undefined {
  return inject<ExploreStrategy | undefined>(KEY, undefined)
}

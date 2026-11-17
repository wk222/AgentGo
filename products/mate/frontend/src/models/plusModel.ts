// What the input box's "+" menu offers from the conversation and the skill list: the files already in play (delivered
// by the agent, or added by the person and named with an @ in an earlier message), and the words that ask for a skill.
// Pure, so it is unit-tested.
import type { Message } from '@agentgo/stores/useChat'
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'
import { collectArtifacts } from './artifactsModel'

export interface ConversationFile {
  path: string
  name: string
  /** Delivered by the agent, or added by the person. */
  source: 'delivered' | 'attached'
}

// "@path" as the composer writes it: quoted when the path has a space, else up to the next space. Without a file
// extension it is not a file ("@张三 请看"), and an address like a@b.com is not a mention (a word comes before the @).
const MENTION = /(?<![\w.@])@(?:"([^"\n]+)"|([^\s"@]+\.[A-Za-z0-9]{1,8}))/g

const slashed = (p: string) => p.trim().replace(/\\/g, '/')
const baseName = (p: string) => slashed(p).split('/').filter(Boolean).pop() || p

/** The folder a file is in ("" when the path is only a name). */
export function folderOf(path: string): string {
  const clean = slashed(path)
  const cut = clean.lastIndexOf('/')
  return cut <= 0 ? (cut === 0 ? '/' : '') : clean.slice(0, cut)
}

/** The name of that folder alone ("samples" for E:/work/samples/a.docx), short enough for one line of a menu. */
export function folderName(path: string): string {
  return folderOf(path).split('/').filter(Boolean).pop() ?? ''
}

/**
 * Files already in this conversation, to point at again: what the agent delivered (newest first, those the person
 * removed left out), then what the person added, from the latest message back. Each file once.
 */
export function conversationFiles(messages: Message[], parse: (content: string) => ArtifactRecord | null): ConversationFile[] {
  const out: ConversationFile[] = []
  const seen = new Set<string>()
  const add = (path: string, name: string, source: ConversationFile['source']) => {
    const clean = slashed(path)
    const key = clean.toLowerCase()
    if (!clean || seen.has(key)) return
    seen.add(key)
    out.push({ path: clean, name: name || baseName(clean), source })
  }
  for (const r of collectArtifacts(messages, parse)) {
    if (r.status !== 'removed') add(r.path, r.name, 'delivered')
  }
  for (let i = messages.length - 1; i >= 0; i--) {
    const m = messages[i]
    if (m.role !== 'user' || (m.type && m.type !== 'text')) continue
    for (const found of String(m.content ?? '').matchAll(MENTION)) {
      const path = (found[1] ?? found[2] ?? '').trim()
      if (path) add(path, baseName(path), 'attached')
    }
  }
  return out
}

/**
 * The words that ask for a skill. A skill the product renames is asked for by that name and by the engine's id,
 * which is what the model finds the skill by; one without a rename has only its own name.
 */
export function skillAsk(id: string, name: string): string {
  return name && name !== id ? `请使用「${name}」技能（${id}）：` : `请使用「${id}」技能：`
}

const SKILL_PHRASE = /^\s*请使用「[^」\n]*」技能(?:（[^）\n]*）)?：\s*/

/** The draft asking for a skill: the phrase at its start, replacing another skill's if there is one, the rest kept. */
export function withSkill(text: string, phrase: string): string {
  return `${phrase}${text.replace(SKILL_PHRASE, '')}`
}

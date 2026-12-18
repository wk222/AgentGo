// Work Team's state: the roster (sub-agents), the management agent's style, each agent's permanent conversation,
// the record of hand-offs, and the expert files the agents run from. A module singleton like useMate; the choices
// are kept in localStorage, the sub-agents, threads and hand-offs live in the engine.
//
// Work Team has no "sessions" for the person: every agent has one conversation that is always the same underlying
// one. Opening an agent that has none starts it on the first message (App.tsx binds it).
import { computed, reactive, watch } from 'vue'
import { wailsCall } from '@agentgo/shared/wails'
import type { TeamHandoff, TeamThread } from '@agentgo/shared/ipc/types'
import { toPayload, type SubagentDef } from '@agentgo/features/extensions/subagentsModel'
import {
  DEFAULT_MEMBERS, DEFAULT_STYLE_ID, MANAGER_ID, MANAGER_KEY, MANAGER_NAME, agentExpertId, allStyles, emptyMemberDraft, emptyStyleDraft,
  managerMarkdown, memberBlurb, memberMarkdown, normalizeSaved, styleFromDraft, styleOf, validateMember, validateStyle,
  type MemberDraft, type StyleDraft, type TeamSaved, type TeamStyle,
} from '../models/teamModel'

const KEY = 'mate-team.v1'

/** What the home screen offers under the input for the management agent. */
export const MANAGER_STARTERS = [
  '我想做一件事：先帮我对齐目标和验收标准，再分工给团队',
  '让团队审一审当前工作文件夹里最近的改动，列出问题',
  '给我一份方案：架构师出设计，审查员挑毛病，你来汇总',
]

/** What the home screen offers under the input for a member. */
export const MEMBER_STARTERS = [
  '先说说你能帮我做什么，以及你需要我给你什么',
  '看一下当前工作文件夹，告诉我你最先会动哪里',
]

function readSaved(): TeamSaved {
  try {
    return normalizeSaved(JSON.parse(localStorage.getItem(KEY) || '{}'))
  } catch {
    return normalizeSaved(null)
  }
}

const state = reactive({
  saved: readSaved(),
  subagents: [] as SubagentDef[],
  /** Each agent's permanent conversation (the engine keeps them; the sidebar row reads its last line from here). */
  threads: [] as TeamThread[],
  /** What the management agent handed to members, newest first. */
  handoffs: [] as TeamHandoff[],
  loaded: false,
  /** Whose conversation is open: 'manager' or a member's sub-agent id. Not saved. */
  focus: MANAGER_KEY as string,
  /** A failed step the page can say (an expert file could not be written, the engine refused a member). */
  problem: '',
})

watch(() => state.saved, saved => {
  try { localStorage.setItem(KEY, JSON.stringify(saved)) } catch { /* a preference may be lost */ }
}, { deep: true })

const members = computed(() => state.saved.memberIds
  .map(id => state.subagents.find(s => s.id === id))
  .filter((s): s is SubagentDef => Boolean(s)))
const style = computed(() => styleOf(state.saved))
const styles = computed(() => allStyles(state.saved))
const focused = computed(() => (state.focus === MANAGER_KEY ? null : members.value.find(m => m.id === state.focus) ?? null))

const failure = (r: any, fallback: string): string => {
  if (r?.success === false || r?.error) return String(r.error || fallback)
  return ''
}

// Expert files are written one after another, and one that would write what is already there is skipped.
let queue: Promise<unknown> = Promise.resolve()
const written = new Map<string, string>()

/** The files the agents run from: the management agent's (style and roster) and one per member. */
function expertFiles(): Array<[string, string]> {
  const roster = members.value.map(m => ({ name: m.name, role: memberBlurb(m.role, m.system_prompt) }))
  return [
    [MANAGER_ID, managerMarkdown(style.value, roster)],
    ...members.value.map((m): [string, string] => [agentExpertId(m.id), memberMarkdown(m)]),
  ]
}

function syncExperts(): Promise<string> {
  const run = async (): Promise<string> => {
    let problem = ''
    for (const [id, text] of expertFiles()) {
      if (written.get(id) === text) continue
      try {
        const err = failure(await wailsCall('SaveTeamExpert', id, text), '没能保存团队成员')
        if (err) problem ||= err
        else written.set(id, text)
      } catch (e) {
        problem ||= (e as Error)?.message || '没能保存团队成员'
      }
    }
    state.problem = problem
    return problem
  }
  const next = queue.then(run, run)
  queue = next
  return next
}

async function refreshSubagents() {
  const list = await wailsCall('ListSubagents', 200)
  state.subagents = Array.isArray(list) ? list.filter(s => s && s.id) : []
}

async function refreshThreads() {
  try {
    const r = await wailsCall('GetTeamThreads')
    if (Array.isArray(r?.threads)) state.threads = r.threads
  } catch { /* the rows keep what they had */ }
}

async function refreshHandoffs() {
  try {
    const r = await wailsCall('ListTeamHandoffs', 300)
    if (Array.isArray(r?.handoffs)) state.handoffs = r.handoffs
  } catch { /* the pages keep what they had */ }
}

const refresh = () => Promise.all([refreshThreads(), refreshHandoffs()]).then(() => undefined)

/** Creates the three default members once (reusing a sub-agent that already has the name). */
async function seedDefaults() {
  const ids: string[] = []
  for (const t of DEFAULT_MEMBERS) {
    const have = state.subagents.find(s => s.name.trim() === t.name)
    if (have) {
      ids.push(have.id)
      continue
    }
    const res = await wailsCall('UpsertSubagent', toPayload({ id: '', name: t.name, role: t.role, system_prompt: t.prompt, model_hint: '', enabled: true }))
    const id = res?.subagent?.id
    if (id) ids.push(String(id))
    else state.problem = failure(res, `没能创建成员「${t.name}」`)
  }
  state.saved.memberIds = ids
  state.saved.seeded = true
  await refreshSubagents()
}

let loading: Promise<void> | null = null
/** Reads the roster from the engine, makes the default members the first time, writes the expert files, and reads the threads. */
function load(): Promise<void> {
  loading ??= (async () => {
    try {
      await refreshSubagents()
      if (!state.saved.seeded) await seedDefaults()
      const alive = new Set(state.subagents.map(s => s.id))
      const kept = state.saved.memberIds.filter(id => alive.has(id))
      if (kept.length !== state.saved.memberIds.length) state.saved.memberIds = kept
      await Promise.all([syncExperts(), refresh()])
    } catch (e) {
      state.problem = (e as Error)?.message || '没能读取团队成员'
    } finally {
      state.loaded = true
      loading = null
    }
  })()
  return loading
}

async function setStyle(id: string) {
  if (!styles.value.some(s => s.id === id) || state.saved.styleId === id) return
  state.saved.styleId = id
  await syncExperts()
}

/** Adds or edits a custom style. Returns the form's error line, '' when it was saved. */
async function saveStyle(draft: StyleDraft): Promise<string> {
  const bad = validateStyle(draft, state.saved)
  if (bad) return bad
  const next = styleFromDraft(draft)
  const i = state.saved.custom.findIndex(s => s.id === next.id)
  if (i >= 0) state.saved.custom.splice(i, 1, next)
  else state.saved.custom.push(next)
  state.saved.styleId = next.id
  return syncExperts()
}

async function removeStyle(id: string) {
  const i = state.saved.custom.findIndex(s => s.id === id)
  if (i < 0) return
  state.saved.custom.splice(i, 1)
  if (state.saved.styleId === id) state.saved.styleId = DEFAULT_STYLE_ID
  await syncExperts()
}

/** Adds a member (a new sub-agent) or edits one. Returns the form's error line, '' when it was saved. */
async function saveMember(draft: MemberDraft): Promise<string> {
  const bad = validateMember(draft, state.subagents)
  if (bad) return bad
  const original = state.subagents.find(s => s.id === draft.id)
  const res = await wailsCall('UpsertSubagent', toPayload({
    id: draft.id, name: draft.name.trim(), role: draft.role.trim(), system_prompt: draft.prompt.trim(), model_hint: original?.model_hint || '', enabled: true,
  }, original))
  const err = failure(res, '没能保存成员')
  if (err) return err
  const id = String(res?.subagent?.id || draft.id)
  if (id && !state.saved.memberIds.includes(id)) state.saved.memberIds.push(id)
  await refreshSubagents()
  return syncExperts()
}

/** Takes a member off the team. The sub-agent itself stays in the engine, so the experts page still has it. */
async function removeMember(id: string) {
  state.saved.memberIds = state.saved.memberIds.filter(x => x !== id)
  if (state.focus === id) state.focus = MANAGER_KEY
  await syncExperts()
}

/** Who an agent key is: the management agent, or a member on the team ('' for one that is gone). */
const nameOf = (key: string): string => (key === MANAGER_KEY ? MANAGER_NAME : members.value.find(m => m.id === key)?.name ?? '')

/** The expert a new conversation with this agent is started with. */
const pickFor = (key: string) => ({
  id: agentExpertId(key),
  name: key === MANAGER_KEY ? `${MANAGER_NAME} · ${style.value.name}` : nameOf(key),
  starters: key === MANAGER_KEY ? MANAGER_STARTERS : MEMBER_STARTERS,
  agent: key,
})

const threadOf = (key: string): TeamThread | undefined => state.threads.find(t => t.agent_key === key)

/** Makes a conversation the agent's own from now on. */
async function bindThread(key: string, sessionId: string) {
  try {
    const err = failure(await wailsCall('BindTeamThread', key, sessionId), '没能记下这位智能体的对话')
    if (err) state.problem = err
  } catch (e) {
    state.problem = (e as Error)?.message || '没能记下这位智能体的对话'
  }
  await refreshThreads()
}

/** Forgets the agent's context: the next message starts a new conversation, the old one stays in the database. */
async function clearThread(key: string): Promise<boolean> {
  try {
    const err = failure(await wailsCall('ClearTeamThread', key), '没能清空上下文')
    if (err) {
      state.problem = err
      return false
    }
  } catch (e) {
    state.problem = (e as Error)?.message || '没能清空上下文'
    return false
  }
  await refreshThreads()
  return true
}

/** The forms (add or edit a member, add or edit a style); null while closed. They open from the sidebar and from the panel. */
const dialogs = reactive({
  member: null as null | MemberDraft,
  style: null as null | StyleDraft,
})

export function useTeam() {
  return {
    state, members, style, styles, focused, dialogs,
    load, refresh, refreshThreads, refreshHandoffs, setStyle, saveStyle, removeStyle, saveMember, removeMember,
    pickFor, nameOf, threadOf, bindThread, clearThread,
    focus: (key: string) => { state.focus = key },
    openMemberForm: (draft: MemberDraft = emptyMemberDraft()) => { dialogs.member = { ...draft } },
    openStyleForm: (draft: StyleDraft = emptyStyleDraft()) => { dialogs.style = { ...draft } },
  }
}

export type { TeamStyle }

// Agent Team 内嵌茶水间 / 会议室标签页（借鉴 AgentVerse SimulationRule：多房间、动态点名、成员个人记忆）。
// 通过扩展统一入口 ExtensionCall 调用（能力令牌发现承担者），不依赖独立网页端口，且严格零外发。
import { defineComponent, onBeforeUnmount, onMounted, ref } from 'vue'
import { Coffee, Play, RefreshCw, Send, Sparkles } from 'lucide-vue-next'
import { extensionCall, registerDirectMethod } from '@agentgo/shared/wails'
import { notify } from '@agentgo/shared/ui/notify'
import { loungeAvailable, resolveLoungeExtension } from '../models/loungeProbe'

interface LoungeRoom { id: string; name: string; scene: string }
interface LoungePost { id: number; room: string; author: string; role: string; kind: string; title: string; body: string; created_at: string }
interface LoungeTurn { id: number; seq: number; speaker: string; role: string; text: string; created_at: string }
interface LoungeMeeting { id: number; room: string; topic: string; participants: string[]; reason: string; status: string; summary: string; created_at: string; turns?: LoungeTurn[] }
interface LoungeDecision { id: number; action: string; reason: string; topic: string; created_at: string }
interface LoungeMemory { id: number; agent: string; room: string; content: string; created_at: string }

interface LoungeState {
  ok: boolean
  mood: string
  enabled: boolean
  max_meetings_per_day: number
  max_turns_per_meeting: number
  meetings_today: number
  interval_minutes: number
  next_check_at: string
  rooms: LoungeRoom[]
  posts: LoungePost[]
  meetings: LoungeMeeting[]
  decisions: LoungeDecision[]
  memories: LoungeMemory[]
}

// ExtensionCall 是扩展共用的直调方法：不经通用串行队列，且开会可能跑多轮 LLM，
// 前端超时须大于后端 ExtensionCall 的 110s 上下文上限，避免 15s 默认超时提前误报失败。
registerDirectMethod('ExtensionCall', 120000)

// 不硬编码任何具体扩展：茶水间由 contributes 声明 "lounge" 令牌的扩展承担，
// 每次调用前解析（缓存一轮），承担者缺位时动作自然报错走缺失提示路径。
const callLounge = async (action: string, payload?: unknown) => {
  const id = await resolveLoungeExtension()
  if (!id) return { error: '未启用该扩展' }
  return extensionCall<Record<string, any>>('ExtensionCall', 120000, id, action, payload ? JSON.stringify(payload) : '')
}

const errorText = (err: unknown, fallback: string) =>
  err instanceof Error && err.message ? err.message : String(err || fallback)

export default defineComponent({
  name: 'TeamLoungeTab',
  setup() {
    const view = ref<'posts' | 'meetings' | 'decisions' | 'memories'>('posts')
    const room = ref('全部')
    const state = ref<LoungeState | null>(null)
    const moodDraft = ref('')
    const postTitle = ref('')
    const postBody = ref('')
    const postKind = ref('human')
    const busy = ref(false)
    const problem = ref('')
    const extensionMissing = ref(false)
    let timer: ReturnType<typeof setInterval> | null = null

    const load = async () => {
      try {
        const res = await callLounge('lounge_state', { room: room.value })
        if (res && res.ok) {
          state.value = res as unknown as LoungeState
          problem.value = ''
          extensionMissing.value = false
          loungeAvailable.value = true
          if (!moodDraft.value) moodDraft.value = res.mood || ''
        } else {
          const msg = String(res?.error || '茶水间暂不可用')
          problem.value = msg
          extensionMissing.value = msg.includes('未启用该扩展')
          if (extensionMissing.value) loungeAvailable.value = false
        }
      } catch (err) {
        problem.value = errorText(err, '茶水间请求失败')
      }
    }

    onMounted(() => {
      void load()
      timer = setInterval(() => { void load() }, 25000)
    })
    onBeforeUnmount(() => {
      if (timer) clearInterval(timer)
    })

    const sendPost = async () => {
      const body = postBody.value.trim()
      if (!body) return
      busy.value = true
      try {
        const targetRoom = room.value === '全部' ? '茶水间' : room.value
        const res = await callLounge('lounge_post', {
          room: targetRoom,
          kind: postKind.value,
          title: postTitle.value.trim(),
          body,
        })
        if (res?.ok) {
          postTitle.value = ''
          postBody.value = ''
          await load()
        } else {
          notify.error(res?.error || '发布失败')
        }
      } catch (err) {
        notify.error(errorText(err, '发布失败'))
      } finally {
        busy.value = false
      }
    }

    const saveMood = async () => {
      if (!state.value) return
      busy.value = true
      try {
        const res = await callLounge('lounge_mood', {
          mood: moodDraft.value,
          enabled: state.value.enabled,
          max_meetings_per_day: state.value.max_meetings_per_day,
          max_turns_per_meeting: state.value.max_turns_per_meeting,
        })
        if (res?.ok) notify.success('已保存茶水间设置')
        else notify.error(res?.error || '保存失败')
        await load()
      } catch (err) {
        notify.error(errorText(err, '保存失败'))
      } finally {
        busy.value = false
      }
    }

    const trigger = async (topic?: string) => {
      busy.value = true
      try {
        const targetRoom = room.value === '全部' ? '' : room.value
        const res = await callLounge('lounge_convene', { topic: topic || '', room: targetRoom })
        if (res?.ok) {
          if (res.action === 'convene') {
            notify.success(`已开会：${res.topic || '未命名议题'}${res.room ? `（${res.room}）` : ''}`)
            view.value = 'meetings'
          } else if (res.action === 'note') {
            notify.info(`团队经理留言：${res.reason || '已在留言板留下一条想法'}`)
            view.value = 'posts'
          } else {
            notify.info(`团队经理本轮休会：${res.reason || '暂无需开会'}`)
          }
          await load()
        } else {
          notify.error(res?.error || '执行失败')
        }
      } catch (err) {
        notify.error(errorText(err, '执行失败'))
      } finally {
        busy.value = false
      }
    }

    return () => {
      const s = state.value
      const rooms = [{ id: '全部', name: '全部', scene: '' }, ...(s?.rooms || [])]
      return (
        <div class="mt-lounge">
          <section class="mt-matrix-sec">
            <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap">
              <h3 style="margin:0;display:flex;align-items:center;gap:6px"><Coffee size={14} />团队茶水间 · 会议室</h3>
              <span class="mt-matrix-note" style="margin:0">
                今日 {s?.meetings_today ?? '-'} / {s?.max_meetings_per_day ?? '-'} 场 · 下次巡视 {s?.next_check_at || '-'}
              </span>
            </div>
            <p class="mt-matrix-note" style="margin-top:4px">
              纯本地 SQLite 隔离（零微信外发）。经理每 {s?.interval_minutes ?? 30} 分钟自主决定是否开会；支持多房间与成员记忆。
            </p>
            {problem.value && (
              <div style="margin:8px 0;padding:8px 10px;border:1px solid var(--mt-border, rgba(128,128,128,.35));border-radius:6px;background:rgba(251,191,36,.10);font-size:12.5px">
                <div style="font-weight:600">{extensionMissing.value ? '茶水间由扩展贡献，当前未启用' : '茶水间暂时不可用'}</div>
                <div class="mt-matrix-note" style="margin:4px 0 0">{problem.value}</div>
                {extensionMissing.value && (
                  <div class="mt-matrix-note" style="margin:4px 0 0">
                    请在「设置 → 扩展」中启用并启动提供茶水间能力的扩展后，点击「刷新」重试。
                  </div>
                )}
              </div>
            )}
            <div style="display:flex;gap:6px;flex-wrap:wrap;margin:8px 0">
              <button type="button" class="mt-btn" disabled={busy.value || extensionMissing.value} onClick={() => { void trigger() }}>
                <Sparkles size={13} />经理决定一次
              </button>
              <button type="button" class="mt-btn" disabled={busy.value || extensionMissing.value} onClick={() => { void trigger(postTitle.value.trim() || postBody.value.trim() || '自由头脑风暴与私活创意') }}>
                <Play size={13} />立即开会
              </button>
              <button type="button" class="mt-btn" disabled={busy.value} onClick={() => { void load() }}>
                <RefreshCw size={13} />刷新
              </button>
            </div>
            <div style="display:flex;gap:6px;flex-wrap:wrap;margin-top:6px">
              {rooms.map(r => (
                <button
                  key={r.id}
                  type="button"
                  class={['mt-tab', room.value === r.id && 'active']}
                  style="padding:3px 8px;font-size:12px"
                  title={r.scene}
                  onClick={() => { room.value = r.id; void load() }}
                >{r.name}</button>
              ))}
            </div>
          </section>

          <section class="mt-matrix-sec">
            <div class="mt-tabs" style="margin-bottom:8px">
              <button type="button" class={['mt-tab', view.value === 'posts' && 'active']} onClick={() => { view.value = 'posts' }}>留言板</button>
              <button type="button" class={['mt-tab', view.value === 'meetings' && 'active']} onClick={() => { view.value = 'meetings' }}>会议室</button>
              <button type="button" class={['mt-tab', view.value === 'decisions' && 'active']} onClick={() => { view.value = 'decisions' }}>决策日志</button>
              <button type="button" class={['mt-tab', view.value === 'memories' && 'active']} onClick={() => { view.value = 'memories' }}>成员记忆</button>
            </div>

            {view.value === 'posts' && (
              <>
                <div style="display:grid;gap:6px;margin-bottom:10px">
                  <div style="display:flex;gap:6px">
                    <select v-model={postKind.value} class="mt-matrix-edit" style="padding:4px 6px;width:auto">
                      <option value="human">丢题目</option>
                      <option value="idea">点子</option>
                      <option value="side_project">私活</option>
                      <option value="art">文艺创作</option>
                      <option value="retro">复盘</option>
                    </select>
                    <input v-model={postTitle.value} class="mt-matrix-edit" placeholder="标题（可选）" style="padding:4px 8px;flex:1" />
                  </div>
                  <textarea v-model={postBody.value} class="mt-matrix-edit" rows={2} placeholder="想让团队聊点什么？" />
                  <div style="display:flex;justify-content:flex-end">
                    <button type="button" class="mt-btn" disabled={busy.value || extensionMissing.value} onClick={() => { void sendPost() }}><Send size={13} />发帖</button>
                  </div>
                </div>
                <ul class="mt-matrix-list">
                  {(s?.posts || []).map(p => (
                    <li key={p.id} class="mt-matrix-item" style="display:block;padding:8px 0;border-top:1px solid var(--mt-border, rgba(128,128,128,.2))">
                      <div class="mt-matrix-note" style="margin:0 0 3px">
                        <b>{p.author}</b> · [{p.room || '茶水间'}/{p.kind}] · {p.created_at}
                      </div>
                      {p.title && <div style="font-weight:600;margin-bottom:2px">{p.title}</div>}
                      <div style="white-space:pre-wrap;font-size:13px;line-height:1.5">{p.body}</div>
                    </li>
                  ))}
                </ul>
              </>
            )}

            {view.value === 'meetings' && (
              <ul class="mt-matrix-list">
                {(s?.meetings || []).map(m => (
                  <li key={m.id} class="mt-matrix-item" style="display:block;padding:8px 0;border-top:1px solid var(--mt-border, rgba(128,128,128,.2))">
                    <div style="font-weight:600">#{m.id} [{m.room || '茶水间'}] {m.topic}</div>
                    <div class="mt-matrix-note" style="margin:2px 0 6px">参会：{(m.participants || []).join('、')} · {m.created_at}</div>
                    {(m.turns || []).map(t => (
                      <div key={t.id} style="font-size:12.5px;line-height:1.45;margin:4px 0;padding:6px 8px;border-left:2px solid var(--mt-accent, #38bdf8);background:rgba(128,128,128,.06);border-radius:4px;white-space:pre-wrap">
                        <b>{t.speaker}</b>：{t.text}
                      </div>
                    ))}
                    {m.summary && (
                      <div style="font-size:12.5px;margin-top:6px;padding:6px 8px;border-radius:4px;background:rgba(52,211,153,.10);white-space:pre-wrap">
                        <b>纪要：</b>{m.summary}
                      </div>
                    )}
                  </li>
                ))}
                {!(s?.meetings || []).length && <li class="mt-matrix-note">还没开过会</li>}
              </ul>
            )}

            {view.value === 'decisions' && (
              <ul class="mt-matrix-list">
                {(s?.decisions || []).map(d => (
                  <li key={d.id} class="mt-matrix-item" style="display:block;padding:6px 0;border-top:1px solid var(--mt-border, rgba(128,128,128,.2))">
                    <div class="mt-matrix-note" style="margin:0"><b>{d.action}</b> {d.topic ? `· ${d.topic}` : ''} · {d.created_at}</div>
                    <div style="font-size:12.5px">{d.reason}</div>
                  </li>
                ))}
                {!(s?.decisions || []).length && <li class="mt-matrix-note">暂无决策记录</li>}
              </ul>
            )}

            {view.value === 'memories' && (
              <ul class="mt-matrix-list">
                {(s?.memories || []).map(m => (
                  <li key={m.id} class="mt-matrix-item" style="display:block;padding:6px 0;border-top:1px solid var(--mt-border, rgba(128,128,128,.2))">
                    <div class="mt-matrix-note" style="margin:0"><b>{m.agent}</b> · [{m.room}] · {m.created_at}</div>
                    <div style="font-size:12.5px">{m.content}</div>
                  </li>
                ))}
                {!(s?.memories || []).length && <li class="mt-matrix-note">开过会后会自动生成成员记忆</li>}
              </ul>
            )}
          </section>

          <section class="mt-matrix-sec">
            <h3>常驻氛围提示词</h3>
            <textarea v-model={moodDraft.value} class="mt-matrix-edit" rows={3} />
            <div style="display:flex;justify-content:space-between;align-items:center;margin-top:6px;gap:8px;flex-wrap:wrap">
              <label class="mt-matrix-note" style="margin:0;display:flex;align-items:center;gap:4px">
                <input type="checkbox" checked={!!s?.enabled} onChange={e => { if (s) s.enabled = (e.target as HTMLInputElement).checked }} />
                每 {s?.interval_minutes ?? 30} 分钟自动巡视
              </label>
              <button type="button" class="mt-btn" disabled={busy.value || extensionMissing.value} onClick={() => { void saveMood() }}>保存氛围</button>
            </div>
          </section>
        </div>
      )
    }
  },
})

// 连接器 → 自建程序: the small programs the assistant wrote and what each is doing right now.
// A person can start, stop and check one. Starting is the one that matters: it runs code on this computer, so it
// always asks first and the question shows the real command (see usePrograms.start). All wording is in
// models/programsModel.ts; this file only lays it out.
import { defineComponent, onMounted } from 'vue'
import { Blocks, LoaderCircle, Play, RefreshCw, ShieldAlert, Square, Stethoscope, TriangleAlert } from 'lucide-vue-next'
import { usePrograms, type Result } from '../state/usePrograms'
import {
  actionSummary, actionTone, headline, isCheckView, riskLabel, runningFor, stateOf,
  type Outcome, type Program,
} from '../models/programsModel'

const SHOWN_ACTIONS = 8

const NOTE = '这些程序是助理替你写的，启动后会一直在这台电脑上运行。每次启动前都会先给你看它要运行的命令，你确认了才会开始。'

function ResultBox({ result }: { result: Result }) {
  if (result.kind === 'check' && isCheckView(result.view)) {
    const v = result.view
    return (
      <div class={['mt-prog-result', v.ok && v.lines.length === 0 ? 'ok' : v.ok ? 'warn' : 'err']} role="status">
        <p>{v.headline}</p>
        {v.lines.length > 0 && (
          <ul class="mt-prog-issues">
            {v.lines.map((l, i) => (
              <li key={i} class={l.level}>
                <strong>{l.what}</strong>
                {l.detail && <span>{l.detail}</span>}
                {l.fix && <span class="fix">怎么改：{l.fix}</span>}
              </li>
            ))}
          </ul>
        )}
        {v.lines.length > 0 && <p class="mt-prog-tip">可以把这些内容发给助理，让它去修。</p>}
      </div>
    )
  }
  // Here a check can only be a plain outcome (it failed to run); a real check report was handled above.
  const o: Outcome = result.kind === 'check' ? (result.view as Outcome) : result.outcome
  return (
    <div class={['mt-prog-result', o.tone]} role={o.tone === 'err' ? 'alert' : 'status'}>
      <p>{o.text}</p>
      {o.detail && (
        <details>
          <summary>详情</summary>
          <pre>{o.detail}</pre>
        </details>
      )}
    </div>
  )
}

export default defineComponent({
  name: 'MateProgramsPanel',
  setup() {
    const programs = usePrograms()
    const state = programs.state

    // The page loads the list when it opens; coming back to this tab refreshes it, since a program can have exited.
    onMounted(() => { if (state.loaded) void programs.load() })

    const busyOn = (kind: string, p: Program) => state.busy === `${kind}:${p.name}`

    const renderCard = (p: Program) => {
      const st = stateOf(p)
      const result = state.results[p.name]
      const actions = p.actions.slice(0, SHOWN_ACTIONS)
      const locked = state.busy !== '' || !state.enabled
      const since = runningFor(p)
      return (
        <article key={p.name} class="mt-chan mt-conn mt-prog">
          <div class="mt-chan-top">
            <span class="mt-chan-mark" aria-hidden="true">{p.name.slice(0, 1).toUpperCase()}</span>
            <div class="mt-chan-title">
              <h3>{p.name}</h3>
              <p>{p.description || '没有写说明'}</p>
            </div>
            <span class="mt-tag soft">{actionSummary(p)}</span>
          </div>

          <p class={['mt-chan-state', st.tone === 'ok' ? 'ok' : st.tone === 'warn' ? 'warn' : '']}>
            <i class="mt-chan-dot" />
            <span>{st.label}{since && `，${since}`}{st.hint && <> · {st.hint}</>}</span>
          </p>

          {p.running && p.url && (
            <p class="mt-conn-where">运行在 <code>{p.url}</code>{p.pid > 0 && <span>进程 {p.pid}</span>}</p>
          )}
          {!p.running && p.canStart && p.command && (
            <p class="mt-conn-where">启动命令 <code>{p.command}</code></p>
          )}

          {actions.length > 0 && (
            <ul class="mt-prog-actions" aria-label="它能做的事">
              {actions.map(a => (
                <li key={a.name} class={actionTone(a)} title={a.description || undefined}>
                  <code>{a.name}</code><span>{riskLabel(a)}</span>
                </li>
              ))}
              {p.actions.length > SHOWN_ACTIONS && <li class="more">还有 {p.actions.length - SHOWN_ACTIONS} 个</li>}
            </ul>
          )}

          {result && <ResultBox result={result} />}

          <footer class="mt-chan-foot">
            {p.running ? (
              <>
                {p.canStart && (
                  <button type="button" class="mt-btn" disabled={locked} onClick={() => { void programs.start(p, true) }}>
                    {busyOn('start', p) ? <LoaderCircle size={14} class="mt-spin" /> : <RefreshCw size={14} />}重新启动
                  </button>
                )}
                <button type="button" class="mt-btn" disabled={locked} onClick={() => { void programs.check(p) }}>
                  {busyOn('check', p) ? <LoaderCircle size={14} class="mt-spin" /> : <Stethoscope size={14} />}检查
                </button>
                <button type="button" class="mt-btn danger" disabled={locked} onClick={() => { void programs.stop(p) }}>
                  {busyOn('stop', p) ? <LoaderCircle size={14} class="mt-spin" /> : <Square size={13} />}停止
                </button>
              </>
            ) : p.canStart && p.enabled ? (
              <button type="button" class="mt-btn primary" disabled={locked} onClick={() => { void programs.start(p) }}>
                {busyOn('start', p) ? <LoaderCircle size={14} class="mt-spin" /> : <Play size={14} />}{busyOn('start', p) ? '正在启动……' : '启动'}
              </button>
            ) : null}
          </footer>
        </article>
      )
    }

    return () => {
      if (!state.loaded) return <div class="mt-empty wide"><LoaderCircle class="mt-spin" size={22} /><span>正在读取……</span></div>
      if (state.error && state.list.length === 0) {
        return (
          <div class="mt-empty wide">
            <Blocks size={30} strokeWidth={1.5} />
            <p>没能读到自建程序</p>
            <span>{state.error}</span>
            <button type="button" class="mt-btn lg" onClick={() => { void programs.load() }}>重试</button>
          </div>
        )
      }
      return (
        <>
          {!state.enabled && (
            <div class="mt-chan-banner bad" role="alert">
              <TriangleAlert size={16} />
              <p>“自建程序”功能被关闭了：下面的程序还能看到，但不能在这里启动、停止或检查。</p>
            </div>
          )}
          <div class="mt-chan-banner">
            <ShieldAlert size={16} />
            <p>{NOTE}</p>
          </div>

          <div class="mt-conn-bar">
            <span class="mt-conn-tally">{headline(state.list)}</span>
            <button type="button" class="mt-btn lg" disabled={state.loading} onClick={() => { void programs.load() }}>
              {state.loading ? <LoaderCircle size={14} class="mt-spin" /> : <RefreshCw size={14} />}刷新
            </button>
          </div>

          {state.list.length === 0 ? (
            <div class="mt-empty wide">
              <Blocks size={30} strokeWidth={1.5} />
              <p>还没有自建程序</p>
              <span>在任务里让助理帮你做一个小程序，做好后会出现在这里。</span>
            </div>
          ) : (
            <div class="mt-cards first">{state.list.map(renderCard)}</div>
          )}
        </>
      )
    }
  },
})

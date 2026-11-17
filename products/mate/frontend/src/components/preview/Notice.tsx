// What a viewer shows while it has no file to draw: still reading, a failure, or a file it will not open.
import { defineComponent, type PropType, type VNode } from 'vue'
import { AlertCircle, FileQuestion, Loader2 } from 'lucide-vue-next'
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'
import type { Loaded } from '../../state/useFileData'

export const Notice = defineComponent({
  name: 'PvNotice',
  props: {
    kind: { type: String as PropType<'loading' | 'error' | 'info'>, default: 'info' },
    text: { type: String, required: true },
    detail: { type: String, default: '' },
    /** The renderer's own words for what went wrong: for whoever has to fix it, so it stays behind a click. */
    technical: { type: String, default: '' },
  },
  setup(props, { slots }) {
    return () => (
      <div class={['mt-pv-notice', props.kind]} role={props.kind === 'error' ? 'alert' : 'status'}>
        {props.kind === 'loading' ? <Loader2 class="mt-pv-spin" size={20} /> : props.kind === 'error' ? <AlertCircle size={22} /> : <FileQuestion size={22} />}
        <p>{props.text}</p>
        {props.detail && <span>{props.detail}</span>}
        {slots.default?.()}
        {props.technical && (
          <details class="mt-pv-tech">
            <summary>技术详情</summary>
            <code>{props.technical}</code>
          </details>
        )}
      </div>
    )
  },
})

/** The way out of every notice: the file itself, to open in the program made for it. */
export function downloadAction(r: ArtifactRecord): VNode {
  return <a class="mt-btn primary" href={r.url} download={r.name} target="_blank" rel="noopener">下载文件</a>
}

/** A file a renderer threw on: a plain reason and the download, with the renderer's message tucked away.
 * `what` names the kind of file and carries its own leading space when it starts with Latin letters (" Word 文档"). */
export function failedNotice(r: ArtifactRecord, text: string, what: string, message: string): VNode {
  const broken = /zip|central directory|corrupt|invalid|malformed|unexpected|not a valid|end of data/i.test(message)
  const reason = broken ? `文件可能已损坏，或者不是有效的${what}。` : `这个${what}里有预览处理不了的内容。`
  return <Notice kind="error" text={text} detail={`${reason}可以下载后用 Office 或 WPS 打开。`} technical={message}>{downloadAction(r)}</Notice>
}

/** Draws `view` once the file is read; until then, the notice for reading it or for the failure. */
export function whenReady<T>(file: Loaded<T>, record: ArtifactRecord, view: (value: T) => VNode): VNode {
  if (file.state === 'loading') return <Notice kind="loading" text="正在打开…" />
  if (file.state === 'error') return <Notice kind="error" text="没能打开这个文件" detail={file.message}>{downloadAction(record)}</Notice>
  return view(file.value)
}

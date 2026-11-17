// Reads the file a preview shows from the same-origin URL its record carries (the copy the task delivered).
// One read per file; a read in flight is dropped when the file changes or the viewer goes away.
import { computed, onBeforeUnmount, shallowRef, watch, type ComputedRef, type Ref } from 'vue'
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'
import { decodeText, mimeOf } from '../models/previewModel'

export type Loaded<T> = { state: 'loading' } | { state: 'ready'; value: T } | { state: 'error'; message: string }

function explain(e: unknown): string {
  const text = String((e as Error)?.message || e)
  return /failed to fetch|networkerror/i.test(text) ? '读取文件失败，请检查连接后重试' : text
}

/** The bytes of the delivered file. */
export function useFileBytes(record: () => ArtifactRecord): Ref<Loaded<ArrayBuffer>> {
  const data = shallowRef<Loaded<ArrayBuffer>>({ state: 'loading' })
  let seq = 0
  let abort: AbortController | null = null

  const load = async () => {
    const mine = ++seq
    abort?.abort()
    const ctl = (abort = new AbortController())
    data.value = { state: 'loading' }
    try {
      const res = await fetch(record().url, { signal: ctl.signal })
      if (!res.ok) throw new Error(res.status === 404 ? '这个文件已经不在交付目录里了' : `读取失败（${res.status}）`)
      const buf = await res.arrayBuffer()
      if (mine === seq) data.value = { state: 'ready', value: buf }
    } catch (e) {
      if (mine === seq && (e as Error)?.name !== 'AbortError') data.value = { state: 'error', message: explain(e) }
    }
  }

  watch(() => `${record().id}|${record().url}`, () => { void load() }, { immediate: true })
  onBeforeUnmount(() => { seq++; abort?.abort() })
  return data
}

/** The file read as text (UTF-8, or the Chinese ANSI code page when it is not valid UTF-8). */
export function useFileText(record: () => ArtifactRecord): ComputedRef<Loaded<string>> {
  const bytes = useFileBytes(record)
  return computed<Loaded<string>>(() => {
    const b = bytes.value
    if (b.state === 'ready') return { state: 'ready', value: decodeText(new Uint8Array(b.value)) }
    return b
  })
}

/** A blob: URL for the file with its real media type, so the browser shows it inline (images, PDF, audio, video). */
export function useBlobUrl(record: () => ArtifactRecord): Ref<Loaded<string>> {
  const bytes = useFileBytes(record)
  const out = shallowRef<Loaded<string>>({ state: 'loading' })
  let url = ''
  const revoke = () => {
    if (url) URL.revokeObjectURL(url)
    url = ''
  }
  watch(bytes, b => {
    revoke()
    if (b.state !== 'ready') {
      out.value = b
      return
    }
    url = URL.createObjectURL(new Blob([b.value], { type: mimeOf(record().name) }))
    out.value = { state: 'ready', value: url }
  }, { immediate: true })
  onBeforeUnmount(revoke)
  return out
}

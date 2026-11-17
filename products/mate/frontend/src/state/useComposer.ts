// The message being written: text, attached files and images. One draft for the whole window (a
// module singleton), so the home screen's big input and the task page's input are the same
// thing and a case card can fill it from anywhere.
import { reactive } from 'vue'
import { wailsCall } from '@agentgo/shared/wails'
import { notify } from '@agentgo/shared/ui/notify'
import { dropNotice, isImagePath, locateDroppedFile, type NativeDroppedPath } from '@agentgo/features/chat/droppedFiles'
import type { StarterCase } from '../product'

export interface AttachedFile {
  path: string
  name: string
  isDir: boolean
}

const draft = reactive({
  text: '',
  files: [] as AttachedFile[],
  images: [] as string[],
  /** What the case the user picked says it needs, until it is satisfied or the draft is cleared. */
  need: '' as '' | 'file' | 'folder',
  /** Bumped to ask whichever composer is on screen to take focus. */
  focusTick: 0,
  /** Attachments still being located / uploaded. */
  busy: 0,
})

const baseName = (p: string) => p.replace(/\\/g, '/').split('/').filter(Boolean).pop() || p
// Paths are kept with forward slashes, like the shared chat does, so @mentions read the same.
const normalize = (p: string) => p.trim().replace(/\\/g, '/').replace(/^@+/, '')

function addPath(raw: string, isDir = false) {
  const path = normalize(String(raw || ''))
  if (!path) return
  const key = path.toLowerCase()
  if (draft.files.some(f => f.path.toLowerCase() === key)) return
  draft.files.push({ path, name: baseName(path), isDir })
}

function attachImage(file: File): Promise<void> {
  return new Promise(resolve => {
    draft.busy++
    const done = () => { draft.busy--; resolve() }
    const reader = new FileReader()
    reader.onerror = done
    reader.onload = async () => {
      try {
        const dataUrl = String(reader.result || '')
        const comma = dataUrl.indexOf(',')
        if (comma < 0) return
        const url = await wailsCall('UploadAttachment', dataUrl.slice(comma + 1), file.type)
        if (typeof url === 'string' && url) draft.images.push(url)
      } catch (e) {
        notify.error(`上传图片失败：${(e as Error)?.message || e}`)
      } finally {
        done()
      }
    }
    reader.readAsDataURL(file)
  })
}

/** A file from a picker, a paste or a browser drop: find its real path (or copy it into the workspace). */
async function attachFile(file: File & { path?: string }): Promise<void> {
  if (file.type && file.type.startsWith('image/')) return attachImage(file)
  draft.busy++
  // A miss searches the usual folders for a few seconds: say so instead of staying silent.
  const slow = setTimeout(() => notify.info(`正在查找「${file.name}」在电脑上的位置…`), 800)
  try {
    const located = await locateDroppedFile(file)
    addPath(located.path, false)
    const n = dropNotice(file.name, located)
    notify[n.level](n.text)
  } catch (e) {
    notify.error((e as Error)?.message || `无法添加「${file.name}」`)
  } finally {
    clearTimeout(slow)
    draft.busy--
  }
}

/** Paths the desktop host resolved for files dropped on the window. Images go the DOM way. */
function addNative(items: NativeDroppedPath[]) {
  for (const it of items) {
    if (!it.is_dir && isImagePath(it.path)) continue
    addPath(it.path, Boolean(it.is_dir))
  }
  draft.focusTick++
}

function fillCase(c: StarterCase) {
  draft.text = c.prompt
  draft.need = c.needs
  draft.focusTick++
}

/** Put some words in the box for the person to finish (an expert's example, "use this skill"). */
function fillText(text: string) {
  draft.text = text
  draft.need = ''
  draft.focusTick++
}

function clear() {
  draft.text = ''
  draft.files = []
  draft.images = []
  draft.need = ''
}

// What was typed but not sent in screens the user has left: by session id, '' for the home screen.
// The input box is one shared draft, so without this a half-written message would follow the user
// from one task into another.
interface ParkedDraft {
  text: string
  files: AttachedFile[]
  images: string[]
  need: '' | 'file' | 'folder'
}
const parked = new Map<string, ParkedDraft>()

/** Leaving the screen `key` (a session id, '' for home): set its unsent draft aside and empty the box. */
function park(key: string) {
  if (draft.text.trim() || draft.files.length || draft.images.length) {
    parked.set(key, { text: draft.text, files: draft.files, images: draft.images, need: draft.need })
  } else {
    parked.delete(key)
  }
  clear()
}

/** Arriving at `key`: bring back what was set aside there. Taking it out of the map means a message that was
 *  sent in the meantime cannot come back later. */
function restore(key: string) {
  const back = parked.get(key)
  parked.delete(key)
  if (!back) return
  draft.text = back.text
  draft.files = back.files
  draft.images = back.images
  draft.need = back.need
}

/** The screen `key` is gone (its task was deleted): its draft goes with it. */
function drop(key: string) {
  parked.delete(key)
}

export function useComposer() {
  return {
    draft,
    addPath,
    attachFile,
    addNative,
    fillCase,
    fillText,
    clear,
    park,
    restore,
    drop,
    removeFile: (path: string) => { draft.files = draft.files.filter(f => f.path !== path) },
    removeImage: (url: string) => { draft.images = draft.images.filter(u => u !== url) },
    clearAttachments: () => { draft.files = []; draft.images = [] },
    focus: () => { draft.focusTick++ },
  }
}

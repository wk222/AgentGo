// Dropping files onto the window. Same rules as the shared chat: in the desktop window the host
// resolves real paths itself (watchNativeFileDrops); in a browser the page works the path out from
// the File. Folders only work in the desktop window, since a browser never learns their location.
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { notify } from '@agentgo/shared/ui/notify'
import { nativeFileDropEnabled, watchNativeFileDrops } from '@agentgo/features/chat/droppedFiles'
import { useComposer } from './useComposer'

const isExternalFileDrag = (e: DragEvent) => Array.from(e.dataTransfer?.types || []).includes('Files')

export function useFileDrop() {
  const composer = useComposer()
  const dragging = ref(false)
  let depth = 0
  let stopNative: (() => void) | null = null
  let disposed = false

  const reset = () => { depth = 0; dragging.value = false }

  const onDragenter = (e: DragEvent) => {
    if (!isExternalFileDrag(e)) return
    e.preventDefault()
    depth++
    dragging.value = true
  }

  const onDragover = (e: DragEvent) => {
    if (!isExternalFileDrag(e)) return
    e.preventDefault()
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy'
    dragging.value = true
  }

  const onDragleave = (e: DragEvent) => {
    if (!dragging.value) return
    e.preventDefault()
    depth = Math.max(0, depth - 1)
    if (depth === 0) dragging.value = false
  }

  const onDrop = (e: DragEvent) => {
    if (!isExternalFileDrag(e) && !dragging.value) return
    e.preventDefault()
    reset()
    const dt = e.dataTransfer
    if (!dt) return
    // In the desktop window the Wails runtime listens further up and turns a file drop into real
    // paths, so it has to see this event; in a browser nothing above us wants it.
    const native = nativeFileDropEnabled() && Array.from(dt.types || []).includes('Files')
    if (!native) e.stopPropagation()

    // dt.items is only readable during the event, so note which entries are folders now.
    const isFolder = Array.from(dt.items || []).map(it => it.kind === 'file' && Boolean(it.webkitGetAsEntry?.()?.isDirectory))
    Array.from(dt.files || []).forEach((file, i) => {
      const image = Boolean(file.type && file.type.startsWith('image/'))
      if (native && !image) return // real paths arrive through watchNativeFileDrops
      if (isFolder[i]) {
        notify.info(`「${file.name}」是文件夹，浏览器拿不到它的位置：请用输入框下方的文件夹按钮切换工作文件夹`)
        return
      }
      void composer.attachFile(file as File & { path?: string })
    })
    composer.focus()
  }

  onMounted(async () => {
    const off = await watchNativeFileDrops(items => composer.addNative(items))
    if (disposed) off()
    else stopNative = off
  })

  onBeforeUnmount(() => {
    disposed = true
    stopNative?.()
  })

  return { dragging, handlers: { onDragenter, onDragover, onDragleave, onDrop } }
}

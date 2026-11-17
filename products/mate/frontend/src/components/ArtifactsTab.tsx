// Right panel, "产物": the files the task delivered, and the changes it made in the working folder
// (keep or undo each, or all of them).
import { defineComponent, ref, type PropType } from 'vue'
import { FileOutput } from 'lucide-vue-next'
import { wailsCall } from '@agentgo/shared/wails'
import { copyToClipboard } from '@agentgo/shared/clipboard'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { artifactBadge, artifactDownloadable } from '@agentgo/features/chat/artifactModel'
import { formatBytes } from '@agentgo/features/settings/usageModel'
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'
import type { WorkspaceReviewChange } from '@agentgo/features/workspace/types'
import { fileKind } from '../models/artifactsModel'
import { previewKind } from '../models/previewModel'
import { useMate } from '../state/useMate'
import type { Outputs } from '../state/useOutputs'

const CHANGE_LABEL: Record<WorkspaceReviewChange['status'], string> = { added: '新增', modified: '修改', deleted: '删除' }

export default defineComponent({
  name: 'MateArtifacts',
  props: {
    outputs: { type: Object as PropType<Outputs>, required: true },
  },
  setup(props) {
    const ctx = useChatContext()
    const mate = useMate()
    const busy = ref('')

    // Runs one IPC call that returns { success, error }, reports a failure, and reloads either way.
    const act = async (key: string, call: () => Promise<{ success?: boolean; error?: string } | undefined>, failure: string) => {
      if (busy.value) return
      busy.value = key
      try {
        const r = await call()
        if (r?.success === false) notify.error(String(r.error || failure))
      } catch (e) {
        notify.error(`${failure}：${(e as Error)?.message || e}`)
      } finally {
        busy.value = ''
        await props.outputs.refresh()
      }
    }

    const copyPath = async (r: ArtifactRecord) => {
      if (await copyToClipboard(r.path)) notify.success('已复制路径')
      else notify.error('复制失败')
    }
    const removeArtifact = (r: ArtifactRecord) =>
      act(`rm:${r.id}`, () => wailsCall('RemoveArtifact', ctx.sessionId, r.id), '移除失败')

    const keep = (c: WorkspaceReviewChange) =>
      act(`keep:${c.path}`, () => wailsCall('AcceptWorkspaceReviewFile', ctx.sessionId, c.path), '保留失败')
    const undo = async (c: WorkspaceReviewChange) => {
      const ok = await confirmDialog(`撤销后，「${c.name}」会恢复成任务修改之前的样子。`, { title: '撤销这处修改', okText: '撤销', danger: true })
      if (ok) await act(`undo:${c.path}`, () => wailsCall('RejectWorkspaceReviewFile', ctx.sessionId, c.path), '撤销失败')
    }
    const keepAll = () => act('keep-all', () => wailsCall('AcceptAllWorkspaceReview', ctx.sessionId), '保留失败')
    const undoAll = async () => {
      const ok = await confirmDialog('撤销后，这个任务改过的文件都会恢复成修改之前的样子。', { title: '撤销全部修改', okText: '全部撤销', danger: true })
      if (ok) await act('undo-all', () => wailsCall('RejectAllWorkspaceReview', ctx.sessionId), '撤销失败')
    }

    const renderArtifact = (r: ArtifactRecord) => {
      const kind = fileKind(r.name)
      const gone = r.status === 'removed'
      const viewable = !gone && previewKind(r.name) !== 'none'
      // The card opens the preview; its own buttons keep doing what they say.
      const open = (e: MouseEvent) => {
        if (viewable && !(e.target as HTMLElement).closest('a, button')) mate.openPreview(r)
      }
      return (
        <li key={r.id} class={['mt-art', gone && 'gone', viewable && 'viewable']} onClick={open}>
          <span class={['mt-ftype', kind.kind]} aria-hidden="true">{kind.label}</span>
          <div class="mt-art-main">
            <strong class="mt-art-name" title={r.path}>{r.title || r.name}</strong>
            <span class="mt-art-meta">
              {r.title && r.title !== r.name ? `${r.name} · ` : ''}{formatBytes(r.size)} · {artifactBadge(r)}
            </span>
            <div class="mt-art-actions">
              {viewable && <button type="button" class="mt-btn primary" onClick={() => mate.openPreview(r)}>预览</button>}
              {!gone && artifactDownloadable(r) && (
                <a class={['mt-btn', !viewable && 'primary']} href={r.url} download={r.name} target="_blank" rel="noopener">下载</a>
              )}
              <button type="button" class="mt-btn" title={r.path} onClick={() => { void copyPath(r) }}>复制路径</button>
              {!gone && (
                <button type="button" class="mt-btn danger" disabled={busy.value !== ''} onClick={() => { void removeArtifact(r) }}>移除</button>
              )}
            </div>
          </div>
        </li>
      )
    }

    const renderChange = (c: WorkspaceReviewChange) => (
      <li key={c.path} class="mt-change">
        <span class={['mt-change-tag', c.status]}>{CHANGE_LABEL[c.status]}</span>
        <div class="mt-art-main">
          <strong class="mt-art-name" title={c.path}>{c.name}</strong>
          <span class="mt-art-meta">{c.reviewable ? c.path : (c.reason || '这类文件不能逐个撤销')}</span>
        </div>
        {c.reviewable && (
          <div class="mt-change-actions">
            <button type="button" class="mt-btn" disabled={busy.value !== ''} onClick={() => { void keep(c) }}>保留</button>
            <button type="button" class="mt-btn danger" disabled={busy.value !== ''} onClick={() => { void undo(c) }}>撤销</button>
          </div>
        )}
      </li>
    )

    return () => {
      const { artifacts, changes, reviewActive } = props.outputs
      const showChanges = reviewActive.value && changes.value.length > 0
      if (artifacts.value.length === 0 && !showChanges) {
        return (
          <div class="mt-empty">
            <FileOutput size={28} />
            <p>任务产生的文件会出现在这里</p>
            <span>生成的 Word、Excel、PPT 等交付后，可以在这里下载或查看。</span>
          </div>
        )
      }
      return (
        <div class="mt-art-wrap">
          {artifacts.value.length > 0 && (
            <section>
              <h3 class="mt-sec">交付的文件<em>{artifacts.value.length}</em></h3>
              <ul class="mt-list">{artifacts.value.map(renderArtifact)}</ul>
            </section>
          )}
          {showChanges && (
            <section>
              <h3 class="mt-sec">
                文件改动<em>{changes.value.length}</em>
                <span class="mt-sec-actions">
                  <button type="button" class="mt-link" disabled={busy.value !== ''} onClick={() => { void keepAll() }}>全部保留</button>
                  <button type="button" class="mt-link danger" disabled={busy.value !== ''} onClick={() => { void undoAll() }}>全部撤销</button>
                </span>
              </h3>
              <ul class="mt-list">{changes.value.map(renderChange)}</ul>
            </section>
          )}
        </div>
      )
    }
  },
})

// What the open task has produced: files it delivered and files it changed in the working folder.
// One instance lives in the right panel; it reloads when the task changes or a turn ends.
import { computed, ref, watch } from 'vue'
import { wailsCall } from '@agentgo/shared/wails'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { parseArtifact } from '@agentgo/features/chat/artifactModel'
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'
import type { WorkspaceReviewChange } from '@agentgo/features/workspace/types'
import { collectArtifacts, mergeArtifacts } from '../models/artifactsModel'

export function useOutputs() {
  const ctx = useChatContext()
  const live = ref<ArtifactRecord[]>([])
  const changes = ref<WorkspaceReviewChange[]>([])
  const reviewActive = ref(false)
  const loading = ref(false)
  let seq = 0

  const fromChat = computed(() => collectArtifacts(ctx.messages, parseArtifact))
  const artifacts = computed(() => mergeArtifacts(live.value, fromChat.value))

  async function refresh() {
    const sid = ctx.sessionId
    const mine = ++seq
    if (!sid) {
      live.value = []
      changes.value = []
      reviewActive.value = false
      loading.value = false
      return
    }
    loading.value = true
    try {
      const [a, r] = await Promise.all([
        wailsCall('ListSessionArtifacts', sid).catch(() => null),
        wailsCall('ListWorkspaceReview', sid).catch(() => null),
      ])
      if (mine !== seq) return // a newer request is on its way
      live.value = (a?.artifacts as ArtifactRecord[] | undefined) || []
      reviewActive.value = r?.active === true
      changes.value = (r?.changes as WorkspaceReviewChange[] | undefined) || []
    } finally {
      if (mine === seq) loading.value = false
    }
  }

  // A turn ending (sending -> false) is when new files and changes are settled.
  watch(() => [ctx.sessionId, ctx.sending, fromChat.value.length] as const, () => { void refresh() }, { immediate: true })

  return { artifacts, changes, reviewActive, loading, refresh }
}

export type Outputs = ReturnType<typeof useOutputs>

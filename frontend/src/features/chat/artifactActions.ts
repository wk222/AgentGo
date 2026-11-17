// A host can let the person open a delivered file in a viewer of its own (Mate's right panel). Without a
// provider the delivered-file card keeps download, copy path and remove, which is what AgentGo's own UI shows.
import { inject, provide } from 'vue'
import type { ArtifactRecord } from '../../shared/ipc/types'

export interface ArtifactViewer {
  /** Whether the viewer can show this file at all. */
  canOpen: (record: ArtifactRecord) => boolean
  open: (record: ArtifactRecord) => void
}

const KEY = Symbol('agentgo.artifactViewer')

export function provideArtifactViewer(viewer: ArtifactViewer): void {
  provide(KEY, viewer)
}

export function useArtifactViewer(): ArtifactViewer | null {
  return inject<ArtifactViewer | null>(KEY, null)
}

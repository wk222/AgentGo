/// <reference types="vite/client" />
import type { Component } from 'vue'

// Optional, locally injected settings extensions. Files named *.private.tsx are
// never committed; a public checkout simply has none and the UI hides the slot.
export interface PrivateExtensionMeta {
  pluginId: string
  label: string
  summary: string
  buildHint?: string
}

export interface PrivateExtensionEntry {
  meta?: PrivateExtensionMeta
  Card?: new () => { $props: { onConnected: () => void } }
}

interface PrivateSettingsModule {
  default?: Component
  providerLabel?: (apiBase: string, model: string) => string | undefined
  extensionMeta?: PrivateExtensionMeta
}

const loaded = Object.values(
  import.meta.glob<PrivateSettingsModule>('./*.private.tsx', { eager: true }),
)

export const PrivateAccountCard = (loaded.find(m => m.default)?.default ?? null) as (new () => { $props: { onConnected: () => void } }) | null

export const privateExtensions: PrivateExtensionEntry[] = loaded
  .filter(m => m.default || m.extensionMeta)
  .map(m => ({
    meta: m.extensionMeta,
    Card: m.default as PrivateExtensionEntry['Card'],
  }))

export const privatePluginIds: ReadonlySet<string> = new Set(
  privateExtensions.map(e => e.meta?.pluginId).filter((id): id is string => Boolean(id)),
)

export const privateExtensionMetaMap: ReadonlyMap<string, PrivateExtensionMeta> = new Map(
  privateExtensions
    .filter((e): e is PrivateExtensionEntry & { meta: PrivateExtensionMeta } => Boolean(e.meta?.pluginId))
    .map(e => [e.meta.pluginId, e.meta]),
)

export function privateProviderLabel(apiBase: string, model: string): string | undefined {
  for (const m of loaded) {
    const label = m.providerLabel?.(apiBase, model)
    if (label) return label
  }
  return undefined
}

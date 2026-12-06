// product.json is the one description of the product. The Go side validates it at start-up
// (products/mate/mate.go); the UI reads it at build time instead of asking the host.
import raw from '../../product.json'

/** readOnly: the engine offers no tool that changes a file or runs a command in this mode (a planning mode). */
export interface Mode { id: string; label: string; hint: string; profile: string; canvas: string; readOnly?: boolean }
export interface Permission { id: 'strict' | 'balanced' | 'open'; label: string; hint: string }
export interface StarterCase {
  id: string
  icon: string
  title: string
  desc: string
  needs: '' | 'file' | 'folder'
  prompt: string
}
export interface Scene { id: string; label: string; title: string; subtitle: string; cases: StarterCase[] }
/** Which of the engine's skills (or experts) this product leaves out, and a readable name and line for the skills it keeps (see Catalog in mate.go). */
export interface Catalog { hide: string[]; labels?: { id: string; name: string; summary: string }[] }

export interface Product {
  codeName: string
  productName: string
  tagline: string
  dataFolderName: string
  brand: { accent: string; mark: string; palette: 'paper' | 'harbor' | 'sage' | 'neutral' }
  home: { greeting: string; placeholder: string; disclaimer: string }
  modes: Mode[]
  permissions: Permission[]
  defaults: { mode: string; permission: string; scene: string }
  features: Record<string, boolean>
  skills: Catalog
  experts: Catalog
  scenes: Scene[]
}

export const product = raw as unknown as Product

export const modeById = (id: string): Mode => product.modes.find(m => m.id === id) ?? product.modes[0]
export const permissionById = (id: string): Permission => product.permissions.find(p => p.id === id) ?? product.permissions[0]
export const sceneById = (id: string): Scene => product.scenes.find(s => s.id === id) ?? product.scenes[0]
export const featureOn = (name: string): boolean => product.features[name] === true

/** The mode whose engine preset (profile + canvas) matches, or undefined for a combination the menu does not offer. */
export const modeForPreset = (profile: string, canvas: string): Mode | undefined =>
  product.modes.find(m => m.profile === profile && m.canvas === canvas)

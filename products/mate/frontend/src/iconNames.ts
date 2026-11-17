// The icons product.json may name for a starter case. Kept free of imports so a test can check
// product.json against it; icons.ts maps every name to its component.
export const CASE_ICON_NAMES = [
  'FileText',
  'NotebookPen',
  'Presentation',
  'Mail',
  'Table2',
  'ChartColumn',
  'GitCompare',
  'Sigma',
  'Search',
  'Scale',
  'BookOpen',
  'FolderTree',
] as const

export type CaseIconName = (typeof CASE_ICON_NAMES)[number]

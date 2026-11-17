import { BookOpen, ChartColumn, FileText, FolderTree, GitCompare, Mail, NotebookPen, Presentation, Scale, Search, Sigma, Table2 } from 'lucide-vue-next'
import type { CaseIconName } from './iconNames'

type Icon = typeof FileText

// Typed as a full Record so adding a name to CASE_ICON_NAMES without an icon here fails the typecheck.
const registry: Record<CaseIconName, Icon> = {
  FileText, NotebookPen, Presentation, Mail, Table2, ChartColumn, GitCompare, Sigma, Search, Scale, BookOpen, FolderTree,
}

export function caseIcon(name: string): Icon {
  return registry[name as CaseIconName] ?? FileText
}

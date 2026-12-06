import { ResourceTile, tileColor, type ResourceTileProps, type TileColor } from '@devxpro/mcp-gatekeeper-ui'
import { Blocks, NotebookPen, type LucideIcon } from 'lucide-react'

/** moduleLook picks a module's glyph and tile colour by its id (DESIGN.md §3.6). */
function moduleLook(id: string): { icon: LucideIcon; color: TileColor } {
  if (id === 'hello' || id === 'notes') return { icon: NotebookPen, color: 'orange' }
  return { icon: Blocks, color: tileColor(id) }
}

/** ModuleTile is a module's icon: 30 px in rows, 44 px in lists, 64 px in headers (the package's ResourceTile). */
export function ModuleTile(p: ResourceTileProps) {
  return <ResourceTile {...p} {...moduleLook(p.id)} />
}

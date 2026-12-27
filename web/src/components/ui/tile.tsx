import { cn, ResourceTile, seg, type ResourceTileProps } from '@devxpro/mcp-gatekeeper-ui'
import { Layers } from 'lucide-react'
import { useState } from 'react'
import { BUNDLE_ID } from '@/lib/bundle'
import { useModuleIcons } from '@/lib/queries'

/** The package tile's sizes and corner radii (ResourceTile), for a module's own icon and the placeholder. */
const BOX = {
  sm: 'size-[30px] rounded-sm',
  md: 'size-11 rounded-md',
  lg: 'size-16 rounded-lg',
} as const

/** The short content hash of GET /api/account/icons, which the icon's URL carries. */
const HASH = /^[0-9a-f]{16}$/

/**
 * ModuleTile is a module's icon: 30 px in rows, 44 px in lists, 64 px in headers (DESIGN.md §3.1). A module that ships
 * an icon.png shows it, with the corners rounded and a hairline edge so that a white icon keeps its shape on a white
 * card; any other module shows the package's ResourceTile, blocks on a colour picked from its id. While the list of
 * icons loads, a plain tile of the same size stands in, so the blocks do not flash before an icon.
 */
export function ModuleTile({ id, size = 'md', className }: ResourceTileProps) {
  const icons = useModuleIcons()
  const [broken, setBroken] = useState<string>()
  const hash = icons.data?.[id]
  // The bundle ("all") is no module: a stack of services on a colour no module tile uses (the token --tile-purple).
  if (id === BUNDLE_ID) {
    return (
      <span aria-hidden className={cn('inline-flex shrink-0 items-center justify-center bg-tile-purple text-white', BOX[size], className)}>
        <Layers className={size === 'sm' ? 'size-[18px]' : size === 'md' ? 'size-[26px]' : 'size-9'} strokeWidth={size === 'lg' ? 1.75 : 2} />
      </span>
    )
  }
  if (icons.isPending) {
    return <span aria-hidden data-tile="loading" className={cn('inline-block shrink-0 bg-fill', BOX[size], className)} />
  }
  if (!hash || !HASH.test(hash) || broken === hash) return <ResourceTile id={id} size={size} className={className} />
  return (
    <img
      alt=""
      src={`/api/account/icons/${seg(id)}?v=${hash}`}
      draggable={false}
      onError={() => setBroken(hash)}
      className={cn('shrink-0 object-cover outline-1 -outline-offset-1 outline-black/10 dark:outline-white/15', BOX[size], className)}
    />
  )
}

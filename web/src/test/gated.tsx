import { Screen } from '@devxpro/mcp-gatekeeper-ui'
import type { ComponentType } from 'react'
import { useLocation } from 'react-router'
import { routes } from '@/routes'

/** Gated is a page of the app behind its gate, with what its route names it draws from. */
export function Gated({ path, page: Page, Skeleton }: { path: string; page: ComponentType; Skeleton?: ComponentType }) {
  const { pathname } = useLocation()
  const route = routes.find((r) => r.path === path)
  if (!route) throw new Error(`no route ${path}`)
  return (
    <Screen key={pathname} handle={{ ...route.handle, ...(Skeleton && { Skeleton }) }}>
      <Page />
    </Screen>
  )
}

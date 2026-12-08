import { api, DEFAULT_TABS, GatekeeperApp, useAccount, type ConnectSlots, type Me, type PageHandle, type TabDef } from '@devxpro/mcp-gatekeeper-ui'
import { useQuery } from '@tanstack/react-query'
import { ShieldHalf } from 'lucide-react'
import type { RouteObject } from 'react-router'
import { ModuleTile } from '@/components/ui/tile'
import { InstallModule, ServiceDetail, ServiceEnd, ServiceSetup, ServiceStatus } from '@/features/connect/slots'
import { adminBadge } from '@/lib/alerts'
import { readAppLinks } from '@/lib/applinks'
import { qk, useAlerts } from '@/lib/queries'
import { isPersonal, serviceCards } from '@/lib/setup'
import { serviceLook } from '@/lib/status'
import type { AccountModule, AdminModule, FHAccount } from '@/lib/types'
import type * as AdminRoutesModule from '@/features/admin/routes'

// Family Hub on the gatekeeper's UI package, which owns the routes of docs/DESIGN.md (DESIGN.md §2.2), the shell
// and the shared screens. Family Hub adds the superadmin's tab and pages, a family's modules as the services of
// /connect with their status, setup and switch (and «Выйти» of a personal one the viewer can only leave), and the tab
// badges.

type AdminRoutes = typeof AdminRoutesModule

/** admin loads one of the superadmin's pages lazily. */
const admin = (path: string, name: keyof AdminRoutes, handle: PageHandle): RouteObject => ({
  path,
  handle,
  lazy: async () => ({ Component: (await import('@/features/admin/routes'))[name] }),
})

const tabs: TabDef[] = [...DEFAULT_TABS, { id: 'admin', root: '/admin', icon: ShieldHalf, label: 'tab.admin', superadmin: true }]

const routes: RouteObject[] = [
  admin('admin', 'AdminHome', { page: 'admin', tab: 'admin', depth: 0 }),
  admin('admin/deploy', 'AdminDeploy', { page: 'admin/deploy', tab: 'admin', depth: 1 }),
  admin('admin/modules/:id', 'AdminModule', { page: 'admin/module', tab: 'admin', depth: 1 }),
  admin('admin/allowlist', 'AdminAllowlist', { page: 'admin/allowlist', tab: 'admin', depth: 1 }),
  admin('admin/audit', 'AdminAudit', { page: 'admin/audit', tab: 'admin', depth: 1 }),
  admin('admin/alerts', 'AdminAlerts', { page: 'admin/alerts', tab: 'admin', depth: 1 }),
]

// The iPhone app's settings, from the meta tags the hub writes into index.html; none without the app (and in the mock
// build), and then the package shows nothing about an app.
const appLinks = readAppLinks()

const connect: ConnectSlots = {
  Badge: ServiceStatus,
  Note: ServiceDetail,
  BodyEnd: ServiceSetup,
  End: ServiceEnd,
  // A member cannot set a family's service up: the footnote says so instead of the usual hint. A personal setup is
  // everyone's own.
  hintKey: (m, owner) =>
    !isPersonal(m as AccountModule) && serviceLook(m as AccountModule) === 'setup' && !owner ? 'connect.not_configured.member' : undefined,
  empty: (me) => (me?.person.superadmin ? { textKey: 'connect.empty.admin', action: <InstallModule /> } : undefined),
  // A family has many services: each card shows its header and status, and opens on a tap (/connect#<id> opens one).
  collapsible: true,
}

/** useBadges marks Сервисы when a service needs the owner or is unwell, and Управление when a module failed or an
 * admin alert is active. A personal setup has no family-wide "configured": such a service marks it only when down. */
function useBadges(me: Me) {
  const account = useAccount<FHAccount>()
  const modules = useQuery({
    queryKey: qk.adminModules,
    queryFn: async () => (await api.get<AdminModule[] | null>('/admin/modules')) ?? [],
    enabled: me.person.superadmin,
  })
  const alerts = useAlerts(me.person.superadmin)
  const owner = me.person.role === 'owner'
  return {
    connect: (account.data?.modules ?? []).some(
      (m) => m.enabled && (isPersonal(m) ? !m.healthy : (owner && !m.configured) || (m.configured && !m.healthy)),
    ),
    admin: adminBadge(modules.data, alerts.data),
  }
}

export function App() {
  return (
    <GatekeeperApp
      tabs={tabs}
      routes={routes}
      resources={(a) => serviceCards(a as FHAccount)}
      ResourceTile={ModuleTile}
      useBadges={useBadges}
      connect={connect}
      setupDoneTo="/admin"
      {...(appLinks && { appLinks })}
    />
  )
}

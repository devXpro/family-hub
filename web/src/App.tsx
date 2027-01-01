import { DEFAULT_TABS, GatekeeperApp, i18n, useAccount, useLang, useNow, type Account, type ConnectSlots, type ConsentSlots, type Me, type TabDef } from '@devxpro/mcp-gatekeeper-ui'
import { ShieldHalf } from 'lucide-react'
import { useCallback, useMemo } from 'react'
import { ModuleTile } from '@/components/ui/tile'
import { CardBadge, CardBodyEnd, CardBodyStart, CardEnd, CardNote, GroupTile } from '@/features/connect/bundle'
import { InstallModule } from '@/features/connect/slots'
import { ConfirmsSection } from '@/features/confirms/ConfirmsSection'
import { NotifySection } from '@/features/notify/NotifySection'
import { adminBadge } from '@/lib/alerts'
import { readAppLinks } from '@/lib/applinks'
import { bundleResourceName, useBundleDescription, useBundleExtra } from '@/lib/bundle'
import { openConfirms } from '@/lib/confirms'
import { personColorOf } from '@/lib/people'
import { useAdminModules, useAlerts, useConfirms } from '@/lib/queries'
import { isPersonal, serviceCards } from '@/lib/setup'
import { needsAttention, serviceLook } from '@/lib/status'
import { registerTabLabels, tabDefs } from '@/lib/tabs'
import type { AccountModule, FHAccount } from '@/lib/types'
import { publicRoutes, queryClient, reads, routes } from '@/routes'

// Family Hub on the gatekeeper's UI package, which owns the routes of docs/DESIGN.md (DESIGN.md §2.2), the shell
// and the shared screens. Family Hub adds the superadmin's tab and pages, a family's modules as the services of
// /connect with their status, setup and switch (and "Sign out" of a personal one the viewer can only leave), the tab
// badges, a tab for every module that declares one and that the viewer pins (DESIGN.md §8.9) and "Notifications and calls" on "Family" (§8.10).

const tabs: TabDef[] = [...DEFAULT_TABS, { id: 'admin', root: '/admin', icon: ShieldHalf, label: 'tab.admin', superadmin: true }]

// The app's settings (the iPhone app's, and with `android` the Android app's too), from the meta tags the hub writes
// into index.html; none without the app (and in the mock build), and then the package shows nothing about an app.
const appLinks = readAppLinks()

// Exported for its test (App.test.tsx): the gatekeeper's options are what the hub's /connect looks like.
// eslint-disable-next-line react-refresh/only-export-components
export const connect: ConnectSlots = {
  Badge: CardBadge,
  Note: CardNote,
  BodyStart: CardBodyStart,
  BodyEnd: CardBodyEnd,
  End: CardEnd,
  // The card «All in one» (the one connector «Family Hub») after the services, from two services on; its connections
  // are named «Family Hub» wherever they are listed.
  useExtra: useBundleExtra,
  placeholderIntroKey: 'connect.intro.bundle',
  resourceName: bundleResourceName,
  // A member cannot set a family's service up: the footnote says so instead of the usual hint. A personal setup is
  // everyone's own.
  hintKey: (m, owner) =>
    !isPersonal(m as AccountModule) && serviceLook(m as AccountModule) === 'setup' && !owner ? 'connect.not_configured.member' : undefined,
  empty: (me) => (me?.person.superadmin ? { textKey: 'connect.empty.admin', action: <InstallModule /> } : undefined),
  // A family has many services: each card shows its header and status, and opens on a tap (/connect#<id> opens one).
  collapsible: true,
  // Inside a card the connect block (address, assistants, connections) is folded under a summary of who is connected;
  // a connect flow that returns to /connect?connected#<id> opens it.
  collapsibleConnect: true,
}

// Exported for its test, like `connect`. The bundle's consent: a tile for each service's section, a way to the services
// when nothing is ticked, and the hub's own localised sentence under the title (any other resource keeps the server's).
// eslint-disable-next-line react-refresh/only-export-components
export const consent: ConsentSlots = { GroupTile, emptyTo: '/connect#all', Description: useBundleDescription }

/** AccountSections are the hub's own sections of "Family": the confirmations that wait (only while there are any), then
 * "Notifications and calls". */
function AccountSections() {
  return (
    <>
      <ConfirmsSection />
      <NotifySection />
    </>
  )
}

/** useBadges marks "Services" when a service needs the owner or is unwell (lib/status.ts needsAttention), "Admin" when a
 * module failed or an admin alert is active, and "Family" while a confirmation waits for the viewer's answer. */
function useBadges(me: Me) {
  const account = useAccount<FHAccount>()
  const confirms = useConfirms()
  const now = useNow(10_000)
  const modules = useAdminModules(me.person.superadmin)
  const alerts = useAlerts(me.person.superadmin)
  const owner = me.person.role === 'owner'
  return {
    connect: (account.data?.modules ?? []).some((m) => needsAttention(m, owner)),
    admin: adminBadge(modules.data, alerts.data),
    account: openConfirms(confirms.data, now).length > 0,
  }
}

/** useModuleTabs is a tab for every module that is on for the family, declares one and that the viewer pins, with its label in the language
 * the person reads (the manifest's, else English), in the order of the account's modules. */
function useModuleTabs(): TabDef[] {
  const modules = useAccount<FHAccount>().data?.modules
  const lang = useLang()
  return useMemo(() => {
    registerTabLabels(modules ?? [], lang)
    return tabDefs(modules)
  }, [modules, lang])
}

/** home is where "/" leads: the first tab of the bar, which the account names. */
const home = (account: Account) => tabDefs((account as FHAccount).modules)[0]?.root ?? '/connect'

/**
 * usePersonColor is the gatekeeper's avatar slot: a person's colour from the hub's `people_colors` palette indices, the
 * same circle colour as on tabs, in the sessions admin and in the iPhone app.
 */
function usePersonColor() {
  const colors = useAccount<FHAccount>().data?.people_colors
  return useCallback((id: string) => personColorOf(colors, id), [colors])
}

/** In the mock build a page that starts a query it has not named fails its test (tests/oneframe.spec.ts). */
const unnamed = import.meta.env.MODE === 'mock' ? (page: string, key: readonly unknown[]) => console.error(`unnamed read: ${page} ${JSON.stringify(key)}`) : undefined

export function App() {
  return (
    <GatekeeperApp
      tabs={tabs}
      routes={routes}
      publicRoutes={publicRoutes}
      resources={(a) => serviceCards(a as FHAccount, i18n.language)}
      ResourceTile={ModuleTile}
      useBadges={useBadges}
      useTabs={useModuleTabs}
      AccountSection={AccountSections}
      connect={connect}
      consent={consent}
      setupDoneTo="/admin"
      usePersonColor={usePersonColor}
      home={home}
      reads={reads}
      queryClient={queryClient}
      onUnnamedRead={unnamed}
      {...(appLinks && { appLinks })}
    />
  )
}

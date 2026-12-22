// The one connector «Family Hub» (`/mcp/all`) that carries the services a person ticks (DESIGN.md "The bundle"): the
// id its connections have in GET /api/account/connections, and the name they are shown under.

import { i18n, type api, type Connection, type ExtraCard } from '@devxpro/mcp-gatekeeper-ui'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import { useLocation } from 'react-router'
import { fetchBundle, qk } from './queries'
import type { AccountBundle, FHAccount } from './types'

/** BUNDLE_ID is the `resource` of a connection to the bundle. */
export const BUNDLE_ID = 'all'

/** BUNDLE_NAME is how a connection to the bundle is named where it is listed (the server sends none). */
export const BUNDLE_NAME = 'Family Hub'

/** resourceId is the id of the resource a connection is to (the API sends the id; an object with one is accepted too). */
export const resourceId = (c: Pick<Connection, 'resource'>) => (typeof c.resource === 'string' ? c.resource : c.resource.id)

/** nameBundleConnection gives a connection to the bundle its name, and leaves every other connection as it is. */
export function nameBundleConnection(c: Connection): Connection {
  return c.resource === BUNDLE_ID ? { ...c, resource: { id: BUNDLE_ID, name: BUNDLE_NAME } } : c
}

/**
 * nameBundleConnections makes the package name the connections of the bundle. It names a connection by the resource it
 * finds among the application's resources, and the bundle is none of them (it has a card of its own, not a place in
 * that list), but a connection whose resource is an object with a name is named by it. So the list's answer is read
 * once, here, and `resource` becomes that object.
 */
export function nameBundleConnections(client: Pick<typeof api, 'get'>) {
  const get = client.get
  client.get = ((path, opts) =>
    get(path, opts).then((r) => (path === '/account/connections' && Array.isArray(r) ? r.map(nameBundleConnection) : r))) as typeof get
}

/**
 * card is the person's card as the services page reads it. The gatekeeper asks for the extra card with a plain
 * function on every render (`bundleExtra`), which cannot follow a query; useBundleCard keeps this in step with the
 * query and nudges the page, while the page is open.
 */
let card: AccountBundle | undefined

/** bundleExtra is the card after the list of services: present once the person has two services to tick. */
export function bundleExtra(): ExtraCard | undefined {
  if (!card || card.modules.length < 2) return undefined
  const ticked = card.modules.some((m) => m.selected)
  return {
    heading: i18n.t('bundle.heading'),
    introKey: 'connect.intro.bundle',
    resource: {
      id: BUNDLE_ID,
      // The connector's name is what the assistants show; the card says «All in one».
      name: card.name,
      title: i18n.t('bundle.title'),
      description: i18n.t('bundle.sub'),
      mcp_url: card.mcp_url,
      enabled: true,
      connectNote: 'bundle.note',
      // Nothing ticked: the connector would hold nothing, so the assistant buttons are off.
      ...(ticked ? {} : { connectOff: 'bundle.off' }),
    },
  }
}

/**
 * useBundleCard reads the person's card while the services page is open, and makes the page draw it. The page
 * (the gatekeeper's ConnectPage) re-renders on the account it reads, so a change of the card touches that.
 * Called from the shell, once for the whole app (useBadges): the card is never asked for elsewhere, since the hub asks
 * every service whether it is set up to answer.
 */
export function useBundleCard() {
  const qc = useQueryClient()
  const onServices = useLocation().pathname === '/connect'
  // A hub without the bundle answers 404 (or fails): no card, and no second try before the next visit.
  const q = useQuery({ queryKey: qk.bundle, queryFn: fetchBundle, enabled: onServices, staleTime: 0, retry: false })
  const data = q.isSuccess ? q.data : undefined
  useEffect(() => {
    if (card === data) return
    card = data
    qc.setQueryData<FHAccount>(qk.account, (a) => a && { ...a, bundleRev: (a.bundleRev ?? 0) + 1 })
  }, [data, qc])
  useEffect(
    () => () => {
      card = undefined
    },
    [],
  )
}


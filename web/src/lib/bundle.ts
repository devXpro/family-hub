// The one connector «Family Hub» (`/mcp/all`) that carries the services a person ticks (DESIGN.md "The bundle"): the
// id its connections have in GET /api/account/connections, and the name they are shown under.

import { i18n, type Connection, type ExtraCard } from '@devxpro/mcp-gatekeeper-ui'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useBundle } from './queries'

/** BUNDLE_ID is the `resource` of a connection to the bundle. */
export const BUNDLE_ID = 'all'

/** resourceId is the id of the resource a connection is to (the API sends the id; an object with one is accepted too). */
export const resourceId = (c: Pick<Connection, 'resource'>) => (typeof c.resource === 'string' ? c.resource : c.resource.id)

/** bundleResourceName is how a connection to the bundle is named wherever the package lists connections (`connect.resourceName`). */
export const bundleResourceName = (id: string) => (id === BUNDLE_ID ? i18n.t('bundle.connector') : undefined)

/**
 * useBundleExtra is the card after the list of services (`connect.useExtra`): present once the person has two services
 * to tick. The gatekeeper's services page calls it on every render, so it is the one place that asks for the person's
 * card, and only while that page is open. A hub without the bundle answers 404 (or fails): no card, no second try
 * before the next visit.
 */
export function useBundleExtra(): ExtraCard | 'pending' | undefined {
  const { t } = useTranslation()
  const q = useBundle({ fetch: true })
  const card = q.isSuccess ? q.data : undefined
  // The first read of the card holds the services page (its sub-text and the card come with the list), for 2.5 s at most (a slow network included).
  const [waited, setWaited] = useState(false)
  useEffect(() => {
    if (!q.isPending) return
    const id = setTimeout(() => setWaited(true), BUNDLE_HOLD_MS)
    return () => clearTimeout(id)
  }, [q.isPending])
  const extra = useMemo(() => {
    if (!card || card.modules.length < 2) return undefined
    const ticked = card.modules.some((m) => m.selected)
    return {
      heading: t('bundle.heading'),
      introKey: 'connect.intro.bundle',
      resource: {
        id: BUNDLE_ID,
        // The connector's name is what the assistants show; the card says «All in one».
        name: card.name,
        title: t('bundle.title'),
        description: t('bundle.sub'),
        mcp_url: card.mcp_url,
        enabled: true,
        connectNote: 'bundle.note',
        // Nothing ticked: the connector would hold nothing, so the assistant buttons are off.
        ...(ticked ? {} : { connectOff: 'bundle.off' }),
      },
    }
  }, [card, t])
  return q.isPending && !waited ? 'pending' : extra
}

/** BUNDLE_HOLD_MS: the longest the services page waits for the person's card before it draws the list without it. */
const BUNDLE_HOLD_MS = 2500

/** useBundleDescription is the line under the title of the bundle's consent screen, in the hub's own words; any other resource keeps the server's. */
export function useBundleDescription({ resource }: { resource: { id: string } }): string | undefined {
  const { t } = useTranslation()
  return resource.id === BUNDLE_ID ? t('bundle.consent') : undefined
}

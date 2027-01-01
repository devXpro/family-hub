import { api, CardDivider, errorText, quote, Spinner, StatusPill, Switch, toast, useAccount, useConnections, useLang, useMe, useStepUp, type CardSlotProps, useRefresh } from '@devxpro/mcp-gatekeeper-ui'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { ModuleTile } from '@/components/ui/tile'
import { BUNDLE_ID, resourceId } from '@/lib/bundle'
import { qk, useBundle } from '@/lib/queries'
import { tabLabel } from '@/lib/tabs'
import type { AccountBundle, BundleModule, FHAccount } from '@/lib/types'
import { ServiceBody, ServiceDetail, ServiceEnd, ServiceStatus } from './slots'

// The card «Family Hub» at the end of /connect (DESIGN.md "The bundle"): one connector (`/mcp/all`) that carries the
// services the person ticks, for an assistant plan that takes a single custom connector. It is the gatekeeper's extra
// card: the same header, connect block and connections as a service's, with the person's ticks at the top of its body.
// The card exists from two services on; the ticks are the person's own (GET and PUT /api/account/bundle).

/** useServiceName names a service of the bundle as its card does: by its tab's title in the viewer's language, if it has a tab. */
function useServiceName(): (m: Pick<BundleModule, 'id' | 'name'>) => string {
  const lang = useLang()
  const modules = useAccount<FHAccount>().data?.modules
  return (m) => {
    const tab = modules?.find((x) => x.id === m.id)?.tab
    return (tab && tabLabel(tab, lang)) || m.name
  }
}

/** useSeparate: the services in the bundle that the viewer also has connected on their own, in the order they connected them. */
function useSeparate(b: AccountBundle): string[] {
  const me = useMe().data
  const connections = useConnections().data ?? []
  const name = useServiceName()
  const ticked = new Map(b.modules.filter((m) => m.selected).map((m) => [m.id, name(m)]))
  const own = connections
    .filter((c) => c.person.id === me?.person.id && ticked.has(resourceId(c)))
    .sort((a, b) => (a.created_at ?? '').localeCompare(b.created_at ?? ''))
  return [...new Set(own.map(resourceId))].map((id) => ticked.get(id) ?? id)
}

/** The card's pill: how many services the connector carries, and a warning while it carries none. */
function BundleStatus() {
  const { t } = useTranslation()
  const b = useBundle().data
  if (!b) return null
  const on = b.modules.filter((m) => m.selected).length
  const text = t('bundle.count', { on, all: b.modules.length })
  if (on === 0) return <StatusPill tone="warning">{text}</StatusPill>
  return <span className="inline-flex items-center rounded-full bg-fill px-2 py-1 text-[12px] leading-4 font-semibold whitespace-nowrap text-label">{text}</span>
}

/** BundleNote is the one callout about services that are also connected on their own: under the header, so it shows while the card is folded. */
function BundleNote() {
  const b = useBundle().data
  return b ? <Separate bundle={b} /> : null
}

function Separate({ bundle }: { bundle: AccountBundle }) {
  const { t } = useTranslation()
  const separate = useSeparate(bundle)
  if (separate.length === 0) return null
  return (
    <div role="note" className="mt-3 -ms-14 -me-7 flex gap-3 rounded-md bg-accent-tint px-3.5 py-3">
      <Info aria-hidden className="mt-0.5 size-[18px] shrink-0 text-accent" strokeWidth={2.2} />
      <p className="type-footnote text-label">{t('bundle.dupes', { names: separate.join(', ') })}</p>
    </div>
  )
}

function NewPill() {
  const { t } = useTranslation()
  return <span className="rounded-xs bg-accent-tint px-1.5 py-px text-[12px] leading-4 font-semibold text-accent-tinted">{t('bundle.new')}</span>
}

/**
 * Ticks is the list of services with a switch each, and the hint. A switch never moves before the hub has answered: the
 * row waits (a spinner) while the save runs, and while the person confirms with their passkey when the save adds a
 * service (the hub answers step_up_required; withStepUp asks, then saves again).
 */
function Ticks({ bundle: b }: { bundle: AccountBundle }) {
  const { t } = useTranslation()
  const lang = useLang()
  const name = useServiceName()
  const qc = useQueryClient()
  const refresh = useRefresh()
  const { withStepUp } = useStepUp()
  const set = useMutation({
    mutationFn: ({ ids, id }: { ids: string[]; id: string }) =>
      withStepUp(
        () => api.put<AccountBundle>('/account/bundle', { modules: ids }),
        t('stepup.action.bundle_add', { module: quote(name(b.modules.find((m) => m.id === id) ?? { id, name: id }), lang) }),
      ),
    // undefined: the person cancelled the confirmation, and nothing changed.
    onSuccess: (saved) => {
      if (saved) qc.setQueryData(qk.bundle, saved)
    },
    onError: (err) => {
      toast(errorText(err, t), 'warning')
      // The card moved on (a service left, or stopped): read it again.
      void refresh(qk.bundle)
    },
  })
  const waiting = set.isPending ? set.variables?.id : undefined
  const toggle = (m: BundleModule) => {
    if (set.isPending) return
    const ids = b.modules.filter((x) => (x.id === m.id ? !m.selected : x.selected)).map((x) => x.id)
    set.mutate({ ids, id: m.id })
  }
  return (
    <>
      <div className="px-4 pt-3 pb-1 type-subheadline text-label-2">{t('bundle.list', { name: b.name })}</div>
      <div role="group" aria-label={t('bundle.list', { name: b.name })}>
        {b.modules.map((m) => (
          <div key={m.id} className="fh-row flex min-h-11 items-center gap-3 px-4 py-2 [--row-inset:60px]">
            <ModuleTile id={m.id} size="sm" />
            <span className="flex min-w-0 flex-1 flex-col">
              <span id={`bt-${m.id}`} className="flex min-w-0 items-center gap-2">
                <span className="truncate type-body">{name(m)}</span>
                {m.new && <NewPill />}
              </span>
              {m.needs_setup && <span className="type-subheadline text-warning-text">{t('bundle.setup')}</span>}
            </span>
            {waiting === m.id && <Spinner size="sm" label={t('bundle.pending')} />}
            <Switch checked={m.selected} onChange={() => toggle(m)} disabled={waiting === m.id} aria-labelledby={`bt-${m.id}`} />
          </div>
        ))}
      </div>
      <p className="px-4 pt-2.5 pb-3.5 type-footnote text-label-2">{t('bundle.hint')}</p>
    </>
  )
}

function BundleTicks() {
  const b = useBundle().data
  if (!b) return null
  return (
    <>
      <Ticks bundle={b} />
      <CardDivider />
    </>
  )
}

const isBundle = (p: CardSlotProps) => p.resource.id === BUNDLE_ID

// The card's slots: the bundle's own for the card `all`, the service's for any other.
export const CardBadge = (p: CardSlotProps) => (isBundle(p) ? <BundleStatus /> : <ServiceStatus {...p} />)
export const CardNote = (p: CardSlotProps) => (isBundle(p) ? <BundleNote /> : <ServiceDetail {...p} />)
export const CardBodyStart = (p: CardSlotProps) => (isBundle(p) ? <BundleTicks /> : null)
export const CardBodyEnd = (p: CardSlotProps) => (isBundle(p) ? null : <ServiceBody {...p} />)
export const CardEnd = (p: CardSlotProps) => (isBundle(p) ? null : <ServiceEnd {...p} />)

/**
 * GroupTile is the icon of a service's section on the bundle's consent screen. The section's label is what the hub sent:
 * the service's name, or `Name (id)` when two services share a name.
 */
export function GroupTile({ group }: { group: string }) {
  const modules = useAccount<FHAccount>().data?.modules
  const m = modules?.find((x) => x.name === group) ?? modules?.find((x) => `${x.name} (${x.id})` === group)
  return m ? <ModuleTile id={m.id} size="sm" /> : null
}

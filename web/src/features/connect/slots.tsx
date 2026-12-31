import { api, ButtonLink, CardDivider, errorText, quote, Row, seg, StatusPill, SwitchRow, toast, useAccount, useLang, useStepUp, type CardSlotProps } from '@devxpro/mcp-gatekeeper-ui'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { accessValue } from '@/lib/access'
import { qk, useModuleStatus, useSetup } from '@/lib/queries'
import { hasSetup, isPersonal, type ServiceCard } from '@/lib/setup'
import { serviceLook, serviceTone, type ServiceLook } from '@/lib/status'
import { canPin, hasTab, isPinned, moduleScreenPath, withPinned } from '@/lib/tabs'
import type { AccountModule, FHAccount } from '@/lib/types'
import { AccessSheet } from './AccessSheet'
import { SetupSheet, SignOutRow } from './SetupSheet'

// Family Hub's parts of a service card on the gatekeeper's /connect (DESIGN.md §8.4): the service's state, why it is
// unwell and, for the owner, the setup form and the switch. Each gets the card's resource, a family's AccountModule.
// A personal setup (setup_scope "person") is every person's own: its row is everyone's, and the card reads the
// viewer's own setup state, since the family has no single "configured" then. A personal service switched off or
// hidden while the viewer is still signed in to it (GET /api/account "leaving") keeps a "Sign out" row: on the owner's
// card of it, or on a bare card of its own (lib/setup.ts serviceCards).

/** useOwnSetup is the viewer's own setup state of a switched-on personal service with setup fields; idle for any other. */
function useOwnSetup(m: AccountModule) {
  return useSetup(m.id, isPersonal(m) && m.enabled && hasSetup(m))
}

/** useLook is how the viewer sees service m; undefined while their own setup of a personal service loads. */
function useLook(m: AccountModule): ServiceLook | undefined {
  const own = useOwnSetup(m)
  if (!isPersonal(m) || !m.enabled || !hasSetup(m)) return serviceLook(m)
  if (own.error) return 'down'
  return own.data && serviceLook({ ...m, configured: own.data.configured })
}

/** ServiceStatus is the pill right of the service's name (the Badge slot); a bare card has none. */
export function ServiceStatus(props: CardSlotProps) {
  return (props.resource as ServiceCard).bare ? null : <Status {...props} />
}

function Status({ resource }: CardSlotProps) {
  const { t } = useTranslation()
  const look = useLook(resource as AccountModule)
  if (!look) return null
  return <StatusPill tone={serviceTone(look)}>{t(`service.${look}`)}</StatusPill>
}

/**
 * ServiceDetail is the footnote under the service's name (the Note slot): why it is not well, or why a bare card is
 * there at all.
 */
export function ServiceDetail(props: CardSlotProps) {
  const { t } = useTranslation()
  const card = props.resource as ServiceCard
  if (!card.bare) return <Detail {...props} />
  return <p className="mt-1 type-footnote text-label-2">{t(card.leaving.hidden ? 'connect.leaving.hidden' : 'connect.leaving.off')}</p>
}

/** Detail says why a service is not well (contract.Status.detail: short, never personal data). */
function Detail({ resource }: CardSlotProps) {
  const m = resource as AccountModule
  const look = useLook(m)
  const status = useModuleStatus(m.id, m.enabled && !!look && look !== 'ok')
  if (!look || look === 'ok' || look === 'off' || !status.data?.detail) return null
  return <p className="mt-1 type-footnote text-warning-text">{status.data.detail}</p>
}

/**
 * ServiceSetup is the Setup row and its sheet at the end of an enabled service's card (the BodyEnd slot): the owner's
 * for the family, or everyone's own ("My …") for a personal setup; none for a module without setup fields.
 */
export function ServiceSetup({ resource, owner }: CardSlotProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const m = resource as AccountModule
  const own = useOwnSetup(m)
  const personal = isPersonal(m)
  if ((!owner && !personal) || !hasSetup(m)) return null
  const configured = personal ? own.data?.configured : m.configured
  const warn = personal ? configured === false : serviceLook(m) === 'setup'
  return (
    <>
      <CardDivider />
      <Row
        onClick={() => setOpen(true)}
        title={personal ? t('connect.setup.mine', { module: m.title ?? m.name }) : t('connect.setup')}
        trailing={configured !== undefined && <span className={warn ? 'text-warning-text' : undefined}>{t(configured ? 'connect.setup.done' : 'connect.setup.needed')}</span>}
        chevron
      />
      <SetupSheet module={m} open={open} onClose={() => setOpen(false)} />
    </>
  )
}

/** ServiceBody is the end of an enabled service's card body (the BodyEnd slot): its screen first, then its setup. */
export function ServiceBody(props: CardSlotProps) {
  return (
    <>
      <ServiceScreen {...props} />
      <ServiceSetup {...props} />
    </>
  )
}

/**
 * ServiceScreen is "Open" and "Show in tab bar" of a service that declares a tab, for everyone who sees the service:
 * "Open" goes to the module's screen, in its tab or, when the viewer does not pin it, under "Services"; the switch is
 * the viewer's own pin (PUT /api/me/tabs/{module}). A hub without pins has no switch: every tab is in the bar there.
 */
function ServiceScreen({ resource }: CardSlotProps) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const m = resource as AccountModule
  const pin = useMutation({
    mutationFn: (pinned: boolean) => api.put(`/me/tabs/${seg(m.id)}`, { pinned }),
    // The switch is optimistic (DESIGN.md §7): the tab bar follows at once, and comes back on an error.
    onMutate: async (pinned) => {
      await qc.cancelQueries({ queryKey: qk.account })
      const before = qc.getQueryData<FHAccount>(qk.account)
      qc.setQueryData<FHAccount>(qk.account, (a) => a && { ...a, modules: withPinned(a.modules, m.id, pinned) })
      return { before }
    },
    onError: (err, _pinned, ctx) => {
      if (ctx?.before) qc.setQueryData(qk.account, ctx.before)
      toast(errorText(err, t), 'warning')
    },
    onSettled: () => void qc.invalidateQueries({ queryKey: qk.account }),
  })
  if (!hasTab(m)) return null
  return (
    <>
      <CardDivider />
      <Row to={moduleScreenPath(m)} title={t('connect.tab.open')} chevron />
      {canPin(m.tab) && (
        <>
          <CardDivider />
          <SwitchRow title={t('connect.tab.pin')} checked={isPinned(m.tab)} onChange={(on) => pin.mutate(on)} disabled={pin.isPending} />
        </>
      )}
    </>
  )
}

/**
 * ServiceEnd is the end of a service's card (the End slot): the owner's switch and "Who can use it", then "Sign out"
 * while the viewer can only sign out of the service; a bare card has only "Sign out".
 */
export function ServiceEnd(props: CardSlotProps) {
  const card = props.resource as ServiceCard
  return (
    <>
      {!card.bare && <ServiceSwitch {...props} />}
      {!card.bare && <ServiceAccess {...props} />}
      {card.leaving && !card.enabled && <SignOutRow module={card} />}
    </>
  )
}

/** ServiceSwitch is the owner's on/off switch of a service. */
function ServiceSwitch({ resource, owner }: CardSlotProps) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const m = resource as AccountModule
  const toggle = useMutation({
    // A switch needs a fresh passkey (step-up); withStepUp asks for it only when the hub does.
    mutationFn: (on: boolean) =>
      withStepUp(
        async () => {
          await api.post(`/account/modules/${seg(m.id)}/${on ? 'enable' : 'disable'}`, {})
          return true
        },
        t(on ? 'stepup.action.enable' : 'stepup.action.disable', { module: quote(m.title ?? m.name, lang) }),
      ),
    // The switch is optimistic (DESIGN.md §7): flip it at once, roll back on an error or a cancelled confirmation.
    onMutate: async (on) => {
      await qc.cancelQueries({ queryKey: qk.account })
      const before = qc.getQueryData<FHAccount>(qk.account)
      qc.setQueryData<FHAccount>(qk.account, (a) => a && { ...a, modules: (a.modules ?? []).map((x) => (x.id === m.id ? { ...x, enabled: on } : x)) })
      return { before }
    },
    onSuccess: (done, _on, ctx) => {
      if (!done && ctx?.before) qc.setQueryData(qk.account, ctx.before)
    },
    onError: (err, _on, ctx) => {
      if (ctx?.before) qc.setQueryData(qk.account, ctx.before)
      toast(errorText(err, t), 'warning')
    },
    onSettled: () => void qc.invalidateQueries({ queryKey: qk.account }),
  })
  if (!owner) return null
  return (
    <>
      <CardDivider />
      <SwitchRow
        title={t('connect.enabled')}
        subtitle={m.enabled ? undefined : t('connect.enabled.off')}
        checked={m.enabled}
        onChange={(on) => toggle.mutate(on)}
        disabled={toggle.isPending}
      />
    </>
  )
}

/**
 * ServiceAccess is the owner's "Who can use it" row and its sheet, also while the service is off. A hub without module
 * access sends no `access`, and then there is no row.
 */
function ServiceAccess({ resource, owner }: CardSlotProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const members = useAccount<FHAccount>().data?.members ?? []
  const m = resource as AccountModule
  if (!owner || !m.access) return null
  return (
    <>
      <CardDivider />
      <Row onClick={() => setOpen(true)} title={t('access.title')} trailing={accessValue(t, m.access, members)} chevron />
      <AccessSheet module={m} members={members} open={open} onClose={() => setOpen(false)} />
    </>
  )
}

/** InstallModule is the superadmin's action on an empty /connect. */
export function InstallModule() {
  const { t } = useTranslation()
  return (
    <ButtonLink to="/admin/deploy" variant="filled" size="lg">
      {t('connect.empty.install')}
    </ButtonLink>
  )
}

import { api, ButtonLink, CardDivider, errorText, quote, Row, seg, StatusPill, SwitchRow, toast, useLang, useStepUp, type CardSlotProps } from '@devxpro/mcp-gatekeeper-ui'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { qk, useModuleStatus } from '@/lib/queries'
import { serviceLook, serviceTone } from '@/lib/status'
import type { AccountModule, FHAccount } from '@/lib/types'
import { SetupSheet } from './SetupSheet'

// Family Hub's parts of a service card on the gatekeeper's /connect (DESIGN.md §8.4): the service's state, why it is
// unwell and, for the owner, the setup form and the switch. Each gets the card's resource, a family's AccountModule.

/** ServiceStatus is the pill right of the service's name (the Badge slot). */
export function ServiceStatus({ resource }: CardSlotProps) {
  const { t } = useTranslation()
  const look = serviceLook(resource as AccountModule)
  return <StatusPill tone={serviceTone(look)}>{t(`service.${look}`)}</StatusPill>
}

/** ServiceDetail says why a service is not well (the Note slot; contract.Status.detail: short, never personal data). */
export function ServiceDetail({ resource }: CardSlotProps) {
  const m = resource as AccountModule
  const look = serviceLook(m)
  const status = useModuleStatus(m.id, m.enabled && look !== 'ok')
  if (look === 'ok' || look === 'off' || !status.data?.detail) return null
  return <p className="mt-1 type-footnote text-warning-text">{status.data.detail}</p>
}

/** ServiceSetup is the owner's Setup row and its sheet, at the end of an enabled service's card (the BodyEnd slot). */
export function ServiceSetup({ resource, owner }: CardSlotProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  if (!owner) return null
  const m = resource as AccountModule
  return (
    <>
      <CardDivider />
      <Row
        onClick={() => setOpen(true)}
        title={t('connect.setup')}
        trailing={<span className={serviceLook(m) === 'setup' ? 'text-warning-text' : undefined}>{t(m.configured ? 'connect.setup.done' : 'connect.setup.needed')}</span>}
        chevron
      />
      <SetupSheet module={m} open={open} onClose={() => setOpen(false)} />
    </>
  )
}

/** ServiceSwitch is the owner's on/off switch at the very end of a service's card (the End slot). */
export function ServiceSwitch({ resource, owner }: CardSlotProps) {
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
        t(on ? 'stepup.action.enable' : 'stepup.action.disable', { module: quote(m.name, lang) }),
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

/** InstallModule is the superadmin's action on an empty /connect. */
export function InstallModule() {
  const { t } = useTranslation()
  return (
    <ButtonLink to="/admin/deploy" variant="filled" size="lg">
      {t('connect.empty.install')}
    </ButtonLink>
  )
}

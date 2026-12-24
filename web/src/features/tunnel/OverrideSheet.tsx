import { ActionSheet, CheckList, Section, Sheet, shownName, SwitchRow } from '@devxpro/mcp-gatekeeper-ui'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { joinNames, type TunnelModule, type TunnelModuleRow } from '@/lib/tunnel'

// A module's own settings in a tunnel (FORKS.md TD2★, the owner's home-network decision of 2026-12-24): what happens
// when the tunnel drops, as a checkmark list («By default — block», «Block», «Direct»), each with a line saying what it
// does; then the module's own «Home network» switch, off by default. Turning the home network on asks for step-up (the
// card's write answers step_up_required); it keeps the exit address, so it ends no session. A kill-switch change while
// the module's sessions run asks first (T17): it ends them, or sites would notice the new address.

type Three = 'default' | 'on' | 'off'
type KillPatch = Pick<TunnelModuleRow, 'kill_switch'>
const three = (v: boolean | null): Three => (v === null ? 'default' : v ? 'on' : 'off')
const back = (v: Three): boolean | null => (v === 'default' ? null : v === 'on')

export function OverrideSheet({
  module: m,
  onClose,
  onChange,
}: {
  module: TunnelModule | undefined
  onClose: () => void
  onChange: (m: TunnelModule, patch: Partial<TunnelModuleRow>) => void
}) {
  const { t } = useTranslation()
  const [pending, setPending] = useState<KillPatch>()
  // The sheet keeps the last module while it animates out.
  const [shown, setShown] = useState(m)
  if (m && m !== shown) setShown(m)
  const x = m ?? shown
  if (!x) return null

  const d = x.defaults.kill_switch
  const sessions = x.on ? (x.sessions ?? []) : []
  const names = sessions.map((s) => shownName(s.name, t))
  const setKill = (v: Three) => {
    const patch = { kill_switch: back(v) }
    if (patch.kill_switch === x.kill_switch) return
    if (sessions.length > 0) setPending(patch)
    else onChange(x, patch)
  }

  return (
    <>
      <Sheet open={!!m} onClose={onClose} title={t('tunnel.override.title', { module: x.name })}>
        <Section header={t('tunnel.override.drops')} footer={t('tunnel.override.footer')} id="tunnel-override-drops">
          <CheckList<Three>
            label={t('tunnel.override.drops')}
            options={[
              {
                value: 'default',
                label: t(d.value ? 'tunnel.override.default_block' : 'tunnel.override.default_direct'),
                description: t(d.source === 'module' ? 'tunnel.override.src_module' : 'tunnel.override.src_tunnel'),
              },
              { value: 'on', label: t('tunnel.override.block'), description: t('tunnel.override.block_sub') },
              { value: 'off', label: t('tunnel.override.direct'), description: t('tunnel.override.direct_sub') },
            ]}
            selected={[three(x.kill_switch)]}
            onToggle={setKill}
          />
        </Section>
        <Section className="mt-6">
          <SwitchRow
            title={t('tunnel.override.lan')}
            subtitle={t('tunnel.override.lan_sub', { module: x.name })}
            checked={x.lan === true}
            onChange={(v) => onChange(x, { lan: v })}
          />
        </Section>
      </Sheet>
      <ActionSheet
        open={!!pending}
        title={t('tunnel.override.confirm.title', { count: sessions.length })}
        text={t('tunnel.override.confirm.text', { count: sessions.length, names: joinNames(names, t) })}
        action={t('tunnel.override.confirm.action')}
        onConfirm={() => {
          const p = pending
          setPending(undefined)
          if (p) onChange(x, p)
        }}
        onCancel={() => setPending(undefined)}
      />
    </>
  )
}

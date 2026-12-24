import { ActionSheet, CheckList, Section, Sheet, shownName, SwitchRow, useLang } from '@devxpro/mcp-gatekeeper-ui'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { adminName } from '@/lib/tabs'
import { endedByModuleKill, joinNames, type TunnelModule, type TunnelModuleRow, type TunnelSession } from '@/lib/tunnel'

// A module's own settings in a tunnel (FORKS.md TD2★, the owner's home-network decision of 2026-12-24): what happens
// when the tunnel drops, as a checkmark list («By default — block», «Block», «Direct»), each with a line saying what it
// does; then the module's own «Home network» switch, off by default. Turning the home network on asks for step-up (the
// card's write answers step_up_required); it keeps the exit address, so it ends no session. A kill-switch change that
// ends the module's sessions asks first (T17), or sites would notice the new address.

type Three = 'default' | 'on' | 'off'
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
  const lang = useLang()
  const [pending, setPending] = useState<{ kill: boolean | null; ended: TunnelSession[] }>()
  // The sheet keeps the last module while it animates out.
  const [shown, setShown] = useState(m)
  if (m && m !== shown) setShown(m)
  const x = m ?? shown
  if (!x) return null
  // Named as its tab is, in the person's language, as every screen names a service.
  const name = adminName(x, lang)

  const d = x.defaults.kill_switch
  const ended = pending?.ended ?? []
  const setKill = (v: Three) => {
    const kill = back(v)
    if (kill === x.kill_switch) return
    const ends = endedByModuleKill(x, kill)
    if (ends.length > 0) setPending({ kill, ended: ends })
    else onChange(x, { kill_switch: kill })
  }

  return (
    <>
      <Sheet open={!!m} onClose={onClose} title={t('tunnel.override.title', { module: name })}>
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
            subtitle={t('tunnel.override.lan_sub', { module: name })}
            checked={x.lan}
            onChange={(v) => onChange(x, { lan: v })}
          />
        </Section>
      </Sheet>
      <EndSessions
        sessions={ended}
        open={!!pending}
        onConfirm={() => {
          const p = pending
          setPending(undefined)
          if (p) onChange(x, { kill_switch: p.kill })
        }}
        onCancel={() => setPending(undefined)}
      />
    </>
  )
}

/** EndSessions is T17, «End 2 sessions?»: a kill-switch or tick change moves the sessions' traffic, so they start again. */
export function EndSessions({ sessions, open, onConfirm, onCancel }: { sessions: TunnelSession[]; open: boolean; onConfirm: () => void; onCancel: () => void }) {
  const { t } = useTranslation()
  // The sheet keeps the last sessions while it animates out.
  const [shown, setShown] = useState(sessions)
  if (sessions.length > 0 && sessions !== shown) setShown(sessions)
  const list = sessions.length > 0 ? sessions : shown
  const names = list.map((s) => shownName(s.name, t))
  return (
    <ActionSheet
      open={open}
      title={t('tunnel.override.confirm.title', { count: list.length })}
      text={t('tunnel.override.confirm.text', { count: list.length, names: joinNames(names, t) })}
      action={t('tunnel.override.confirm.action')}
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  )
}

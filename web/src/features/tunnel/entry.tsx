import { IconTile, Row, RowValue, StatusDot, useMe } from '@devxpro/mcp-gatekeeper-ui'
import { Router } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { lookOf, lookTone, lookWord, type TunnelScope } from '@/lib/tunnel'
import { useTunnel } from './query'

// The tunnel's ways in: «Family internet» on «Family» (a family owner's, the second row of the «Notifications and
// calls» card, TA1★) and «Hub tunnel» in «Admin → System» (the superadmin's), each with the tunnel's state at its end.

/** The entry dot (D2): working green, down orange, an error red, connecting grey; none while there is no tunnel. */
const DOT = { success: 'success', warning: 'warning', danger: 'danger', neutral: 'gray' } as const

function TunnelEntryRow({ scope, to, title }: { scope: TunnelScope; to: string; title: string }) {
  const { t } = useTranslation()
  const tunnel = useTunnel(scope)
  const look = tunnel.data ? lookOf(tunnel.data) : undefined
  return (
    <Row
      to={to}
      iconInset
      leading={<IconTile icon={Router} color="pink" />}
      title={title}
      trailing={
        look && (
          <RowValue className="inline-flex items-center gap-1.5">
            {look !== 'empty' && look !== 'unavailable' && <StatusDot tone={DOT[lookTone(look)]} />}
            {t(lookWord(look))}
          </RowValue>
        )
      }
      chevron
    />
  )
}

/** useFamilyTunnelEntry: only a family's owner has «Family internet»; a member never sees the row. */
export function useFamilyTunnelEntry() {
  return useMe().data?.person.role === 'owner'
}

export function FamilyTunnelRow() {
  const { t } = useTranslation()
  return <TunnelEntryRow scope="family" to="/account/internet" title={t('tunnel.family.title')} />
}

export function HubTunnelRow() {
  const { t } = useTranslation()
  return <TunnelEntryRow scope="hub" to="/admin/tunnel" title={t('tunnel.hub.title')} />
}

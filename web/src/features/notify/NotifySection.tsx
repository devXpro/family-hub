import { IconTile, Row, Section } from '@devxpro/mcp-gatekeeper-ui'
import { Bell } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { FamilyTunnelRow } from '@/features/tunnel/entry'
import { useFamilyTunnelEntry } from '@/features/tunnel/query'
import { useNotify } from '@/lib/queries'
import { showNotifications } from '@/lib/notify'

/**
 * NotifySection is "Notifications and calls" on "Family" (the gatekeeper's AccountSection slot, after "Sign-in"): one row to
 * the page of the person's switches and devices. It shows only when the hub can send pushes or the person already has
 * a device, so a hub without a push relay (or an older one) shows nothing. A family's owner has «Family internet» as
 * the card's second row (FORKS.md TA1★): one group of the family's device and network settings.
 */
export function NotifySection() {
  const { t } = useTranslation()
  const notify = useNotify()
  const withNotify = showNotifications(notify.data)
  const tunnel = useFamilyTunnelEntry()
  if (!withNotify && !tunnel) return null
  return (
    <Section id="account-notify" label={withNotify ? t('notify.title') : t('tunnel.family.title')}>
      {withNotify && <Row to="/account/notifications" iconInset leading={<IconTile icon={Bell} color="red" />} title={t('notify.title')} chevron />}
      {tunnel && <FamilyTunnelRow />}
    </Section>
  )
}

import { IconTile, Row, Section } from '@devxpro/mcp-gatekeeper-ui'
import { Bell } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useNotify } from '@/lib/queries'
import { showNotifications } from '@/lib/notify'

/**
 * NotifySection is "Notifications and calls" on "Family" (the gatekeeper's AccountSection slot, after "Sign-in"): one row to
 * the page of the person's switches and devices. It shows only when the hub can send pushes or the person already has
 * a device, so a hub without a push relay (or an older one) shows nothing.
 */
export function NotifySection() {
  const { t } = useTranslation()
  const notify = useNotify()
  if (!showNotifications(notify.data)) return null
  return (
    <Section id="account-notify" label={t('notify.title')}>
      <Row to="/account/notifications" iconInset leading={<IconTile icon={Bell} color="red" />} title={t('notify.title')} chevron />
    </Section>
  )
}

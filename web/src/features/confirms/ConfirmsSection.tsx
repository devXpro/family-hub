import { IconTile, Row, RowValue, Section, useNow } from '@devxpro/mcp-gatekeeper-ui'
import { ShieldCheck } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { openConfirms } from '@/lib/confirms'
import { useConfirms } from '@/lib/queries'

/**
 * ConfirmsSection is "Confirmations" on "Family": one row to the page of the questions that wait for an answer, with how
 * many there are. It shows only while one is open, so a hub without confirmations (or an older one) shows nothing; the
 * "Family" tab carries a dot meanwhile (App.tsx useBadges).
 */
export function ConfirmsSection() {
  const { t } = useTranslation()
  const confirms = useConfirms()
  const now = useNow(10_000)
  const open = openConfirms(confirms.data, now).length
  if (open === 0) return null
  return (
    <Section id="account-confirms" label={t('confirms.title')}>
      <Row
        to="/account/confirmations"
        iconInset
        leading={<IconTile icon={ShieldCheck} color="orange" />}
        title={t('confirms.title')}
        subtitle={t('confirms.row.waiting')}
        trailing={<RowValue>{open}</RowValue>}
        chevron
      />
    </Section>
  )
}

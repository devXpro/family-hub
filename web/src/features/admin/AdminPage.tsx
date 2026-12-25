import {
  ButtonLink,
  count,
  EmptyState,
  ErrorState,
  errorText,
  FamiliesSection,
  IconTile,
  Page,
  Row,
  RowValue,
  Section,
  SkeletonRows,
  StatusDot,
  useDelayed,
  useLang,
} from '@devxpro/mcp-gatekeeper-ui'
import { Bell, History, ListChecks, Plus } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { ModuleTile } from '@/components/ui/tile'
import { HubTunnelRow } from '@/features/tunnel/entry'
import { alertsOf } from '@/lib/alerts'
import { useAdminModules, useAlerts, useAllowlist } from '@/lib/queries'
import { moduleTone } from '@/lib/status'
import { adminName } from '@/lib/tabs'
import { KeptModules } from './KeptModules'

// "Admin" (/admin, DESIGN.md §8.7): the superadmin's families (the gatekeeper's FamiliesSection: no data of theirs,
// only names and counts), the installed modules (a red dot when an admin alert is active for one), the alerts, the
// repo allowlist and the system log.

export function AdminPage() {
  const { t } = useTranslation()
  const lang = useLang()
  const modules = useAdminModules()
  const allowlist = useAllowlist()
  const alerts = useAlerts()
  const showModules = useDelayed(modules.isPending)

  return (
    <Page title={t('admin.title')}>
      <FamiliesSection />

      <Section header={t('admin.modules')} id="admin-modules">
        {modules.error && !modules.data ? (
          <ErrorState compact text={errorText(modules.error, t)} onRetry={() => void modules.refetch()} />
        ) : !modules.data ? (
          showModules ? <SkeletonRows rows={2} bare /> : <div className="min-h-[68px]" />
        ) : modules.data.length === 0 ? (
          <EmptyState
            compact
            icon={Plus}
            title={t('admin.modules.empty.title')}
            text={t('admin.modules.empty.text')}
            action={
              <ButtonLink to="/admin/deploy" variant="filled" size="lg">
                {t('admin.modules.install')}
              </ButtonLink>
            }
          />
        ) : (
          modules.data.map((m) => {
            const down = alertsOf(alerts.data, m.id)
            const alert = down.whole ? t('admin.module.down') : down.accounts.length > 0 ? t('admin.module.alerts', { count: down.accounts.length }) : undefined
            return (
              <Row
                key={m.id}
                to={`/admin/modules/${encodeURIComponent(m.id)}`}
                className="min-h-[68px] [--row-inset:72px]"
                leading={<ModuleTile id={m.id} size="md" />}
                title={adminName(m, lang)}
                subtitle={
                  <span className="inline-flex items-center gap-1.5">
                    <StatusDot tone={alert ? 'danger' : moduleTone(m.state)} />
                    <span>
                      {alert ?? t(`module.state.${m.state}`)} · v{m.version} · {t('admin.module.enabled_in', { count: count(m.enabled_in) })}
                    </span>
                  </span>
                }
                subtitleLines={1}
                chevron
              />
            )
          })
        )}
        {modules.data && modules.data.length > 0 && (
          <div className="fh-row [--row-inset:72px]">
            <Row
              to="/admin/deploy"
              className="min-h-[56px]"
              leading={<span className="inline-flex size-11 items-center justify-center rounded-md bg-accent-tint text-accent"><Plus aria-hidden className="size-6" /></span>}
              title={t('admin.modules.install')}
              accent
            />
          </div>
        )}
      </Section>

      <KeptModules />

      <Section header={t('admin.system')} id="admin-system">
        <Row
          to="/admin/alerts"
          iconInset
          leading={<IconTile icon={Bell} color="red" />}
          title={t('admin.alerts')}
          trailing={
            alerts.data && alerts.data.length > 0 ? (
              <RowValue className="inline-flex items-center gap-1.5 tabular-nums">
                <StatusDot tone="danger" />
                {alerts.data.length}
              </RowValue>
            ) : undefined
          }
          chevron
        />
        <Row
          to="/admin/allowlist"
          iconInset
          leading={<IconTile icon={ListChecks} color="green" />}
          title={t('allowlist.title')}
          trailing={<RowValue className="tabular-nums">{allowlist.data?.patterns?.length}</RowValue>}
          chevron
        />
        <HubTunnelRow />
        <Row to="/admin/audit" iconInset leading={<IconTile icon={History} color="teal" />} title={t('audit.admin.title')} chevron />
      </Section>
    </Page>
  )
}

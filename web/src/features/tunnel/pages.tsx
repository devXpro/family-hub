import { AdminOnly, Page } from '@devxpro/mcp-gatekeeper-ui'
import { useTranslation } from 'react-i18next'
import { PageTitle } from '@/components/ui/page-title'
import { lookOf, type TunnelScope } from '@/lib/tunnel'
import { useTunnel } from './query'
import { TunnelCard } from './TunnelCard'

// The two pages of the tunnel card (FORKS.md Part T), loaded lazily: «Family internet» (/account/internet, a family
// owner's, back to «Family») and «Hub tunnel» (/admin/tunnel, the superadmin's, back to «Admin»).

/** Intro is the page's line under the title, on the footnote inset; none while tunnels are unavailable. */
function Intro({ scope, children }: { scope: TunnelScope; children: string }) {
  const tunnel = useTunnel(scope, true)
  if (!tunnel.data || lookOf(tunnel.data) === 'unavailable') return null
  return <p className="px-4 pb-6 type-footnote text-label-2">{children}</p>
}

export function FamilyTunnelPage() {
  const { t } = useTranslation()
  return (
    <Page title={t('tunnel.family.title')} back={{ to: '/account', label: t('tab.account') }} largeTitle={false}>
      <PageTitle>{t('tunnel.family.title')}</PageTitle>
      <Intro scope="family">{t('tunnel.family.intro')}</Intro>
      <TunnelCard scope="family" />
    </Page>
  )
}

export function HubTunnelPage() {
  const { t } = useTranslation()
  return (
    <AdminOnly>
      <Page title={t('tunnel.hub.title')} back={{ to: '/admin', label: t('tab.admin') }} largeTitle={false}>
        <PageTitle>{t('tunnel.hub.title')}</PageTitle>
        <Intro scope="hub">{t('tunnel.hub.intro')}</Intro>
        <TunnelCard scope="hub" />
      </Page>
    </AdminOnly>
  )
}

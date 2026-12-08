import { EmptyState, ErrorState, errorText, Page, Rich, Row, Section, SkeletonRows, useDelayed } from '@devxpro/mcp-gatekeeper-ui'
import { ListChecks } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useAllowlist } from '@/lib/queries'

// The deployer's repo allowlist, read-only: only the server's own CLI changes it. An entry is
// host/owner/name@ref,ref: the repo, and the branches or tags whose history may be deployed; without refs only
// the remote's default branch.

interface Entry {
  repo: string
  refs: string[]
  wildcard: boolean
}

function parseEntry(pattern: string): Entry {
  const at = pattern.indexOf('@')
  const repo = at < 0 ? pattern : pattern.slice(0, at)
  const refs = at < 0 ? [] : pattern.slice(at + 1).split(',').map((r) => r.trim()).filter(Boolean)
  return { repo, refs, wildcard: repo.includes('*') }
}

export function AllowlistPage() {
  const { t } = useTranslation()
  const allowlist = useAllowlist()
  const showSkeleton = useDelayed(allowlist.isPending)
  const patterns = allowlist.data?.patterns ?? []
  return (
    <Page title={t('allowlist.title')} back={{ to: '/admin', label: t('tab.admin') }}>
      {allowlist.error && !allowlist.data ? (
        <ErrorState text={errorText(allowlist.error, t)} onRetry={() => void allowlist.refetch()} />
      ) : !allowlist.data ? (
        showSkeleton && <SkeletonRows rows={2} subtitle={false} icon={false} />
      ) : patterns.length === 0 ? (
        <EmptyState icon={ListChecks} title={t('allowlist.empty')} text={<Footer />} />
      ) : (
        <Section footer={<Footer />}>
          {patterns.map((p) => {
            const e = parseEntry(p)
            return <Row key={p} title={<span dir="ltr">{e.repo}</span>} titleClassName="font-mono text-[15px]" subtitle={<Refs entry={e} />} />
          })}
        </Section>
      )}
    </Page>
  )
}

function Refs({ entry: e }: { entry: Entry }) {
  const { t } = useTranslation()
  return (
    <span className="flex flex-col gap-1">
      {e.refs.length > 0 ? (
        <span className="inline-flex flex-wrap items-center gap-1.5">
          <span>{t('allowlist.refs')}</span>
          {e.refs.map((r) => (
            <span key={r} dir="ltr" className="rounded-sm bg-fill px-1.5 font-mono text-[13px] leading-5 text-label">
              {r}
            </span>
          ))}
        </span>
      ) : (
        <span>{t('allowlist.default_ref')}</span>
      )}
      {e.wildcard && <span className="text-warning-text">{t('allowlist.wildcard')}</span>}
    </span>
  )
}

/** Footer is the CLI hint; its long command wraps instead of running off a phone's screen. */
function Footer() {
  const { t } = useTranslation()
  return (
    <span className="[&_code]:whitespace-normal [&_code]:wrap-anywhere">
      <Rich text={t('allowlist.footer.refs')} />
    </span>
  )
}

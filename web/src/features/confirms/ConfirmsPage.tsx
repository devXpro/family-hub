import {
  api,
  EmptyState,
  errorText,
  ErrorState,
  fmtRelative,
  isApiError,
  ltr,
  Page,
  Row,
  RowValue,
  Section,
  seg,
  SkeletonRows,
  toast,
  useDelayed,
  useLang,
  useNow,
  useStepUp,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { ShieldCheck } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { PageTitle } from '@/components/ui/page-title'
import { canApproveHere, openConfirms, type Confirm, type ConfirmList, type Decision } from '@/lib/confirms'
import { qk, useConfirms } from '@/lib/queries'

// "Confirmations" (/account/confirmations, docs/PUSH.md "Confirmations", DESIGN.md §8.11): the questions that services
// have asked the viewer and that nobody has answered yet. Anyone signed in may deny; a confirmation the hub marks `web`
// may be approved here too, after a fresh passkey (the hub asks for it, and the step-up sheet follows); every other one
// is approved on the iPhone, whose Secure Enclave signs the answer.

export function ConfirmsPage() {
  const { t } = useTranslation()
  const confirms = useConfirms()
  const now = useNow(10_000)
  const showSkeleton = useDelayed(confirms.isPending)
  const items = openConfirms(confirms.data, now)
  return (
    <Page title={t('confirms.title')} back={{ to: '/account', label: t('tab.account') }} largeTitle={false}>
      <PageTitle>{t('confirms.title')}</PageTitle>
      {confirms.error && !confirms.data ? (
        <ErrorState text={errorText(confirms.error, t)} onRetry={() => void confirms.refetch()} />
      ) : !confirms.data ? (
        showSkeleton && <SkeletonRows rows={3} />
      ) : items.length === 0 ? (
        <EmptyState compact icon={ShieldCheck} title={t('confirms.empty.title')} text={t('confirms.empty.text')} />
      ) : (
        <>
          <p className="px-4 pb-6 type-footnote text-label-2">{t('confirms.intro')}</p>
          {items.map((c) => (
            <ConfirmCard key={c.id} confirm={c} now={now} />
          ))}
        </>
      )}
    </Page>
  )
}

/** The hub's refusals of an answer and their words: answered or ended meanwhile, gone, or needs the phone. */
const REFUSALS: Record<string, string> = {
  decided: 'confirms.refused.decided',
  expired: 'confirms.refused.expired',
  not_found: 'confirms.refused.not_found',
  device_required: 'confirms.device_only',
}

function ConfirmCard({ confirm: c, now }: { confirm: Confirm; now: number }) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const [busy, setBusy] = useState<Decision>()
  const web = canApproveHere(c)

  const forget = () =>
    qc.setQueryData<ConfirmList>(qk.confirms, (l) => l && { ...l, confirms: (l.confirms ?? []).filter((x) => x.id !== c.id) })

  const decide = async (decision: Decision) => {
    setBusy(decision)
    try {
      const send = async () => {
        await api.post(`/me/confirms/${seg(c.id)}`, { decision })
        return true
      }
      // Denying needs nothing but the session; approving asks for a fresh passkey first (403 step_up_required).
      const done = decision === 'approved' ? await withStepUp(send, t('stepup.action.confirm', { module: c.module_name })) : await send()
      if (!done) return
      forget()
      toast(t(decision === 'approved' ? 'confirms.approved' : 'confirms.denied'))
      void qc.invalidateQueries({ queryKey: qk.confirms })
    } catch (err) {
      const known = Object.keys(REFUSALS).find((code) => isApiError(err, code))
      toast(known ? t(REFUSALS[known]) : errorText(err, t), 'warning')
      // Whatever the refusal, the list is stale: read it again.
      if (known) void qc.invalidateQueries({ queryKey: qk.confirms })
    } finally {
      setBusy(undefined)
    }
  }

  const lines = c.lines ?? []
  return (
    <Section
      header={c.module_name}
      id={`confirm-${c.id}`}
      footer={t('confirms.expires', { time: fmtRelative(c.expires_at, lang, now) })}
      className="mt-8"
    >
      <div className="px-4 py-3.5">
        <p className="type-headline text-pretty break-words">{c.title}</p>
        {lines.length > 0 && (
          <ul className="mt-1.5 flex flex-col gap-0.5 type-subheadline text-label-2">
            {lines.map((line, i) => (
              <li key={i} className="break-words">
                {line}
              </li>
            ))}
          </ul>
        )}
        {!web && <p className="mt-3 type-subheadline">{t('confirms.device_only')}</p>}
      </div>
      {c.code && <Row title={t('confirms.code')} subtitle={t('confirms.code.hint')} trailing={<RowValue className="font-mono tracking-wider">{c.code}</RowValue>} />}
      {c.receiver && (
        <Row
          title={t('confirms.receiver', { name: c.receiver.name })}
          subtitle={t('confirms.fingerprint', { fingerprint: ltr(c.receiver.fingerprint, lang) })}
          wrap
        />
      )}
      {web && (
        <Row
          accent
          title={t('confirms.approve')}
          aria-label={t('confirms.approve.label', { title: c.title })}
          disabled={busy !== undefined}
          onClick={() => void decide('approved')}
        />
      )}
      <Row
        destructive
        title={t('confirms.deny')}
        aria-label={t('confirms.deny.label', { title: c.title })}
        disabled={busy !== undefined}
        onClick={() => void decide('denied')}
      />
    </Section>
  )
}

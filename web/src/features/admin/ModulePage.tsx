import {
  ActionSheet,
  api,
  Button,
  ButtonLink,
  CheckList,
  count,
  ErrorState,
  errorText,
  fmtDate,
  fmtDateTime,
  fmtRelative,
  IconTile,
  needed,
  Page,
  quote,
  refresh as readAgain,
  Row,
  RowValue,
  Section,
  seg,
  Sheet,
  SheetFooter,
  Skeleton,
  StatusPill,
  toast,
  useLang,
  useNow,
  usePageTitleRef,
  useStepUp,
  settle,
  useOpening,
  useRefresh,
  adminAccountsQuery,
  BarSections,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { ArrowUpCircle, CircleCheck, ExternalLink, Eye, KeyRound, Play, RotateCcw, Square, Trash2, TriangleAlert } from 'lucide-react'
import { useState, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useParams } from 'react-router'
import { ModuleTile } from '@/components/ui/tile'
import { shortCommit } from '@/lib/format'
import { repoURL } from '@/lib/links'
import { alertsOf, type ModuleAlerts } from '@/lib/alerts'
import { adminModulesQuery, alertsQuery, fetchRelease, keptQuery, qk, useAdminModules, useAlerts, useRelease } from '@/lib/queries'
import { updateLook } from '@/lib/release'
import { moduleTone } from '@/lib/status'
import { adminName } from '@/lib/tabs'
import type { AdminModule, Job } from '@/lib/types'
import { JobView } from './JobView'
import { ModuleResources } from './ModuleResources'
import { SecretsSheet } from './SecretsSheet'
import { VisibilitySheet } from './VisibilitySheet'
import { WorkersSection } from './WorkersSection'

// One module for the superadmin (/admin/modules/:id, DESIGN.md §8.7.2): where it comes from, who may switch it on,
// and the deployer's actions. Every action needs a fresh passkey and shows its job.

type Action = 'stop' | 'start' | 'rollback'

interface OpenJob {
  id: string
  kind: string
}

export function ModulePage() {
  const { t } = useTranslation()
  const lang = useLang()
  const { id = '' } = useParams()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const refresh = useRefresh()
  const access = useOpening<true>()
  const modules = useAdminModules()
  const alerts = useAlerts()
  const now = useNow()
  const [confirm, setConfirm] = useState<Action>()
  const [removing, setRemoving] = useState(false)
  const [secrets, setSecrets] = useState(false)
  const [visibility, setVisibility] = useState(false)
  const [job, setJob] = useState<OpenJob>()
  // A module that is gone keeps its page until the one it leads to is there.
  const [leaving, setLeaving] = useState<AdminModule>()
  const m = modules.data?.find((x) => x.id === id) ?? leaving
  const back = { to: '/admin', label: t('tab.admin') }

  if (!modules.data) {
    return (
      <Page title={t('tab.admin')} back={back} largeTitle={false}>
        {modules.error && <ErrorState text={errorText(modules.error, t)} onRetry={() => refresh(qk.adminModules)} />}
      </Page>
    )
  }
  if (!m) {
    return (
      <Page title={t('module.not_found')} back={back} largeTitle={false}>
        <ErrorState
          title={t('module.not_found')}
          action={
            <ButtonLink to="/admin" variant="tinted" size="lg">
              {t('tab.admin')}
            </ButtonLink>
          }
        />
      </Page>
    )
  }

  const name = quote(adminName(m, lang), lang)
  const run = async (action: Action) => {
    try {
      const res = await withStepUp(() => api.post<Job | undefined>(`/admin/modules/${seg(m.id)}/${action}`, {}), t(`stepup.action.${action}`, { module: name }))
      if (res === undefined) return
      await afterAction(res, action)
    } catch (err) {
      toast(errorText(err, t), 'warning')
    }
  }
  const remove = async (wipe: boolean) => {
    try {
      const res = await withStepUp(
        () => api.del<Job | undefined>(`/admin/modules/${seg(m.id)}`, undefined, { query: { data: wipe ? 'wipe' : 'keep' } }),
        t('stepup.action.remove', { module: name }),
      )
      if (res === undefined) return
      await afterAction(res, 'remove')
    } catch (err) {
      toast(errorText(err, t), 'warning')
    }
  }
  /** afterAction opens the job's sheet; an answer without a job just refreshes the module. */
  const afterAction = async (res: Job | undefined | null, kind: string) => {
    if (res && typeof res === 'object' && 'id' in res && res.id) {
      qc.setQueryData(qk.job(res.id), res)
      setJob({ id: res.id, kind })
    } else {
      await ended(kind)
      if (kind !== 'remove') toast(t('common.done'))
    }
  }
  /** ended reads the modules again once something is done with this one; «Admin» opens with the list that lacks it. */
  const ended = async (kind: string | undefined) => {
    if (kind !== 'remove') return refresh(qk.adminModules)
    setLeaving(m)
    // Should it fail, the list is read again there.
    await qc.invalidateQueries({ queryKey: qk.adminModules, refetchType: 'none' })
    await readAgain(qc, () => [adminModulesQuery, alertsQuery, needed(keptQuery)], { pick: () => true, own: true })
    setJob(undefined)
    await navigate('/admin', { replace: true })
  }

  const running = m.state === 'running' || m.state === 'deploying'
  const github = repoURL(m.repo)
  return (
    <Page title={adminName(m, lang)} back={back} largeTitle={false}>
      <Header module={m} />
      {m.state === 'failed' && (
        <div role="status" className="mt-6 flex gap-3 rounded-lg bg-surface-1 p-4">
          <TriangleAlert aria-hidden className="mt-0.5 size-6 shrink-0 text-danger" />
          <div className="min-w-0 flex-1">
            <p className="type-headline">{t('module.failed.title', { module: name })}</p>
            <p className="mt-1 type-subheadline text-label-2">{t('module.failed.text')}</p>
            <Button className="mt-3" variant="tinted" size="sm" onClick={() => setConfirm('start')}>
              {t('module.start')}
            </Button>
          </div>
        </div>
      )}

      <AlertRows alerts={alertsOf(alerts.data, m.id)} />

      <Section header={t('module.source')} className="mt-8">
        <Row
          title={t('module.repo')}
          subtitle={
            github ? (
              <a href={github} target="_blank" rel="noreferrer noopener" className="inline-flex max-w-full items-center gap-1 text-accent-text hover:underline">
                <span dir="ltr" className="truncate font-mono text-[14px]">{m.repo}</span>
                <ExternalLink aria-hidden className="size-3.5 shrink-0" />
              </a>
            ) : (
              <span dir="ltr" className="font-mono text-[14px]">{m.repo}</span>
            )
          }
        />
        {/* A module deployed from a folder by an earlier version runs from it until its next update, which builds the root. */}
        {m.path && <Row title={t('module.path')} trailing={<span dir="ltr" className="truncate font-mono text-[15px]">{m.path}</span>} />}
        <Row title={t('module.commit')} trailing={<span dir="ltr" className="font-mono text-[15px]">{shortCommit(m.commit)}</span>} />
        <Row title={t('module.deployed')} trailing={<span className="truncate">{fmtRelative(m.deployed_at, lang, now)}</span>} />
      </Section>

      <Section header={t('module.access')} className="mt-8">
        <Row
          onClick={() => void access.open(true, settle(qc, () => [adminAccountsQuery]), () => setVisibility(true))}
          waiting={access.waiting}
          iconInset
          leading={<IconTile icon={Eye} color="indigo" />}
          title={t('module.visibility')}
          trailing={<RowValue>{m.visibility.all ? t('module.visibility.all') : t('module.visibility.some', { count: (m.visibility.accounts ?? []).length })}</RowValue>}
          chevron
        />
        <Row iconInset leading={<span className="w-[30px]" />} title={t('module.enabled_in')} trailing={<RowValue className="tabular-nums">{count(m.enabled_in)}</RowValue>} />
      </Section>

      {/* The module's sessions (workers), only for a module that declares them: no other is asked. */}
      {m.workers && <WorkersSection moduleId={m.id} />}

      <ModuleResources id={m.id} />

      <Section header={t('module.manage')} className="mt-8">
        <UpdateRows module={m} />
        <Row onClick={() => setSecrets(true)} iconInset leading={<IconTile icon={KeyRound} color="orange" />} title={t('module.secrets')} chevron />
        {running ? (
          <Row onClick={() => setConfirm('stop')} iconInset leading={<IconTile icon={Square} color="gray" />} title={t('module.stop')} />
        ) : (
          <Row onClick={() => setConfirm('start')} iconInset leading={<IconTile icon={Play} color="green" />} title={t('module.start')} />
        )}
        <Row onClick={() => setConfirm('rollback')} iconInset leading={<IconTile icon={RotateCcw} color="purple" />} title={t('module.rollback')} />
      </Section>

      <Section className="mt-8" footer={t('module.remove.footer')}>
        <Row onClick={() => setRemoving(true)} iconInset leading={<IconTile icon={Trash2} color="red" />} title={t('module.remove', { module: adminName(m, lang) })} destructive />
      </Section>

      <ActionSheet
        open={!!confirm}
        title={confirm ? t(`module.${confirm}.confirm`, { module: name }) : ''}
        text={confirm ? t(`module.${confirm}.text`) : undefined}
        action={confirm ? t(`module.${confirm}`) : ''}
        destructive={confirm !== 'start'}
        onConfirm={() => {
          const a = confirm
          setConfirm(undefined)
          if (a) void run(a)
        }}
        onCancel={() => setConfirm(undefined)}
      />
      <RemoveSheet open={removing} module={m} onClose={() => setRemoving(false)} onRemove={(wipe) => void remove(wipe)} />
      <SecretsSheet open={secrets} module={m} onClose={() => setSecrets(false)} />
      <VisibilitySheet open={visibility} module={m} onClose={() => setVisibility(false)} />
      <JobSheet
        job={job}
        module={m}
        onClose={() => setJob(undefined)}
        onEnd={async (j) => {
          const gone = j.state === 'succeeded' && job?.kind === 'remove'
          await ended(gone ? 'remove' : undefined)
          if (gone) toast(t('module.removed', { module: name }))
        }}
      />
    </Page>
  )
}

/** ModuleBars is the page on its way: the module's tile, name and state, then its sections. */
export function ModuleBars() {
  const { t } = useTranslation()
  return (
    <Page title="" back={{ to: '/admin', label: t('tab.admin') }} largeTitle={false} busy>
      <div aria-hidden className="flex flex-col items-center pt-4">
        <Skeleton className="size-16 rounded-lg" />
        <Skeleton className="mt-4 h-6 w-40" />
        <Skeleton className="mt-4 h-5 w-24" />
        <Skeleton className="mt-4 h-3 w-56" />
      </div>
      <BarSections sections={[{ rows: 3, header: true, icon: false, subtitle: false, value: true }, { rows: 2, header: true, subtitle: false, value: true }, { rows: 3, header: true }, { rows: 5, header: true, subtitle: false }]} />
    </Page>
  )
}

/**
 * UpdateRows is a module's update: "Update: v1.0.0 → v1.1.0", or that the latest version runs, with "Check again", which
 * reads the repo again. The page does not wait for the deployer, which asks GitHub: the row has its place and its height
 * from the first frame and only its words change; "What's new" is at its end.
 */
export function UpdateRows({ module: m }: { module: AdminModule }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const release = useRelease(m.id)
  const [checking, setChecking] = useState(false)
  const look = updateLook(release.data)
  const to = `/admin/deploy?module=${encodeURIComponent(m.id)}`
  const checkAgain = async () => {
    setChecking(true)
    try {
      qc.setQueryData(qk.release(m.id), await fetchRelease(m.id, true))
    } catch (err) {
      toast(errorText(err, t), 'warning')
    } finally {
      setChecking(false)
    }
  }

  const latest = look.kind === 'latest' && (look.tag ? t('module.update.latest', { version: look.tag }) : t('module.update.latest_commit', { commit: look.commit }))
  if (latest) {
    return (
      <Row
        {...PLACE}
        leading={<IconTile icon={CircleCheck} color="green" />}
        title={latest}
        trailing={
          <>
            <Button variant="plain" size="sm" loading={checking} onClick={() => void checkAgain()}>
              {t('module.update.check')}
            </Button>
            {ARROW}
          </>
        }
      />
    )
  }
  const url = look.kind === 'update' ? look.url : undefined
  return (
    <div className="fh-row relative [--row-inset:60px]">
      <Row
        {...PLACE}
        to={to}
        leading={<IconTile icon={ArrowUpCircle} color="blue" />}
        title={look.kind === 'update' ? t('module.update.to', { from: look.from, to: look.to }) : t(release.isPending ? 'module.update.checking' : 'module.update')}
        trailing={
          url ? (
            <span aria-hidden className="invisible px-4 type-subheadline">
              {t('module.update.news')}
            </span>
          ) : (
            release.isPending && ARROW
          )
        }
        chevron={!release.isPending}
      />
      {/* Over its room in the row: a link in a link is none. */}
      {url && (
        <a href={url} target="_blank" rel="noreferrer noopener" className="absolute inset-y-0 end-9 inline-flex items-center gap-1 px-2 type-subheadline text-accent-text hover:underline">
          {t('module.update.news')}
          <ExternalLink aria-hidden className="size-3.5 shrink-0" />
        </a>
      )}
    </div>
  )
}

/** ARROW keeps the place of the chevron, which comes with the words of an update. */
const ARROW = <span aria-hidden className="w-4" />

/** The update row's place: the same height whatever it says, two lines at most. */
const PLACE = { className: 'h-[60px]', titleClassName: 'line-clamp-2 type-subheadline', iconInset: true, wrap: true }

/** AlertRows lists the families (by account id only) the module has not worked for in the last 15 minutes or more. */
function AlertRows({ alerts }: { alerts: ModuleAlerts }) {
  const { t } = useTranslation()
  const lang = useLang()
  if (!alerts.whole && alerts.accounts.length === 0) return null
  return (
    <Section header={t('module.alerts')} footer={t('alerts.footer')} className="mt-8">
      {alerts.whole && (
        <Row
          iconInset
          leading={<IconTile icon={TriangleAlert} color="red" />}
          title={t('module.alerts.down')}
          subtitle={t('alerts.since', { time: fmtDateTime(alerts.whole.since, lang) })}
        />
      )}
      {alerts.accounts.map((a) => (
        <Row
          key={a.account}
          iconInset
          leading={<IconTile icon={TriangleAlert} color="red" />}
          title={<span dir="ltr">{a.account}</span>}
          titleClassName="font-mono text-[15px]"
          subtitle={t('alerts.since', { time: fmtDateTime(a.since, lang) })}
        />
      ))}
    </Section>
  )
}

function Header({ module: m }: { module: AdminModule }) {
  const { t } = useTranslation()
  const lang = useLang()
  const titleRef = usePageTitleRef()
  return (
    <div className="flex flex-col items-center pt-4 text-center">
      <ModuleTile id={m.id} size="lg" />
      <h1 ref={titleRef as RefObject<HTMLHeadingElement>} className="mt-3 type-title-1">
        {adminName(m, lang)}
      </h1>
      <div className="mt-2">
        <StatusPill tone={moduleTone(m.state)}>{t(`module.state.${m.state}`)}</StatusPill>
      </div>
      <p className="mt-2 type-footnote text-label-2">
        {t('module.version', { version: m.version })} · {t('module.since', { date: fmtDate(m.deployed_at, lang) })}
      </p>
    </div>
  )
}

function RemoveSheet({ open, module: m, onClose, onRemove }: { open: boolean; module: AdminModule; onClose: () => void; onRemove: (wipe: boolean) => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  // The deployer needs an explicit choice: nothing is picked until the superadmin picks it.
  const [data, setData] = useState<'keep' | 'wipe'>()
  return (
    <Sheet open={open} onClose={onClose} title={t('module.remove', { module: adminName(m, lang) })}>
      <p className="mb-5 px-1 type-subheadline text-label-2">{t('module.remove.text', { module: quote(adminName(m, lang), lang) })}</p>
      <Section>
        <CheckList<'keep' | 'wipe'>
          label={t('module.remove.data')}
          options={[
            { value: 'keep', label: t('module.remove.keep'), description: t('module.remove.keep.text') },
            { value: 'wipe', label: t('module.remove.wipe'), description: t('module.remove.wipe.text') },
          ]}
          selected={data ? [data] : []}
          onToggle={setData}
        />
      </Section>
      <SheetFooter>
        <Button
          variant="destructive-filled"
          size="lg"
          disabled={!data}
          onClick={() => {
            if (!data) return
            onClose()
            onRemove(data === 'wipe')
          }}
        >
          {data === 'wipe' ? t('module.remove.button.wipe') : t('module.remove.button')}
        </Button>
      </SheetFooter>
    </Sheet>
  )
}

function JobSheet({ job, module: m, onClose, onEnd }: { job?: OpenJob; module: AdminModule; onClose: () => void; onEnd: (j: Job) => Promise<void> }) {
  const { t } = useTranslation()
  const lang = useLang()
  const name = quote(adminName(m, lang), lang)
  const [ok, setOk] = useState<string>()
  return (
    <Sheet open={!!job} onClose={onClose} title={job ? t(`job.title.${job.kind}`, { module: name }) : ''}>
      {job && (
        <>
          <JobView
            key={job.id}
            jobId={job.id}
            doneText={t(`job.done.${job.kind}`, { module: name })}
            onEnd={async (j) => {
              await onEnd(j)
              if (j.state === 'succeeded') setOk(j.id)
            }}
          />
          {/* Closing never stops the job; the cross closes it at any time, Done after it worked. */}
          {ok === job.id && (
            <SheetFooter>
              <Button variant="filled" size="lg" onClick={onClose}>
                {t('common.done')}
              </Button>
            </SheetFooter>
          )}
        </>
      )}
    </Sheet>
  )
}

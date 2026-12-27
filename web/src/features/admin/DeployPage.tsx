import {
  api,
  Button,
  cn,
  ErrorState,
  errorText,
  fade,
  inlineSign,
  label,
  Page,
  quote,
  Rich,
  Row,
  Section,
  seg,
  Skeleton,
  Spinner,
  spring,
  TextField,
  useLang,
  useNow,
  useStepUp,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { CircleCheck, CircleX, ShieldOff, TriangleAlert } from 'lucide-react'
import { AnimatePresence, motion } from 'motion/react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useSearchParams } from 'react-router'
import { ModuleTile } from '@/components/ui/tile'
import { shortCommit } from '@/lib/format'
import { normalizeRepo } from '@/lib/links'
import { qk, useAdminModules, usePlan, useRelease } from '@/lib/queries'
import { abbrevCommit, isInstalled, updateRef } from '@/lib/release'
import { adminName } from '@/lib/tabs'
import type { Job, Manifest, PlanResponse } from '@/lib/types'
import { JobView } from './JobView'

// Install or update a module (docs/SECURITY.md §5): where it comes from → the deployer's plan (the commit,
// the manifest, the static checks) → deploy with step-up → the job, step by step. /admin/deploy?module=<id> starts
// an update from the module's own repo: it plans the latest release tag at once, or the allowed branch of a
// repo without releases; when the deployer cannot tell, the form comes first, at main. A module is always its repo's
// root: there is no folder to name. A plan of the version that runs offers no deploy.

interface Source {
  repo: string
  ref: string
}

type Step = { kind: 'source'; source?: Source } | { kind: 'plan'; source: Source } | { kind: 'job'; source: Source; jobId: string; id: string; name: string }

export function DeployPage() {
  const { t } = useTranslation()
  const lang = useLang()
  const [search] = useSearchParams()
  const updating = search.get('module') ?? ''
  const modules = useAdminModules()
  const current = modules.data?.find((m) => m.id === updating)
  const release = useRelease(updating, !!current)
  const latest = updateRef(release.data)
  // Until a step is taken, an update starts with the plan of the latest release, once the deployer has said which.
  const [taken, setStep] = useState<Step>()
  const waiting = !taken && !!updating && (modules.isPending || (!!current && release.isPending))
  const step: Step = taken ?? (current && latest ? { kind: 'plan', source: { repo: current.repo, ref: latest } } : { kind: 'source' })
  const title = current ? t('deploy.update.title', { module: quote(adminName(current, lang), lang) }) : t('deploy.title')
  // Each step starts at its top, with the large title in view: the page may still be scrolled from the step before,
  // or by iOS around its keyboard.
  const go = (next: Step) => {
    setStep(next)
    window.scrollTo(0, 0)
  }

  return (
    <Page title={title} back={current ? { to: `/admin/modules/${encodeURIComponent(current.id)}`, label: adminName(current, lang) } : { to: '/admin', label: t('tab.admin') }}>
      <AnimatePresence mode="wait" initial={false}>
        <motion.div key={waiting ? 'waiting' : step.kind} initial={{ opacity: 0, x: 16 * inlineSign() }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0 }} transition={spring.smooth}>
          {waiting && <Skeleton className="h-48 w-full rounded-lg" />}
          {!waiting && step.kind === 'source' && (
            <SourceForm initial={step.source ?? (current ? { repo: current.repo, ref: 'main' } : undefined)} onPlan={(source) => go({ kind: 'plan', source })} />
          )}
          {step.kind === 'plan' && (
            <PlanView
              source={step.source}
              updating={updating}
              onEdit={() => go({ kind: 'source', source: step.source })}
              onStarted={(jobId, id, name) => go({ kind: 'job', source: step.source, jobId, id, name })}
            />
          )}
          {step.kind === 'job' && (
            <Deploying jobId={step.jobId} id={step.id} name={step.name} updating={!!updating} onRetry={() => go({ kind: 'plan', source: step.source })} />
          )}
        </motion.div>
      </AnimatePresence>
    </Page>
  )
}

/**
 * settleViewport undoes what iOS can leave behind when its keyboard closes over a short page: the visual viewport stays
 * moved up (WebKit bug 300523), and the fixed nav bar and the large title then sit under the status bar. A 1 px nudge
 * makes WebKit lay the page out again; where the viewport is where it belongs, nothing happens.
 */
function settleViewport() {
  window.setTimeout(() => {
    const vv = window.visualViewport
    if (!vv || vv.offsetTop === 0 || document.activeElement instanceof HTMLInputElement) return
    window.scrollBy(0, 1)
    window.scrollBy(0, -1)
  }, 350)
}

/** SourceForm asks where the module comes from: the repo (its root) and the branch, tag or commit. */
export function SourceForm({ initial, onPlan }: { initial?: Source; onPlan: (s: Source) => void }) {
  const { t } = useTranslation()
  const [repo, setRepo] = useState(initial?.repo ?? '')
  const [ref, setRef] = useState(initial?.ref ?? 'main')
  // The repo is judged when "Check" is pressed, never while it is typed or left empty (the button is off then);
  // typing again clears the verdict.
  const [checked, setChecked] = useState(false)
  const normalized = normalizeRepo(repo)
  const error = checked && !normalized ? t('deploy.repo.invalid') : undefined
  const submit = () => {
    if (!repo.trim()) return
    setChecked(true)
    if (normalized) onPlan({ repo: normalized, ref: ref.trim() || 'main' })
  }
  return (
    <form
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        submit()
      }}
      onBlur={settleViewport}
    >
      <p className="-mt-2 mb-6 px-1 type-subheadline text-label-2">{t('deploy.intro')}</p>
      <div className="flex flex-col gap-5">
        <TextField
          label={t('deploy.repo')}
          value={repo}
          onChange={(e) => {
            setRepo(e.target.value)
            setChecked(false)
          }}
          placeholder="owner/repo"
          error={error}
          mono
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          // Not on a phone: the keyboard would come up over the page and move it (settleViewport).
          autoFocus={!initial && window.matchMedia('(pointer: fine)').matches}
        />
        <TextField
          label={t('deploy.ref')}
          hint={t('deploy.ref.hint')}
          value={ref}
          onChange={(e) => setRef(e.target.value)}
          mono
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
        />
      </div>
      <Button type="submit" className="mt-8" variant="filled" size="lg" disabled={!repo.trim()}>
        {t('deploy.check')}
      </Button>
    </form>
  )
}

export function PlanView({
  source,
  updating,
  onEdit,
  onStarted,
}: {
  source: Source
  updating: string
  onEdit: () => void
  onStarted: (jobId: string, id: string, name: string) => void
}) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const plan = usePlan(source.repo, source.ref, true)
  const modules = useAdminModules()
  // The module the plan would replace, and its release check for the installed tag.
  const target = (modules.data ?? []).find((x) => x.id === plan.data?.manifest.id)
  const release = useRelease(target?.id ?? '', !!target)
  const [secrets, setSecrets] = useState<Record<string, string>>({})
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()

  if (plan.error) {
    return (
      <ErrorState
        compact
        text={errorText(plan.error, t)}
        action={
          <div className="flex flex-col gap-2">
            <Button variant="tinted" size="lg" onClick={() => void plan.refetch()}>
              {t('common.retry')}
            </Button>
            <Button variant="plain" size="lg" onClick={onEdit}>
              {t('deploy.edit')}
            </Button>
          </div>
        }
      />
    )
  }
  if (!plan.data) return <Planning source={source} />

  const p: PlanResponse = plan.data
  const m: Manifest = p.manifest
  const problems = p.problems ?? []
  const fatal = !p.allowed || problems.some((x) => x.fatal)
  const exists = !!target
  // The version that runs has nothing to deploy: no button, whatever the source (the deployer refuses it too).
  const installed = isInstalled(p, target)
  const names = installed ? [] : (m.secrets ?? [])
  const from = target && (release.data?.installed.tag || target.tag || abbrevCommit(target.commit))
  const to = p.tag || abbrevCommit(p.commit)

  const deploy = async () => {
    setBusy(true)
    setError(undefined)
    try {
      const values = Object.fromEntries(Object.entries(secrets).filter(([, v]) => v !== ''))
      const job = await withStepUp(
        () =>
          api.post<Job>(`/admin/modules/${seg(m.id)}/deploy`, {
            repo: source.repo,
            commit: p.commit,
            ...(p.tag ? { tag: p.tag } : {}),
            ...(Object.keys(values).length > 0 ? { secrets: values } : {}),
          }),
        t(exists ? 'stepup.action.update' : 'stepup.action.install', { module: quote(m.name || m.id, lang) }),
      )
      if (!job) return
      qc.setQueryData(qk.job(job.id), job)
      onStarted(job.id, m.id, m.name || m.id)
    } catch (err) {
      setError(errorText(err, t))
    } finally {
      setBusy(false)
    }
  }

  if (!p.allowed) {
    return (
      <div>
        <div className="flex flex-col items-center px-4 pt-4 text-center">
          <span className="inline-flex size-[72px] items-center justify-center rounded-full bg-fill">
            <ShieldOff aria-hidden className="size-8 text-warning" strokeWidth={1.75} />
          </span>
          <h2 className="mt-4 type-title-3">{t('deploy.not_allowed.title')}</h2>
          <p className="mt-1.5 max-w-sm type-subheadline text-label-2">
            <Rich text={t('deploy.not_allowed.text', { pattern: `${source.repo.split('/').slice(0, 3).join('/')}@${source.ref}` })} />
          </p>
        </div>
        <Button className="mt-8" variant="tinted" size="lg" onClick={onEdit}>
          {t('deploy.edit')}
        </Button>
      </div>
    )
  }

  const reads = (m.tools ?? []).filter((x) => x.access !== 'write').length
  const writes = (m.tools ?? []).filter((x) => x.access === 'write').length
  const processes = Object.keys(m.processes ?? {})
  return (
    <div>
      <div className="flex flex-col items-center text-center">
        <motion.span initial={{ scale: 0.85, opacity: 0 }} animate={{ scale: 1, opacity: 1 }} transition={spring.success}>
          <ModuleTile id={m.id} size="lg" />
        </motion.span>
        <h2 className="mt-3 type-title-2">{m.name || m.id}</h2>
        <p dir="ltr" className="mt-0.5 font-mono text-[13px] text-label-2">
          {m.id} · v{m.version}
        </p>
        {m.description && <p className="mt-2 max-w-sm type-subheadline text-label-2">{m.description}</p>}
        {target && p.commit && (installed ? <Installed name={from ?? to} commit={abbrevCommit(p.commit)} /> : <FromTo from={from ?? ''} to={to} fromCommit={abbrevCommit(target.commit)} toCommit={abbrevCommit(p.commit)} />)}
      </div>

      {problems.length > 0 && (
        <Section header={t('deploy.problems')} className="mt-8">
          {problems.map((x, i) => (
            <Row
              key={`${x.code}-${i}`}
              iconInset
              leading={
                x.fatal ? <CircleX aria-hidden className="mx-[3px] size-6 text-danger" /> : <TriangleAlert aria-hidden className="mx-[3px] size-6 text-warning" />
              }
              title={x.message}
              subtitle={<span dir="ltr" className="font-mono text-[12px]">{x.code}</span>}
            />
          ))}
        </Section>
      )}

      <Section header={t('deploy.inside')} className="mt-8">
        <Row
          title={t('deploy.commit')}
          trailing={<span dir="ltr" className="font-mono text-[15px]">{shortCommit(p.commit)}</span>}
        />
        <Row title={t('deploy.tools')} subtitle={t('deploy.tools.split', { reads, writes })} trailing={<span className="tabular-nums">{(m.tools ?? []).length}</span>} />
        <Fact title={t('deploy.storage')}>
          {[m.storage.volume ? t('deploy.storage.volume') : '', m.storage.database ? t('deploy.storage.db', { db: m.storage.database }) : '']
            .filter(Boolean)
            .join(' · ') || t('deploy.none')}
        </Fact>
        <Fact title={t('deploy.processes')}>{processes.length > 0 ? processes.join(', ') : t('deploy.none')}</Fact>
        <Fact title={t('deploy.egress')}>{(m.egress ?? []).length > 0 ? (m.egress ?? []).join(', ') : t('deploy.none')}</Fact>
        <Fact title={t('deploy.setup')}>{(m.setup ?? []).length > 0 ? (m.setup ?? []).map((f) => label(f.label, lang) || f.key).join(', ') : t('deploy.none')}</Fact>
      </Section>

      {names.length > 0 && (
        <Section header={t('deploy.secrets')} footer={t(exists ? 'deploy.secrets.update' : 'deploy.secrets.new')} className="mt-8" cardClassName="bg-transparent overflow-visible">
          <div className="flex flex-col gap-4">
            {names.map((n) => (
              <TextField
                key={n}
                label={n}
                secret
                mono
                value={secrets[n] ?? ''}
                onChange={(e) => setSecrets((s) => ({ ...s, [n]: e.target.value }))}
                autoComplete="new-password"
                autoCapitalize="none"
                autoCorrect="off"
                spellCheck={false}
              />
            ))}
          </div>
        </Section>
      )}

      {updating && m.id !== updating && <p className="mt-6 px-1 type-footnote text-warning-text">{t('deploy.other_id', { id: m.id })}</p>}
      {error && (
        <p role="alert" className="mt-6 px-1 type-footnote text-danger-text">
          {error}
        </p>
      )}
      <div className="mt-8 flex flex-col gap-2">
        {!installed && (
          <Button variant="filled" size="lg" disabled={fatal} loading={busy} onClick={() => void deploy()}>
            {exists ? t('deploy.update.button', { module: quote(m.name || m.id, lang) }) : t('deploy.install.button', { module: quote(m.name || m.id, lang) })}
          </Button>
        )}
        {fatal && !installed && <p className="px-1 text-center type-footnote text-label-2">{t('deploy.blocked')}</p>}
        <Button variant={installed ? 'tinted' : 'plain'} size="lg" onClick={onEdit}>
          {t('deploy.edit')}
        </Button>
      </div>
    </div>
  )
}

/** FromTo is what an update replaces: "v1.0.0 → v1.1.0", the commits under it. */
function FromTo({ from, to, fromCommit, toCommit }: { from: string; to: string; fromCommit: string; toCommit: string }) {
  return (
    <div className="mt-4">
      <p dir="ltr" className="type-headline">
        {from} → {to}
      </p>
      {(from !== fromCommit || to !== toCommit) && (
        <p dir="ltr" className="mt-0.5 font-mono text-[13px] text-label-2">
          {fromCommit} → {toCommit}
        </p>
      )}
    </div>
  )
}

/** Installed says the plan is the version that runs: there is nothing to update. */
function Installed({ name, commit }: { name: string; commit: string }) {
  const { t } = useTranslation()
  return (
    <div className="mt-4 flex flex-col items-center gap-1" role="status">
      <p className="inline-flex items-center gap-1.5 type-headline">
        <CircleCheck aria-hidden className="size-5 text-success" />
        {t('deploy.installed')}
      </p>
      <p dir="ltr" className="font-mono text-[13px] text-label-2">{name === commit ? commit : `${name} · ${commit}`}</p>
    </div>
  )
}

/**
 * Planning waits for the deployer: it fetches the repo, so a plan can take minutes. There is no client timeout; the
 * elapsed time shows it is still going.
 */
function Planning({ source }: { source: Source }) {
  const { t } = useTranslation()
  const [start] = useState(() => Date.now())
  const now = useNow(1000)
  const secs = Math.max(0, Math.floor((now - start) / 1000))
  return (
    <div className="flex flex-col items-center gap-4 pt-10 pb-6 text-center" role="status">
      <Spinner size="lg" />
      <p className="type-headline">{t('deploy.planning')}</p>
      <p dir="ltr" className="font-mono text-[13px] text-label-2">
        {source.repo}@{source.ref}
      </p>
      <p className="type-footnote text-label-2 tabular-nums" aria-live="off">
        {Math.floor(secs / 60)}:{String(secs % 60).padStart(2, '0')}
        {secs >= 10 ? ` · ${t('deploy.planning.slow')}` : ''}
      </p>
    </div>
  )
}

function Fact({ title, children }: { title: string; children: ReactNode }) {
  return <Row title={title} subtitle={children} subtitleLines={2} />
}

function Deploying({ jobId, id, name, updating, onRetry }: { jobId: string; id: string; name: string; updating: boolean; onRetry: () => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [ended, setEnded] = useState<Job['state']>()
  return (
    <div>
      <p className="-mt-2 mb-6 px-1 type-subheadline text-label-2">
        {ended === 'succeeded' ? '' : t(updating ? 'deploy.job.updating' : 'deploy.job.installing', { module: quote(name, lang) })}
      </p>
      <JobView
        jobId={jobId}
        doneText={t(updating ? 'deploy.job.updated' : 'deploy.job.installed', { module: quote(name, lang) })}
        onEnd={(job) => {
          setEnded(job.state)
          void qc.invalidateQueries({ queryKey: qk.adminModules })
          void qc.invalidateQueries({ queryKey: qk.account })
        }}
      />
      <AnimatePresence>
        {ended && (
          <motion.div className="mt-8 flex flex-col gap-2" initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0 }} transition={fade.fast}>
            {ended === 'succeeded' ? (
              <>
                <Button variant="filled" size="lg" onClick={() => navigate(`/admin/modules/${encodeURIComponent(id)}`, { replace: true })}>
                  {t('deploy.job.open')}
                </Button>
                <p className={cn('px-1 text-center type-footnote text-label-2')}>{t('deploy.job.next')}</p>
              </>
            ) : (
              <>
                <Button variant="filled" size="lg" onClick={onRetry}>
                  {t('common.retry')}
                </Button>
                <Button variant="plain" size="lg" onClick={() => navigate('/admin')}>
                  {t('common.close')}
                </Button>
              </>
            )}
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  )
}

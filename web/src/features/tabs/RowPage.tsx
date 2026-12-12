import {
  ActionSheet,
  api,
  Button,
  ButtonLink,
  cn,
  errorText,
  ErrorState,
  isApiError,
  NotFoundPage,
  Page,
  Section,
  seg,
  Skeleton,
  toast,
  useAccount,
  useDelayed,
  useLang,
  usePageTitleRef,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { useState, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { Navigate, useParams } from 'react-router'
import { PeopleBlock } from '@/components/ui/people'
import { SectionTitle } from '@/components/ui/section-title'
import type { FormResult } from '@/lib/forms'
import { qk, tabPageKey, useTabDiscovery, useTabPage } from '@/lib/queries'
import { badgeClass, knownBlocks, moduleScreenPath, tabLabel, type TabAction, type TabActionResult, type TabBlock, type TabPage } from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'
import { FormSheet, type OpenForm } from './FormSheet'

// A row's own page (/tab/:id/:section/:row, DESIGN.md §8.9, CONTRACT.md "Tabs"): the header of the row, the module's
// blocks (text, facts, people; one of a type this app does not know is skipped), its actions and "Edit". Every string
// is a React text node. After an action the page and the list are read again; once the module says the row is gone
// (404), the person is taken back to the list.

/** RowTabPage is /tab/:id/:section/:row: the page of a row of a module that is in the tab bar. */
export function RowTabPage() {
  const { id = '' } = useParams()
  return <RowPageScreen key={id} />
}

/** RowModulePage is /module/:id/:section/:row: the same page for a module that is not in the tab bar. */
export function RowModulePage() {
  const { id = '' } = useParams()
  return <RowPageScreen key={id} />
}

function RowPageScreen() {
  const { id = '', section = '', row = '' } = useParams()
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const m = useAccount<FHAccount>().data?.modules?.find((x) => x.id === id)
  const base = m ? moduleScreenPath(m) : `/tab/${id}`
  const discovery = useTabDiscovery()
  const pagesOn = discovery.data?.tab_pages === true
  const page = useTabPage(id, section, row, lang, pagesOn)
  const showSkeleton = useDelayed(page.isPending)
  const [asking, setAsking] = useState<{ action: TabAction }>()
  const [form, setForm] = useState<OpenForm>()
  const [busy, setBusy] = useState(false)
  const label = m?.tab ? tabLabel(m.tab, lang) : ''
  const back = { to: base, label: label || t('tab.connect') }

  // A hub without pages never sent a row with one: the way here is a stale link.
  if (!discovery.isPending && !pagesOn) return <Navigate to={base} replace />
  const err = page.error
  // The row is gone (the module says `gone`): back to the list, which reads the tab again on arrival.
  if (isApiError(err, 'gone')) return <Navigate to={base} replace />
  if (isApiError(err) && err.status === 404) return <NotFoundPage />
  if (isApiError(err) && err.status === 403) {
    return (
      <Page title={label || t('tabpage.off.title')} back={back} largeTitle={false}>
        <ErrorState
          title={t('tabpage.off.title')}
          text={t('tabpage.off.text')}
          action={
            <ButtonLink to="/connect" variant="tinted" size="lg">
              {t('common.home')}
            </ButtonLink>
          }
        />
      </Page>
    )
  }

  const reload = () => qc.invalidateQueries({ queryKey: tabPageKey(id, section, row, lang) })
  const docKey = [...qk.tab(id), lang]

  const run = async (action: TabAction) => {
    setBusy(true)
    try {
      const res = await api.post<TabActionResult | undefined>(`/account/modules/${seg(id)}/tab/action`, { section, row, action: action.id }, { query: { lang } })
      if (res?.document) qc.setQueryData(docKey, res.document)
      else await qc.invalidateQueries({ queryKey: docKey })
      if (res?.toast) toast(res.toast)
      // The page is read again; a 404 then takes the person back to the list.
      await reload()
    } catch (e) {
      toast(isApiError(e, 'action_refused') ? e.message : errorText(e, t), 'warning')
      if (isApiError(e) && (e.status === 403 || e.status === 404)) await reload()
    } finally {
      setBusy(false)
    }
  }

  const choose = (action: TabAction) => {
    if (action.form) setForm({ module: id, form: action.form, title: action.title, opener: { section, row, action: action.id } })
    else if (action.confirm) setAsking({ action })
    else void run(action)
  }

  const formDone = async (res: FormResult | undefined) => {
    setForm(undefined)
    if (res?.document) qc.setQueryData(docKey, res.document)
    else await qc.invalidateQueries({ queryKey: docKey })
    if (res?.toast) toast(res.toast)
    await reload()
  }

  const p = page.data
  const edit = p?.edit?.form ? p.edit : undefined
  return (
    <Page
      title={p?.title ?? label}
      back={back}
      largeTitle={false}
      trailing={
        edit && (
          <button type="button" disabled={busy} onClick={() => choose(edit)} className="h-11 rounded-md px-2 text-accent-text type-body hover:opacity-75 disabled:opacity-40">
            {edit.title || t('tabpage.edit')}
          </button>
        )
      }
    >
      {err && !p ? (
        <ErrorState text={errorText(err, t)} onRetry={() => void page.refetch()} />
      ) : !p ? (
        showSkeleton && (
          <div aria-busy="true" className="flex flex-col gap-4 pt-2">
            <Skeleton className="h-16 w-full rounded-2xl" />
            <Skeleton className="h-24 w-full rounded-lg" />
          </div>
        )
      ) : (
        <div aria-busy={busy}>
          <PageHeader page={p} />
          {knownBlocks(p.blocks).map((b, i) => (
            <Section key={i} id={`page-block-${i}`} header={b.title && <SectionTitle>{b.title}</SectionTitle>} label={b.title ? undefined : t('tabpage.section')}>
              <Block block={b} />
            </Section>
          ))}
          <Actions actions={p.actions ?? []} busy={busy} onChoose={choose} />
        </div>
      )}
      <FormSheet open={form} onClose={() => setForm(undefined)} onDone={(res) => void formDone(res)} onGone={() => void reload()} />
      <ActionSheet
        open={!!asking}
        title={asking?.action.confirm ?? ''}
        action={asking?.action.title}
        destructive={asking?.action.style === 'destructive'}
        onConfirm={() => {
          const a = asking?.action
          setAsking(undefined)
          if (a) void run(a)
        }}
        onCancel={() => setAsking(undefined)}
      />
    </Page>
  )
}

function PageHeader({ page }: { page: TabPage }) {
  const ref = usePageTitleRef()
  return (
    <div className="flex items-center gap-4 pt-1 pb-2">
      {page.emoji && (
        <div aria-hidden className="grid size-16 shrink-0 place-items-center rounded-2xl bg-surface-2 text-[32px] leading-none">
          {page.emoji}
        </div>
      )}
      <div className="min-w-0 flex-1">
        <h1 ref={ref as RefObject<HTMLHeadingElement>} className="text-[22px] leading-[27px] font-semibold text-balance [overflow-wrap:anywhere]">
          {page.title}
        </h1>
        {(page.badge || page.subtitle) && (
          <div className="mt-1 flex flex-wrap items-center gap-1.5 type-subheadline text-label-2">
            {page.badge && <span className={cn('rounded-md px-2 py-0.5 text-[12px] leading-4 font-semibold', badgeClass(page.badge.tone))}>{page.badge.text}</span>}
            {page.subtitle && <span>{page.subtitle}</span>}
          </div>
        )}
      </div>
    </div>
  )
}

function Block({ block }: { block: TabBlock }) {
  if (block.type === 'text') return <div className="px-4 py-[13px] type-body leading-6 break-words whitespace-pre-wrap select-text">{block.text}</div>
  if (block.type === 'facts') {
    return (
      <dl>
        {(block.facts ?? []).map((f, i) => (
          <div key={i} className="fh-row flex flex-wrap items-baseline justify-between gap-x-4 px-4 py-3 type-body">
            <dt>{f.label}</dt>
            <dd className="ms-auto text-end text-label-2 tabular-nums">{f.value}</dd>
          </div>
        ))}
      </dl>
    )
  }
  return <PeopleBlock people={block.people ?? []} />
}

/** The page's buttons: the first filled, the rest tinted in a row, a destructive one as red text under them. */
function Actions({ actions, busy, onChoose }: { actions: TabAction[]; busy: boolean; onChoose: (a: TabAction) => void }) {
  const normal = actions.filter((a) => a.style !== 'destructive')
  const destructive = actions.filter((a) => a.style === 'destructive')
  if (actions.length === 0) return null
  return (
    <div className="mt-4">
      {normal.length > 0 && (
        <div className="flex flex-wrap gap-2">
          {normal.map((a, i) => (
            <Button
              key={a.id}
              variant={i === 0 ? 'filled' : 'plain'}
              disabled={busy}
              onClick={() => onChoose(a)}
              className={cn('h-11 min-w-[7rem] flex-1 rounded-xl text-[15px]', i > 0 && 'bg-surface-1')}
            >
              {a.title}
            </Button>
          ))}
        </div>
      )}
      {destructive.map((a) => (
        <button
          key={a.id}
          type="button"
          disabled={busy}
          onClick={() => onChoose(a)}
          className="mt-2 block h-11 w-full rounded-xl text-center text-[16px] font-medium text-danger-text hover:opacity-75 disabled:opacity-40"
        >
          {a.title}
        </button>
      ))}
    </div>
  )
}

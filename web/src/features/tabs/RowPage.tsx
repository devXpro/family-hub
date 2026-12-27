import {
  ActionSheet,
  api,
  Button,
  ButtonLink,
  cn,
  errorText,
  ErrorState,
  isApiError,
  ltr,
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
import { EmojiTile, LeadTile } from '@/components/ui/lead'
import { MetaLine } from '@/components/ui/meta-line'
import { PeopleBlock } from '@/components/ui/people'
import { SectionTitle } from '@/components/ui/section-title'
import type { FormResult } from '@/lib/forms'
import { qk, tabPageKey, useTabDiscovery, useTabPage } from '@/lib/queries'
import {
  actionKind,
  badgeClass,
  hostOf,
  knownBlocks,
  leadOf,
  metaParts,
  menuActions,
  moduleScreenPath,
  opensDirectly,
  stepsOf,
  tabIcon,
  tabLabel,
  tintsFirstAction,
  type TabAction,
  type TabActionResult,
  type TabBlock,
  type TabPage,
} from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'
import { useOpenLive } from '@/features/live/useOpenLive'
import { isLiveSession } from '@/lib/live'
import { FormSheet, type OpenForm } from './FormSheet'
import { copyWithToast, usePhoneLayout } from '@/lib/tabui'
import { QrBlock, StepsBlock } from './parts'

// A row's own page (/tab/:id/:section/:row, DESIGN.md §8.9, CONTRACT.md "Tabs"): the header of the row (a 64 px tile, the
// title, the subtitle and the badge), its buttons (the first action tinted when it is a plain one, the others neutral, every one with its
// icon), the module's blocks (text, facts, people; one of a type this app does not know is skipped), the destructive
// actions as their own card and "Edit". Every string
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
  const [opening, setOpening] = useState<string>()
  const [busy, setBusy] = useState(false)
  // The action that is running: its button shows the spinner, and every button is off meanwhile.
  const [running, setRunning] = useState<string>()
  const openLive = useOpenLive(m ?? { id })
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
    setRunning(action.id)
    try {
      const res = await api.post<TabActionResult | undefined>(`/account/modules/${seg(id)}/tab/action`, { section, row, action: action.id }, { query: { lang } })
      if (res?.document) qc.setQueryData(docKey, res.document)
      else await qc.invalidateQueries({ queryKey: docKey })
      if (done(res)) return
      // The page is read again; a 404 then takes the person back to the list.
      await reload()
    } catch (e) {
      toast(isApiError(e, 'action_refused') ? e.message : errorText(e, t), 'warning')
      if (isApiError(e) && (e.status === 403 || e.status === 404)) await reload()
    } finally {
      setBusy(false)
      setRunning(undefined)
    }
  }

  /** done opens the screen of a live session the module just made (true), else shows its toast. */
  const done = (res: TabActionResult | undefined): boolean => {
    // A live session the action made opens its screen instead of the toast.
    if (isLiveSession(res?.live)) {
      void openLive(res.live)
      return true
    }
    if (res?.toast) toast(res.toast)
    return false
  }

  const open = (url: string | undefined) => {
    if (hostOf(url)) window.open(url, '_blank', 'noopener,noreferrer')
  }

  const choose = (action: TabAction) => {
    // The kinds the hub runs itself, with no request to the module.
    switch (actionKind(action)) {
      case 'copy':
        void copyWithToast(action.copy ?? '', t('tabpage.copied'))
        return
      case 'url':
        // The hub's own origin (on a LAN hub that may be http): opened as it is, never through the host sheet.
        if (opensDirectly(action.url, id, window.location.origin)) window.open(action.url, '_blank', 'noopener,noreferrer')
        else setOpening(action.url)
        return
      case 'live':
        // A live session opens its screen: nothing is posted.
        void openLive(action.live ?? '')
        return
    }
    if (action.form) setForm({ module: id, form: action.form, title: action.title, opener: { section, row, action: action.id } })
    else if (action.confirm) setAsking({ action })
    else void run(action)
  }

  const formDone = async (res: FormResult | undefined) => {
    setForm(undefined)
    if (res?.document) qc.setQueryData(docKey, res.document)
    else await qc.invalidateQueries({ queryKey: docKey })
    if (done(res)) return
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
          <button type="button" disabled={busy} onClick={() => choose(edit)} className="h-11 rounded-full bg-surface-1 px-4 text-label type-body hover:opacity-75 disabled:opacity-40">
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
          <PageHeader page={p} rowId={row} />
          <Actions actions={p.actions ?? []} busy={busy} running={running} onChoose={choose} />
          {knownBlocks(p.blocks).map((b, i) => (
            <Section key={i} id={`page-block-${i}`} className="mt-6" header={b.title && <SectionTitle>{b.title}</SectionTitle>} label={b.title ? undefined : t('tabpage.section')}>
              <Block block={b} />
            </Section>
          ))}
          <DestructiveActions actions={p.actions ?? []} busy={busy} running={running} onChoose={choose} />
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
      <ActionSheet
        open={!!opening}
        title={t('tabpage.link.title')}
        text={t('tabpage.link.text', { host: ltr(hostOf(opening) ?? '', lang) })}
        action={t('tabpage.link.open')}
        destructive={false}
        onConfirm={() => {
          const url = opening
          setOpening(undefined)
          open(url)
        }}
        onCancel={() => setOpening(undefined)}
      />
    </Page>
  )
}

function PageHeader({ page, rowId }: { page: TabPage; rowId: string }) {
  const ref = usePageTitleRef()
  const lead = leadOf(page)
  return (
    <div className="flex items-center gap-4 pt-1 pb-6">
      {lead ? <LeadTile lead={lead} fallbackKey={rowId} size="page" /> : page.emoji ? <EmojiTile emoji={page.emoji} size="page" /> : null}
      <div className="min-w-0 flex-1">
        <h1 ref={ref as RefObject<HTMLHeadingElement>} className="text-[24px] leading-[29px] font-bold text-balance [overflow-wrap:anywhere]">
          {page.title}
        </h1>
        {/* A page's subtitle is a meta line that is never cut (R3, R5). */}
        {page.subtitle && <MetaLine parts={metaParts(page.subtitle)} className="mt-[3px] type-subheadline text-label-2" />}
        {page.badge && (
          <span className={cn('mt-1.5 inline-block rounded-full px-2 text-[12px] leading-[18px] font-semibold', badgeClass(page.badge.tone))}>{page.badge.text}</span>
        )}
      </div>
    </div>
  )
}

function Block({ block }: { block: TabBlock }) {
  const phone = usePhoneLayout()
  if (block.type === 'qr') return <QrBlock text={block.text ?? ''} caption={block.caption} />
  if (block.type === 'steps') return <StepsBlock steps={stepsOf(block, phone)} />
  if (block.type === 'text') return <div className="px-5 py-[13px] type-body leading-6 break-words whitespace-pre-wrap select-text">{block.text}</div>
  if (block.type === 'facts') {
    return (
      <dl>
        {(block.facts ?? []).map((f, i) => (
          // A mono value (a key, a code) is selectable; on a phone it sits under its label at the label's edge and wraps, never cut.
          <div key={i} className={cn('fh-row flex min-h-[52px] flex-wrap items-center justify-between gap-x-4 px-5 py-2.5 type-body', f.mono && phone && 'flex-col items-start gap-0.5')}>
            <dt>{f.label}</dt>
            {f.mono ? (
              <dd dir="ltr" className={cn('font-mono text-[15px] tracking-[0.04em] text-label-2 select-text [overflow-wrap:anywhere]', phone ? 'text-start' : 'ms-auto text-end')}>
                {f.value}
              </dd>
            ) : (
              <dd className="ms-auto text-end text-label-2 tabular-nums">{f.value}</dd>
            )}
          </div>
        ))}
      </dl>
    )
  }
  return <PeopleBlock people={block.people ?? []} />
}

const GLASS = 'h-[50px] w-full gap-2 rounded-full text-[17px]'

/**
 * The page's buttons, stacked and full width: the first action tinted (the accent at about 22%, an accent label and
 * glyph) when it is a plain one (`tintsFirstAction`), the others neutral with a label-coloured label; each with its icon before the label. While one runs, its
 * button shows the spinner and every button is off.
 */
function Actions({ actions, busy, running, onChoose }: { actions: TabAction[]; busy: boolean; running: string | undefined; onChoose: (a: TabAction) => void }) {
  const { normal } = menuActions(actions)
  if (normal.length === 0) return null
  const tinted = tintsFirstAction(actions)
  return (
    <div className="flex flex-col gap-3">
      {normal.map((a, i) => {
        const Icon = a.icon ? tabIcon(a.icon) : undefined
        return (
          <Button
            key={a.id}
            variant="plain"
            loading={running === a.id}
            disabled={busy}
            onClick={() => onChoose(a)}
            icon={Icon && <Icon aria-hidden className="size-5" strokeWidth={2.2} />}
            className={cn(GLASS, tinted && i === 0 ? 'bg-[color-mix(in_srgb,var(--accent)_14%,transparent)] text-accent-tinted dark:bg-[color-mix(in_srgb,var(--accent)_22%,transparent)] hover:opacity-100 hover:brightness-110' : 'bg-surface-1 text-label hover:opacity-100 hover:brightness-110', running === a.id && 'disabled:opacity-100')}
          >
            {a.title}
          </Button>
        )
      })}
    </div>
  )
}

/** The destructive actions: their own card at the bottom, one 52 px row each, centred red text. */
function DestructiveActions({ actions, busy, running, onChoose }: { actions: TabAction[]; busy: boolean; running: string | undefined; onChoose: (a: TabAction) => void }) {
  const { destructive } = menuActions(actions)
  if (destructive.length === 0) return null
  return (
    <div className="mt-8 overflow-hidden rounded-lg bg-surface-1 [--row-pressed:var(--surface-3)]">
      {destructive.map((a) => (
        <button
          key={a.id}
          type="button"
          disabled={busy}
          aria-busy={running === a.id || undefined}
          onClick={() => onChoose(a)}
          className="fh-row flex h-[52px] w-full items-center justify-center gap-2 text-center type-body text-danger-text transition-colors duration-75 hover:bg-[color-mix(in_srgb,var(--row-pressed)_45%,transparent)] active:bg-[var(--row-pressed)] disabled:opacity-40"
        >
          {a.title}
        </button>
      ))}
    </div>
  )
}

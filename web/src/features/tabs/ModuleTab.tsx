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
  Row,
  Section,
  Sheet,
  Skeleton,
  Spinner,
  SKELETON_DELAY_MS,
  toast,
  useAccount,
  useLang,
  useSkeleton,
  seg,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Navigate, useParams, useSearchParams } from 'react-router'
import { InlineTitle, PageTitle } from '@/components/ui/page-title'
import type { FormResult } from '@/lib/forms'
import { qk, useModuleTab, useTabDiscovery } from '@/lib/queries'
import { applyAnswer, heldTooLong, prefetchPages, samePerson, visibleRows } from '@/lib/screen'
import {
  actionKind,
  hasAnyPage,
  hasPage,
  hasTab,
  hostOf,
  isPinned,
  livePath,
  menuActions,
  moduleScreenPath,
  opensDirectly,
  rowPagePath,
  sectionPagePath,
  sectionsOf,
  splitHeaderActions,
  tabIcon,
  tabLabel,
  type TabAction,
  type TabActionResult,
  type TabRow,
} from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'
import { copyWithToast } from '@/lib/tabui'
import { useOpenLive } from '@/features/live/useOpenLive'
import { isLiveSession } from '@/lib/live'
import { TabSkeleton } from '@/components/ui/skeletons'
import { FormSheet } from './FormSheet'
import { useFormOpening } from './useFormOpening'
import { SectionView, TabView } from './TabView'

// A module's tab (/tab/:id, DESIGN.md §8.9): the document the module writes for the person, in the language they read,
// drawn by TabView. The page loads it again on focus and every refresh_after seconds while it is on screen; a row's
// URL and actions go through the hub's own sheets, so a module never opens a link or runs anything unasked.

/** What the person picked, in a row's "…" or among the document's own buttons (row ""): it may still need its question answered. */
interface Pick {
  section: string
  row: string
  action: TabAction
}

/**
 * ModuleTabPage is /tab/:id, the screen of a module that is in the tab bar. Once the account says the viewer has not
 * pinned the module (a link made before, or an unpinned tab), it moves to /module/:id, the same screen without a tab.
 */
export function ModuleTabPage() {
  // A new module id remounts the page, so its sheets and confirmations never leak between modules.
  const { id = '' } = useParams()
  const m = useAccount<FHAccount>().data?.modules?.find((x) => x.id === id)
  if (m && hasTab(m) && !isPinned(m.tab)) return <Navigate to={`/module/${id}`} replace />
  return <ModuleTab key={id} id={id} />
}

/** ModuleScreenPage is /module/:id: any module's screen, pinned or not, under "Services" with a way back. */
export function ModuleScreenPage() {
  const { id = '' } = useParams()
  return <ModuleTab key={id} id={id} screen />
}

/** ModuleSectionTabPage is /tab/:id/section/:section: one section of a module's tab, with every row and a local search ("Show all"). */
export function ModuleSectionTabPage() {
  const { id = '', section = '' } = useParams()
  return <ModuleTab key={id} id={id} section={section} />
}

/** ModuleSectionScreenPage is /module/:id/section/:section: the same page for a module that is not in the tab bar. */
export function ModuleSectionScreenPage() {
  const { id = '', section = '' } = useParams()
  return <ModuleTab key={id} id={id} screen section={section} />
}

/** `section`: the id of the section whose own page this is; absent: the whole document. */
function ModuleTab({ id, screen = false, section }: { id: string; screen?: boolean; section?: string }) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const account = useAccount<FHAccount>()
  const mod = account.data?.modules?.find((m) => m.id === id)
  const tab = mod?.tab
  const doc = useModuleTab(id, lang)
  // Only a list with a row that has a page needs to know whether this hub serves pages.
  const discoveryQuery = useTabDiscovery(hasAnyPage(doc.data))
  const discovery = discoveryQuery.data
  // After a hold that ran out the person has waited already: the skeleton shows at once.
  const [delay] = useState(() => (heldTooLong() ? 0 : SKELETON_DELAY_MS))
  // A list with pages is drawn once the hub has said it serves them, so its rows never turn into links later.
  const pending = doc.isPending || (hasAnyPage(doc.data) && discoveryQuery.isPending)
  const showSkeleton = useSkeleton(pending, delay)
  const [menu, setMenu] = useState<{ section: string; row: TabRow }>()
  const [asking, setAsking] = useState<Pick>()
  // The link that waits for the person's yes: a row's `url`, or an action's that is not the module's own public file (R9).
  const [opening, setOpening] = useState<string>()
  const [busy, setBusy] = useState(false)
  const form = useFormOpening(id)
  const [params] = useSearchParams()
  const openLive = useOpenLive(mod ?? { id })
  const label = tab ? tabLabel(tab, lang) : ''
  // A row with a page links to it, under this module's own screen (its tab, or "/module" without one).
  const pageTo = (sectionId: string, row: TabRow) => (hasPage(row, discovery) ? rowPagePath(mod ?? { id }, sectionId, row.id) : undefined)
  const sectionTo = (sectionId: string) => sectionPagePath(mod ?? { id }, sectionId)
  // What the screen draws: the document once it is there and no skeleton has to finish first.
  const shownDoc = showSkeleton || pending ? undefined : doc.data
  const { icons, buttons } = splitHeaderActions(shownDoc?.actions)
  const key = [...qk.tab(id), lang]
  // The screen without a tab hangs under "Services", where its card is; a section's page hangs under its tab or screen.
  const base = mod ? moduleScreenPath(mod) : `/tab/${id}`
  const back = section !== undefined ? { to: base, label: doc.data?.title || label || t('tab.connect') } : screen ? { to: '/connect', label: t('tab.connect') } : undefined

  // Right after a list arrives, the pages of the rows it draws come in one read, so a tap on a row opens its page whole.
  const data = doc.data
  const pagesHere = discovery?.tab_pages === true
  useEffect(() => {
    if (!data || !pagesHere) return
    const rows = visibleRows(data, section, (r) => hasPage(r, { tab_pages: true }))
    if (rows.length > 0) void prefetchPages(qc, id, lang, rows)
  }, [data, pagesHere, section, qc, id, lang])

  const run = async ({ section: sectionId, row, action }: Pick) => {
    const still = samePerson(qc)
    setBusy(true)
    try {
      // `page=1`: a row's action brings the row's page back too, so the page is ready when it is opened next.
      const res = await api.post<TabActionResult | undefined>(
        `/account/modules/${seg(id)}/tab/action`,
        { section: sectionId, row, action: action.id },
        { query: { lang, ...(row && { page: 1 }) } },
      )
      if (!still()) return
      applyAnswer(qc, id, lang, { section: sectionId, row }, res)
      if (!res?.document) await qc.invalidateQueries({ queryKey: key })
      done(res)
    } catch (err) {
      if (!still()) return
      // A refusal carries the module's own sentence; anything else the hub's words.
      toast(isApiError(err, 'action_refused') ? err.message : errorText(err, t), 'warning')
      // The row or the tab may be gone meanwhile: read it again.
      if (isApiError(err) && (err.status === 403 || err.status === 404)) void qc.invalidateQueries({ queryKey: key })
    } finally {
      setBusy(false)
    }
  }

  /** done ends an action or a form the module took: a live session it just made opens its screen, else its toast shows. */
  const done = (res: TabActionResult | undefined) => {
    if (isLiveSession(res?.live)) void openLive(res.live)
    else if (res?.toast) toast(res.toast)
  }

  const choose = (pick: Pick) => {
    setMenu(undefined)
    // The kinds the hub runs itself, with no request to the module: copy a text, open a link, open a live screen.
    switch (actionKind(pick.action)) {
      case 'copy':
        void copyWithToast(pick.action.copy ?? '', t('tabpage.copied'))
        return
      case 'url':
        // The hub's own origin (on a LAN hub that may be http): opened as it is, never through the host sheet.
        if (opensDirectly(pick.action.url, id, window.location.origin)) window.open(pick.action.url, '_blank', 'noopener,noreferrer')
        else setOpening(pick.action.url)
        return
      case 'live':
        // A live session opens its screen: nothing is posted (the contract allows no `confirm` with it).
        void openLive(pick.action.live ?? '')
        return
    }
    // A form is its own question (the contract allows no `confirm` with it): the sheet opens, nothing is posted here.
    if (pick.action.form) {
      void form.open(pick.action.form, pick.action.title, { section: pick.section, row: pick.row, action: pick.action.id })
    } else if (pick.action.confirm) setAsking(pick)
    else void run(pick)
  }

  /** A form the module took: its answer is handled like an action's (the new document, else read the tab again). */
  const formDone = async (res: FormResult | undefined) => {
    const opener = form.form?.opener ?? { section: '', row: '' }
    form.close()
    applyAnswer(qc, id, lang, opener, res)
    if (!res?.document) await qc.invalidateQueries({ queryKey: key })
    done(res)
  }

  const open = (url: string | undefined) => {
    // Only an https URL with a host leaves the hub; it opens once, without giving the page's window away.
    if (hostOf(url)) window.open(url, '_blank', 'noopener,noreferrer')
  }

  const err = doc.error
  if (!doc.data && isApiError(err, 'not_found')) return <NotFoundPage />
  if (!doc.data && isApiError(err) && err.status === 403) {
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

  // A section's own page: its title is the page's (inline, under the back button); a stale link to a section that is gone goes back.
  const sectionDoc = section !== undefined && doc.data ? sectionsOf(doc.data).find((x) => x.id === section) : undefined
  if (section !== undefined && doc.data && !sectionDoc) return <Navigate to={base} replace />

  const handlers = {
    onOpenUrl: (row: TabRow) => setOpening(row.url),
    onActions: (sectionId: string, row: TabRow) => setMenu({ section: sectionId, row }),
    onTap: (sectionId: string, row: TabRow, action: TabAction) => choose({ section: sectionId, row: row.id, action }),
    pageTo,
    isWaiting: (sectionId: string, row: TabRow) => form.waiting?.section === sectionId && form.waiting.row === row.id,
  }
  /** The document's own control whose form is on its way spins in its place. */
  const own = form.waiting?.row === '' ? form.waiting.action : undefined
  const spins = (a: TabAction) => own === a.id
  const content = err && !doc.data ? (
    <ErrorState text={errorText(err, t)} onRetry={() => void doc.refetch()} />
  ) : !shownDoc ? (
    showSkeleton && <TabSkeleton />
  ) : (
    <div aria-busy={busy}>{sectionDoc ? (
        <SectionView s={sectionDoc} focusSearch={params.has('search')} {...handlers} />
      ) : (
        <TabView doc={shownDoc} sectionTo={sectionTo} liveTo={(session) => livePath(id, session)} onAttention={(action) => choose({ section: '', row: '', action })} waitingAction={own} {...handlers} />
      )}</div>
  )
  const menuItems = menuActions(menu?.row.actions)
  const menuRows = (list: TabAction[]) =>
    list.map((a) => {
      const Icon = a.icon ? tabIcon(a.icon) : undefined
      return (
        <Row
          key={a.id}
          title={a.title}
          destructive={a.style === 'destructive'}
          leading={Icon && <Icon aria-hidden className={cn('size-5', a.style === 'destructive' && 'text-danger-text')} strokeWidth={2} />}
          iconInset={!!Icon}
          disabled={busy}
          onClick={() => menu && choose({ section: menu.section, row: menu.row.id, action: a })}
        />
      )
    })

  return (
    // The titles are the document's own: while it is on its way the large title keeps its place (a bar with the skeleton),
    // so a label never swaps for the document's words.
    <Page title={(section !== undefined ? sectionDoc?.title : shownDoc?.title) || (shownDoc ? label : '')} back={back} largeTitle={false}>
      {section !== undefined ? (
        <InlineTitle />
      ) : (
        <>
          {/* The large title, with the document's icon actions as round buttons at its end (the label is the action's title). */}
          <div className="flex items-start gap-3">
            <div className="min-w-0 flex-1">
              {shownDoc ? (
                (shownDoc.title || label) && <PageTitle>{shownDoc.title || label}</PageTitle>
              ) : (
                <PageTitle>
                  <Skeleton className={cn('inline-block h-7 w-40 align-middle', !showSkeleton && 'invisible')} />
                </PageTitle>
              )}
            </div>
            {icons.length > 0 && (
              <div className="flex shrink-0 gap-2 pt-1 lg:pt-4">
                {icons.map((a) => {
                  const Icon = tabIcon(a.icon)
                  return (
                    <button
                      key={a.id}
                      type="button"
                      aria-label={a.title}
                      title={a.title}
                      disabled={busy}
                      onClick={() => choose({ section: '', row: '', action: a })}
                      className="inline-grid size-11 place-items-center rounded-full bg-surface-2 text-label hover:opacity-80"
                    >
                      {spins(a) ? <Spinner size="sm" className="text-current" /> : <Icon aria-hidden className="size-[22px]" strokeWidth={2.2} />}
                    </button>
                  )
                })}
              </div>
            )}
          </div>
          {/* The document's own buttons without an icon (at most 2 in all), after the title: posted with an empty section and row, or a form. */}
          {buttons.length > 0 && (
            <div className="-mt-2 mb-5 flex flex-wrap gap-2">
              {buttons.map((a) => (
                <Button
                  key={a.id}
                  variant={a.style === 'destructive' ? 'destructive' : 'tinted'}
                  loading={spins(a)}
                  disabled={busy}
                  className="disabled:opacity-100"
                  onClick={() => choose({ section: '', row: '', action: a })}
                >
                  {a.title}
                </Button>
              ))}
            </div>
          )}
        </>
      )}
      {content}

      <Sheet open={!!menu} onClose={() => setMenu(undefined)} title={menu?.row.title} titleVariant="small">
        <Section label={t('tabpage.actions.title')}>
          {menuRows(menuItems.normal)}
          {/* The destructive actions come last, set apart by a band in the sheet's own colour. */}
          {menuItems.normal.length > 0 && menuItems.destructive.length > 0 && <div aria-hidden className="h-2 bg-sheet" />}
          {menuRows(menuItems.destructive)}
        </Section>
      </Sheet>
      <FormSheet open={form.form} onClose={form.close} onDone={(res) => void formDone(res)} onGone={() => void qc.invalidateQueries({ queryKey: key })} />
      <ActionSheet
        open={!!asking}
        title={asking?.action.confirm ?? ''}
        action={asking?.action.title}
        destructive={asking?.action.style === 'destructive'}
        onConfirm={() => {
          const pick = asking
          setAsking(undefined)
          if (pick) void run(pick)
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

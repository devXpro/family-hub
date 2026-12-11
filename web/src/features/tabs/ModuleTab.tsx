import {
  ActionSheet,
  api,
  Button,
  ButtonLink,
  errorText,
  ErrorState,
  isApiError,
  ltr,
  NotFoundPage,
  Page,
  Row,
  Section,
  Sheet,
  SkeletonRows,
  toast,
  useAccount,
  useDelayed,
  useLang,
  seg,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Navigate, useParams } from 'react-router'
import { PageTitle } from '@/components/ui/page-title'
import type { FormResult } from '@/lib/forms'
import { qk, useModuleTab } from '@/lib/queries'
import { hasTab, hostOf, isPinned, tabLabel, type TabAction, type TabActionResult, type TabRow } from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'
import { FormSheet, type OpenForm } from './FormSheet'
import { TabView } from './TabView'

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

function ModuleTab({ id, screen = false }: { id: string; screen?: boolean }) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const account = useAccount<FHAccount>()
  const tab = account.data?.modules?.find((m) => m.id === id)?.tab
  const doc = useModuleTab(id, lang)
  const showSkeleton = useDelayed(doc.isPending)
  const [menu, setMenu] = useState<{ section: string; row: TabRow }>()
  const [asking, setAsking] = useState<Pick>()
  const [opening, setOpening] = useState<TabRow>()
  const [busy, setBusy] = useState(false)
  const [form, setForm] = useState<OpenForm>()
  const label = tab ? tabLabel(tab, lang) : ''
  const key = [...qk.tab(id), lang]
  // The screen without a tab hangs under "Services", where its card is.
  const back = screen ? { to: '/connect', label: t('tab.connect') } : undefined

  const run = async ({ section, row, action }: Pick) => {
    setBusy(true)
    try {
      const res = await api.post<TabActionResult | undefined>(
        `/account/modules/${seg(id)}/tab/action`,
        { section, row, action: action.id },
        { query: { lang } },
      )
      if (res?.document) qc.setQueryData(key, res.document)
      else await qc.invalidateQueries({ queryKey: key })
      if (res?.toast) toast(res.toast)
    } catch (err) {
      // A refusal carries the module's own sentence; anything else the hub's words.
      toast(isApiError(err, 'action_refused') ? err.message : errorText(err, t), 'warning')
      // The row or the tab may be gone meanwhile: read it again.
      if (isApiError(err) && (err.status === 403 || err.status === 404)) void qc.invalidateQueries({ queryKey: key })
    } finally {
      setBusy(false)
    }
  }

  const choose = (pick: Pick) => {
    setMenu(undefined)
    // A form is its own question (the contract allows no `confirm` with it): the sheet opens, nothing is posted here.
    if (pick.action.form) setForm({ module: id, form: pick.action.form, title: pick.action.title, opener: { section: pick.section, row: pick.row, action: pick.action.id } })
    else if (pick.action.confirm) setAsking(pick)
    else void run(pick)
  }

  /** A form the module took: its answer is handled like an action's (the new document, else read the tab again). */
  const formDone = async (res: FormResult | undefined) => {
    setForm(undefined)
    if (res?.document) qc.setQueryData(key, res.document)
    else await qc.invalidateQueries({ queryKey: key })
    if (res?.toast) toast(res.toast)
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

  return (
    <Page title={doc.data?.title || label} back={back} largeTitle={false}>
      {(doc.data?.title || label) && <PageTitle>{doc.data?.title || label}</PageTitle>}
      {/* The document's own buttons (at most 2), after the title: posted with an empty section and row, or a form. */}
      {(doc.data?.actions ?? []).length > 0 && (
        <div className="-mt-2 mb-5 flex flex-wrap gap-2">
          {(doc.data?.actions ?? []).map((a) => (
            <Button
              key={a.id}
              variant={a.style === 'destructive' ? 'destructive' : 'tinted'}
              disabled={busy}
              onClick={() => choose({ section: '', row: '', action: a })}
            >
              {a.title}
            </Button>
          ))}
        </div>
      )}
      {err && !doc.data ? (
        <ErrorState text={errorText(err, t)} onRetry={() => void doc.refetch()} />
      ) : !doc.data ? (
        showSkeleton && <SkeletonRows rows={4} subtitle={false} icon={false} />
      ) : (
        <div aria-busy={busy}>
          <TabView doc={doc.data} onOpenUrl={setOpening} onActions={(section, row) => setMenu({ section, row })} />
        </div>
      )}

      <Sheet open={!!menu} onClose={() => setMenu(undefined)} title={menu?.row.title} titleVariant="small">
        <Section label={t('tabpage.actions.title')}>
          {(menu?.row.actions ?? []).map((a) => (
            <Row
              key={a.id}
              title={a.title}
              destructive={a.style === 'destructive'}
              centered
              disabled={busy}
              onClick={() => menu && choose({ section: menu.section, row: menu.row.id, action: a })}
            />
          ))}
        </Section>
      </Sheet>
      <FormSheet open={form} onClose={() => setForm(undefined)} onDone={(res) => void formDone(res)} onGone={() => void qc.invalidateQueries({ queryKey: key })} />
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
        text={t('tabpage.link.text', { host: ltr(hostOf(opening?.url) ?? '', lang) })}
        action={t('tabpage.link.open')}
        destructive={false}
        onConfirm={() => {
          const row = opening
          setOpening(undefined)
          open(row?.url)
        }}
        onCancel={() => setOpening(undefined)}
      />
    </Page>
  )
}

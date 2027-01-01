import { cn, EmptyState, Section, Spinner } from '@devxpro/mcp-gatekeeper-ui'
import { ChevronRight, Ellipsis, ExternalLink, Inbox } from 'lucide-react'
import { useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { IntentLink } from '@/components/ui/intent-link'
import { EmojiTile, LeadTile } from '@/components/ui/lead'
import { MetaLine } from '@/components/ui/meta-line'
import { PeopleChips } from '@/components/ui/people'
import { SectionTitle } from '@/components/ui/section-title'
import {
  badgeClass,
  filterRows,
  footerOf,
  hostOf,
  isEmptyDocument,
  isStatusRow,
  leadOf,
  leadColumn,
  metaParts,
  previewOf,
  rowsOf,
  searchOf,
  sectionsOf,
  tapActionOf,
  type TabAction,
  type TabDocument,
  type TabRow,
  type TabSection,
} from '@/lib/tabs'
import { LIT } from '@/lib/screen'
import { usePhoneLayout } from '@/lib/tabui'
import { AttentionCard, SearchField, SearchLink } from './parts'

// The module's document drawn as grouped lists (DESIGN.md §8.9, CONTRACT.md "Tabs"). Every string a module sends is a
// React text node: nothing here interprets markup, and nothing sets innerHTML. A row with a page is a link to it (no
// "…": its actions are on the page and in the context menu); a row with a URL is a button that asks the page to
// confirm, with the open glyph and no "…" (its actions stay in the context menu); a row with a `tap` runs that action;
// a row with actions and nothing else opens its menu on a tap, and has a quiet "…" at its trailing edge for the
// keyboard and for screen readers. A section with a `preview` shows its first rows and a "Show all" row that opens the
// section's own page (SectionView); a section with `search` has a magnifier in its header that opens that page with
// the search focused. The document's `attention` is a card above the sections, under the hub's «Waiting for you».
// The renderer rules (R1–R12 of the UI build) live here once: meta lines break between their parts and never start
// with «·» (MetaLine), badges wrap whole before anything is cut, status and error lines are never cut, a tap row with
// a danger lead is red, and a row of 4 lines and more keeps its lead and trailing control on the title line.

export interface RowHandlers {
  /** a tap on a row with a URL */
  onOpenUrl: (row: TabRow) => void
  /** the row's menu: the page lists its actions */
  onActions: (section: string, row: TabRow) => void
  /** a tap on a row with a `tap` action: run it (or ask its question, open its form) */
  onTap: (section: string, row: TabRow, action: TabAction) => void
  /** the route of a row's page, for a row that has one and a hub that serves pages; undefined: the row has no page here */
  pageTo?: (section: string, row: TabRow) => string | undefined
  /** the form of one of the row's actions is on its way: its «…» spins, and a row that opens it on a tap stays lit */
  isWaiting?: (section: string, row: TabRow) => boolean
}

export interface TabViewProps extends RowHandlers {
  doc: TabDocument
  /** the route of a section's own page ("Show all", and the search with `?search=1`) */
  sectionTo?: (section: string) => string
  /** the hub's route of a live session's viewer; undefined: no viewer for it */
  liveTo?: (session: string) => string | undefined
  /** the attention card's action when it is no live screen: run it like a document action */
  onAttention?: (action: TabAction) => void
  /** the document's own action whose form is on its way: the attention card's button spins when it is its */
  waitingAction?: string
}

export function TabView({ doc, sectionTo, liveTo, onAttention, waitingAction, ...handlers }: TabViewProps) {
  const { t } = useTranslation()
  const attention = doc.attention && (
    <AttentionCard
      attention={doc.attention}
      to={doc.attention.action.live ? liveTo?.(doc.attention.action.live) : undefined}
      waiting={waitingAction === doc.attention.action.id}
      onAction={() => doc.attention && onAttention?.(doc.attention.action)}
    />
  )
  if (isEmptyDocument(doc)) {
    return (
      <>
        {attention}
        <EmptyState icon={Inbox} title={doc.empty?.title || t('tabpage.empty.title')} text={doc.empty ? doc.empty.text : t('tabpage.empty.text')} />
      </>
    )
  }
  return (
    <>
      {attention}
      {sectionsOf(doc)
        .filter((s) => rowsOf(s).length > 0)
        .map((s) => {
          const { rows, total } = previewOf(s)
          return (
            <SectionCard
              key={s.id}
              s={s}
              rows={rows}
              showAll={total !== undefined && sectionTo ? { total, to: sectionTo(s.id) } : undefined}
              searchTo={sectionTo ? `${sectionTo(s.id)}?search=1` : undefined}
              {...handlers}
            />
          )
        })}
    </>
  )
}

/**
 * SectionView is a section's own page: a local search on top (focused when the header's magnifier opened it), every
 * row of the section with the same look, actions and pages, and the footer under it; while a filter is on, «N of M
 * found» stands in place of the footer.
 */
export function SectionView({ s, focusSearch = false, ...handlers }: { s: TabSection; focusSearch?: boolean } & RowHandlers) {
  const { t } = useTranslation()
  const [query, setQuery] = useState('')
  const all = rowsOf(s)
  const rows = filterRows(all, query)
  const filtering = query.trim() !== ''
  const placeholder = searchOf(s, t('tabpage.search')) ?? t('tabpage.search')
  return (
    <>
      {/* 40 from the field to the card (the mockup, B05): the margin collapses with the section's own 32. */}
      <SearchField value={query} onChange={setQuery} placeholder={placeholder} autoFocus={focusSearch} className="mb-10" />
      {rows.length > 0 ? (
        // The section's title is the page's; the card keeps it as its accessible name.
        <SectionCard
          s={{ ...s, title: undefined, search: undefined }}
          name={s.title}
          rows={rows}
          column={leadColumn(all)}
          found={filtering ? t('tabpage.search.found', { n: rows.length, m: all.length }) : undefined}
          {...handlers}
        />
      ) : (
        <p role="status" className="px-4 py-6 text-center type-subheadline text-label-2">
          {t('tabpage.search.none')}
        </p>
      )}
    </>
  )
}

function SectionCard({
  s,
  rows,
  name,
  column,
  showAll,
  searchTo,
  found,
  ...handlers
}: {
  s: TabSection
  rows: TabRow[]
  name?: string
  /** the leading column's width; default: of the section's own rows */
  column?: 0 | 30 | 42
  showAll?: { total: number; to: string }
  /** the section's page with its search focused: the header's magnifier */
  searchTo?: string
  /** «N of M found», in place of the footer while a filter is on */
  found?: string
} & RowHandlers) {
  const { t } = useTranslation()
  const phone = usePhoneLayout()
  // The leading column is there when any row of the section has an emoji or a lead, so the titles line up.
  const col = column ?? leadColumn(rowsOf(s))
  const search = searchTo ? searchOf(s, t('tabpage.search')) : undefined
  const footer = found ?? footerOf(s, phone)
  const header =
    s.title &&
    (search ? (
      <span className="flex items-center justify-between gap-2">
        <SectionTitle>{s.title}</SectionTitle>
        <SearchLink to={searchTo ?? ''} label={search} />
      </span>
    ) : (
      <SectionTitle>{s.title}</SectionTitle>
    ))
  return (
    <Section
      id={`tab-section-${s.id}`}
      header={header}
      footer={footer && <span className={cn('block px-1 [hyphens:manual]', found && 'tabular-nums')}>{footer}</span>}
      label={name ?? (s.title ? undefined : t('tabpage.section'))}
    >
      {rows.map((row) => (
        <TabRowView key={row.id} section={s.id} row={row} column={col} to={handlers.pageTo?.(s.id, row)} {...handlers} />
      ))}
      {showAll && <ShowAllRow column={col} total={showAll.total} to={showAll.to} />}
    </Section>
  )
}

/** The separator's start: the row's padding, the leading column and its 12 px gap. */
const INSET = { 0: '[--row-inset:20px]', 30: '[--row-inset:62px]', 42: '[--row-inset:74px]' } as const
const SLOT = { 0: '', 30: 'w-[30px]', 42: 'w-[42px]' } as const
const PRESSED = 'transition-colors duration-75 hover:bg-[color-mix(in_srgb,var(--row-pressed)_45%,transparent)] active:bg-[var(--row-pressed)]'

/** ShowAllRow is the row after a preview: «Show all (N)» in the label colour, a grey chevron, and the titles' own indent. */
function ShowAllRow({ column, total, to }: { column: 0 | 30 | 42; total: number; to: string }) {
  const { t } = useTranslation()
  return (
    <div className={cn('fh-row flex', INSET[column])}>
      <IntentLink to={to} className={cn('flex min-h-[52px] min-w-0 flex-1 items-center gap-3 ps-5 pe-5 text-start outline-offset-[-2px]', PRESSED)}>
        {column > 0 && <span aria-hidden className={cn('shrink-0', SLOT[column])} />}
        <span className="min-w-0 flex-1 type-body">{t('tabpage.show_all', { total })}</span>
        <ChevronRight aria-hidden className="size-4 shrink-0 text-label-3 rtl:-scale-x-100" strokeWidth={2.75} />
      </IntentLink>
    </div>
  )
}

/** A row's text block taller than this (a title and two lines) has 4 lines or more. */
const THREE_LINES = 80
/** One meta line: the hysteresis of a row whose «…» floats on its title line. */
const META_LINE = 20

/**
 * useTall measures a row's text block on every change of its size: 4 lines and more put the lead and the trailing
 * control on the title line (R1); under 4 lines both are centred. It never latches: a layout seen for a moment (a page
 * drawn narrower before it settles, a resized window) must not pin a two-line row. Only a row whose «…» floats on its
 * title line (`canFloat`, a phone) keeps tall down to one line under the threshold, because the floating «…» gives
 * its width back to the lines under the title, which may then take a line less and would flip the row back and forth.
 */
function useTall(canFloat: boolean) {
  const ref = useRef<HTMLSpanElement>(null)
  const [tall, setTall] = useState(false)
  const float = useRef(canFloat)
  useLayoutEffect(() => {
    float.current = canFloat
  }, [canFloat])
  useLayoutEffect(() => {
    const el = ref.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const check = () => {
      // offsetHeight is the layout height: a transform of a page transition does not change it.
      const h = el.offsetHeight
      setTall((was) => h > THREE_LINES || (was && float.current && h > THREE_LINES - META_LINE))
    }
    check()
    const ro = new ResizeObserver(check)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return { ref, tall }
}

function TabRowView({
  section,
  row,
  column,
  to,
  onOpenUrl,
  onActions,
  onTap,
  isWaiting,
}: {
  section: string
  row: TabRow
  column: 0 | 30 | 42
  to: string | undefined
} & RowHandlers) {
  const { t } = useTranslation()
  const phone = usePhoneLayout()
  const waiting = isWaiting?.(section, row) ?? false
  // Only an https URL with a host is ever offered; the hub checks it too, so anything else is just a row. A page wins over a URL.
  const link = !to && !!hostOf(row.url)
  const actions = row.actions ?? []
  const hasActions = actions.length > 0
  // A `tap` runs its action (never with a page or a URL, which win). A row whose only action is its tap needs no "…".
  const tap = tapActionOf(row, to)
  const soleTap = !!tap && actions.length === 1
  // The "…" opens the menu (R7); a row with a URL shows the open glyph instead, its actions stay in the context menu.
  const ellipsis = hasActions && !to && !link && !soleTap
  const menuRow = hasActions && !to && !link && !tap
  const { ref, tall } = useTall(ellipsis && phone)
  const people = row.people ?? []
  const lead = leadOf(row)
  // An action row ("Add…"): a tap with a lead in the accent tone draws its title in the accent colour, like Settings;
  // its red twin, a tap with a lead in the danger tone, draws it red (R6).
  const actionRow = !!tap && lead?.tone === 'accent'
  const dangerRow = !!tap && lead?.tone === 'danger'
  const hasMeta = !!(row.detail || row.subtitle || row.badge)
  // On a phone the trailing "…" of a tall row sits on the title line and the lines under it take the full width (P3).
  const floating = ellipsis && tall && phone
  const badge = row.badge && (
    <span className={cn('inline-block rounded-full px-[7px] align-[1px] text-[12px] leading-[17px] font-semibold whitespace-nowrap', badgeClass(row.badge.tone))}>{row.badge.text}</span>
  )
  const inner = (
    <>
      {column > 0 && (
        <span className={cn('grid shrink-0 place-items-center', SLOT[column], tall && 'self-start', tall && (column === 30 ? '-mt-1' : '-mt-2.5'))}>
          {lead ? <LeadTile lead={lead} fallbackKey={row.id} /> : row.emoji ? <EmojiTile emoji={row.emoji} /> : null}
        </span>
      )}
      <span ref={ref} className="flex min-w-0 flex-1 flex-col">
        <span className={cn('line-clamp-2 type-body [overflow-wrap:anywhere]', actionRow && 'text-accent-text', dangerRow && 'text-danger-text', floating && 'pe-9')}>{row.title}</span>
        {(hasMeta || people.length > 0) && (
          // 10 px under the title; with people the line is 24 px tall and 12 px under it. The people sit at its trailing end and
          // move to a line of their own when the text and they do not fit together.
          <span className={cn('flex flex-wrap items-center justify-between gap-x-2 gap-y-1.5', people.length > 0 ? 'mt-3 min-h-6' : 'mt-2.5')}>
            {hasMeta && (
              <MetaLine
                className="max-w-full type-subheadline text-label-2"
                parts={[row.detail && <span className="font-medium tabular-nums">{row.detail}</span>, ...metaParts(row.subtitle)]}
                badge={badge}
                cut={!isStatusRow(row)}
              />
            )}
            {people.length > 0 && <PeopleChips people={people} />}
          </span>
        )}
      </span>
      {link && <ExternalLink aria-hidden className={cn('size-4 shrink-0 text-label-3', tall && 'mt-[3px] self-start')} />}
    </>
  )
  const classes = cn(
    'flex min-h-[52px] min-w-0 flex-1 gap-3 py-[14.5px] ps-5 text-start outline-offset-[-2px]',
    tall ? 'items-start' : 'items-center',
    ellipsis && !floating ? 'pe-1' : 'pe-5',
    (to || link || tap || menuRow) && PRESSED,
  )
  return (
    <div
      className={cn('fh-row relative flex', tall ? 'items-start' : 'items-center', INSET[column])}
      onContextMenu={
        hasActions
          ? (e) => {
              e.preventDefault()
              onActions(section, row)
            }
          : undefined
      }
    >
      {to ? (
        <IntentLink to={to} className={classes}>
          {inner}
        </IntentLink>
      ) : link ? (
        <button type="button" onClick={() => onOpenUrl(row)} className={classes}>
          {inner}
        </button>
      ) : tap ? (
        <button type="button" aria-busy={waiting || undefined} onClick={() => onTap(section, row, tap)} className={cn(classes, waiting && LIT)}>
          {inner}
        </button>
      ) : (
        // A tap anywhere on a row with actions opens its menu; the "…" is the same thing for the keyboard and screen readers.
        <div className={cn(classes, menuRow && 'cursor-pointer')} onClick={menuRow ? () => onActions(section, row) : undefined}>
          {inner}
        </div>
      )}
      {ellipsis && (
        <button
          type="button"
          onClick={() => onActions(section, row)}
          aria-label={t('tabpage.actions', { title: row.title })}
          className={cn(
            'inline-flex size-11 shrink-0 items-center justify-center rounded-full text-label-2 hover:text-label',
            floating ? 'absolute end-2 top-[3.5px]' : 'me-2',
            tall && !floating && 'mt-[3.5px] self-start',
          )}
        >
          {waiting ? <Spinner size="sm" className="text-current" /> : <Ellipsis aria-hidden className="size-5" strokeWidth={2.4} />}
        </button>
      )}
    </div>
  )
}

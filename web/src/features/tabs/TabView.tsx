import { cn, EmptyState, Section } from '@devxpro/mcp-gatekeeper-ui'
import { ChevronRight, Ellipsis, ExternalLink, Inbox, Search } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { EmojiTile, LeadTile } from '@/components/ui/lead'
import { PeopleChips } from '@/components/ui/people'
import { SectionTitle } from '@/components/ui/section-title'
import {
  badgeClass,
  filterRows,
  hostOf,
  isEmptyDocument,
  leadOf,
  leadColumn,
  previewOf,
  rowsOf,
  sectionsOf,
  tapActionOf,
  type TabAction,
  type TabDocument,
  type TabRow,
  type TabSection,
} from '@/lib/tabs'

// The module's document drawn as grouped lists (DESIGN.md §8.9, CONTRACT.md "Tabs"). Every string a module sends is a
// React text node: nothing here interprets markup, and nothing sets innerHTML. A row with a page is a link to it (no
// "…": its actions are on the page and in the context menu); a row with a URL is a button that asks the page to
// confirm; a row with a `tap` runs that action; a row with actions and nothing else opens its menu on a tap, and has a
// quiet "…" at its trailing edge for the keyboard and for screen readers. A section with a `preview` shows its first
// rows and a "Show all" row that opens the section's own page (SectionView).

export interface RowHandlers {
  /** a tap on a row with a URL */
  onOpenUrl: (row: TabRow) => void
  /** the row's menu: the page lists its actions */
  onActions: (section: string, row: TabRow) => void
  /** a tap on a row with a `tap` action: run it (or ask its question, open its form) */
  onTap: (section: string, row: TabRow, action: TabAction) => void
  /** the route of a row's page, for a row that has one and a hub that serves pages; undefined: the row has no page here */
  pageTo?: (section: string, row: TabRow) => string | undefined
}

export interface TabViewProps extends RowHandlers {
  doc: TabDocument
  /** the route of a section's own page ("Show all") */
  sectionTo?: (section: string) => string
}

export function TabView({ doc, sectionTo, ...handlers }: TabViewProps) {
  const { t } = useTranslation()
  if (isEmptyDocument(doc)) {
    return <EmptyState icon={Inbox} title={doc.empty?.title || t('tabpage.empty.title')} text={doc.empty ? doc.empty.text : t('tabpage.empty.text')} />
  }
  return (
    <>
      {sectionsOf(doc)
        .filter((s) => rowsOf(s).length > 0)
        .map((s) => {
          const { rows, total } = previewOf(s)
          return <SectionCard key={s.id} s={s} rows={rows} showAll={total !== undefined && sectionTo ? { total, to: sectionTo(s.id) } : undefined} {...handlers} />
        })}
    </>
  )
}

/** SectionView is a section's own page: a local search on top, every row of the section with the same look, actions and pages, and the footer under it. */
export function SectionView({ s, ...handlers }: { s: TabSection } & RowHandlers) {
  const { t } = useTranslation()
  const [query, setQuery] = useState('')
  const rows = filterRows(rowsOf(s), query)
  return (
    <>
      <div className="relative mb-5">
        <Search aria-hidden className="pointer-events-none absolute start-3.5 top-1/2 size-[18px] -translate-y-1/2 text-label-2" />
        <input
          type="search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label={t('tabpage.search')}
          placeholder={t('tabpage.search')}
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          className="h-10 w-full rounded-full bg-fill ps-10 pe-4 type-body text-label outline-none placeholder:text-label-2 focus-visible:outline-2 focus-visible:outline-accent"
        />
      </div>
      {rows.length > 0 ? (
        // The section's title is the page's; the card keeps it as its accessible name.
        <SectionCard s={{ ...s, title: undefined }} name={s.title} rows={rows} column={leadColumn(rowsOf(s))} {...handlers} />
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
  ...handlers
}: {
  s: TabSection
  rows: TabRow[]
  name?: string
  /** the leading column's width; default: of the section's own rows */
  column?: 0 | 30 | 42
  showAll?: { total: number; to: string }
} & RowHandlers) {
  const { t } = useTranslation()
  // The leading column is there when any row of the section has an emoji or a lead, so the titles line up.
  const col = column ?? leadColumn(rowsOf(s))
  return (
    <Section
      id={`tab-section-${s.id}`}
      header={s.title && <SectionTitle>{s.title}</SectionTitle>}
      footer={s.footer && <span className="block px-1">{s.footer}</span>}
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
      <Link to={to} className={cn('flex min-h-[52px] min-w-0 flex-1 items-center gap-3 ps-5 pe-5 text-start outline-offset-[-2px]', PRESSED)}>
        {column > 0 && <span aria-hidden className={cn('shrink-0', SLOT[column])} />}
        <span className="min-w-0 flex-1 type-body">{t('tabpage.show_all', { total })}</span>
        <ChevronRight aria-hidden className="size-4 shrink-0 text-label-3 rtl:-scale-x-100" strokeWidth={2.75} />
      </Link>
    </div>
  )
}

function TabRowView({
  section,
  row,
  column,
  to,
  onOpenUrl,
  onActions,
  onTap,
}: {
  section: string
  row: TabRow
  column: 0 | 30 | 42
  to: string | undefined
} & RowHandlers) {
  const { t } = useTranslation()
  // Only an https URL with a host is ever offered; the hub checks it too, so anything else is just a row. A page wins over a URL.
  const link = !to && !!hostOf(row.url)
  const actions = row.actions ?? []
  const hasActions = actions.length > 0
  // A `tap` runs its action (never with a page or a URL, which win). A row whose only action is its tap needs no "…".
  const tap = tapActionOf(row, to)
  const soleTap = !!tap && actions.length === 1
  // The "…" opens the menu; a row with a URL keeps it too, because a mouse and a keyboard have no swipe to reach its actions.
  const ellipsis = hasActions && !to && !soleTap
  const menuRow = hasActions && !to && !link && !tap
  const people = row.people ?? []
  const lead = leadOf(row)
  // An action row ("Add…"): a tap with a lead in the accent tone draws its title in the accent colour, like Settings.
  const actionRow = !!tap && lead?.tone === 'accent'
  const hasMeta = !!(row.detail || row.subtitle || row.badge)
  const inner = (
    <>
      {column > 0 && (
        <span className={cn('grid shrink-0 place-items-center', SLOT[column])}>
          {lead ? <LeadTile lead={lead} fallbackKey={row.id} /> : row.emoji ? <EmojiTile emoji={row.emoji} /> : null}
        </span>
      )}
      <span className="flex min-w-0 flex-1 flex-col">
        <span className={cn('line-clamp-2 type-body [overflow-wrap:anywhere]', actionRow && 'text-accent-text')}>{row.title}</span>
        {(hasMeta || people.length > 0) && (
          // 10 px under the title; with people the line is 24 px tall and 12 px under it. The people sit at its trailing end and
          // move to a line of their own when the text and they do not fit together.
          <span className={cn('flex flex-wrap items-center justify-between gap-x-2 gap-y-1.5', people.length > 0 ? 'mt-3 min-h-6' : 'mt-2.5')}>
            {hasMeta && (
              <span className="flex max-w-full min-w-0 items-center gap-1.5 type-subheadline text-label-2">
                {(row.detail || row.subtitle) && (
                  <span className="truncate">
                    {row.detail && <span className="font-medium tabular-nums">{row.detail}</span>}
                    {row.detail && row.subtitle && <span aria-hidden className="text-label-3">{' · '}</span>}
                    {row.subtitle}
                  </span>
                )}
                {row.badge && (
                  <span className={cn('inline-block shrink-0 rounded-full px-[7px] text-[12px] leading-[17px] font-semibold whitespace-nowrap', badgeClass(row.badge.tone))}>{row.badge.text}</span>
                )}
              </span>
            )}
            {people.length > 0 && <PeopleChips people={people} />}
          </span>
        )}
      </span>
      {link && <ExternalLink aria-hidden className="size-4 shrink-0 text-label-3" />}
    </>
  )
  const classes = cn('flex min-h-[52px] min-w-0 flex-1 items-center gap-3 py-[14.5px] ps-5 text-start outline-offset-[-2px]', ellipsis ? 'pe-1' : 'pe-5', (to || link || tap || menuRow) && PRESSED)
  return (
    <div
      className={cn('fh-row flex items-center', INSET[column])}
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
        <Link to={to} className={classes}>
          {inner}
        </Link>
      ) : link ? (
        <button type="button" onClick={() => onOpenUrl(row)} className={classes}>
          {inner}
        </button>
      ) : tap ? (
        <button type="button" onClick={() => onTap(section, row, tap)} className={classes}>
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
          className="me-2 inline-flex size-11 shrink-0 items-center justify-center rounded-full text-label-2 hover:text-label"
        >
          <Ellipsis aria-hidden className="size-5" strokeWidth={2.4} />
        </button>
      )}
    </div>
  )
}

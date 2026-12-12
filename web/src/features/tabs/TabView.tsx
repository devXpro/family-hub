import { cn, EmptyState, Section } from '@devxpro/mcp-gatekeeper-ui'
import { Ellipsis, ExternalLink, Inbox } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { PeopleChips } from '@/components/ui/people'
import { SectionTitle } from '@/components/ui/section-title'
import { badgeClass, hostOf, isEmptyDocument, rowsOf, sectionsOf, type TabDocument, type TabRow } from '@/lib/tabs'

// The module's document drawn as grouped lists (DESIGN.md §8.9, CONTRACT.md "Tabs"). Every string a module sends is a
// React text node: nothing here interprets markup, and nothing sets innerHTML. A row with a page is a link to it (no
// "…": its actions are on the page and in the context menu); a row with a URL is a button that asks the page to
// confirm; a row with actions and no page has a quiet "…" at its trailing edge.

export interface TabViewProps {
  doc: TabDocument
  /** a tap on a row with a URL */
  onOpenUrl: (row: TabRow) => void
  /** the "…" of a row: the page lists its actions */
  onActions: (section: string, row: TabRow) => void
  /** the route of a row's page, for a row that has one and a hub that serves pages; undefined: the row has no page here */
  pageTo?: (section: string, row: TabRow) => string | undefined
}

export function TabView({ doc, onOpenUrl, onActions, pageTo }: TabViewProps) {
  const { t } = useTranslation()
  if (isEmptyDocument(doc)) {
    return <EmptyState icon={Inbox} title={doc.empty?.title || t('tabpage.empty.title')} text={doc.empty ? doc.empty.text : t('tabpage.empty.text')} />
  }
  return (
    <>
      {sectionsOf(doc)
        .filter((s) => rowsOf(s).length > 0)
        .map((s) => {
          // The emoji column is there when any row of the section has an emoji, so the titles line up.
          const emojis = rowsOf(s).some((r) => !!r.emoji)
          return (
            <Section key={s.id} id={`tab-section-${s.id}`} header={s.title && <SectionTitle>{s.title}</SectionTitle>} footer={s.footer} label={s.title ? undefined : t('tabpage.section')}>
              {rowsOf(s).map((row) => (
                <TabRowView key={row.id} row={row} emojiColumn={emojis} to={pageTo?.(s.id, row)} onOpenUrl={onOpenUrl} onActions={() => onActions(s.id, row)} />
              ))}
            </Section>
          )
        })}
    </>
  )
}

function TabRowView({
  row,
  emojiColumn,
  to,
  onOpenUrl,
  onActions,
}: {
  row: TabRow
  emojiColumn: boolean
  to: string | undefined
  onOpenUrl: (row: TabRow) => void
  onActions: () => void
}) {
  const { t } = useTranslation()
  // Only an https URL with a host is ever offered; the hub checks it too, so anything else is just a row. A page wins over a URL.
  const link = !to && !!hostOf(row.url)
  const hasActions = (row.actions ?? []).length > 0
  const people = row.people ?? []
  const inner = (
    <>
      {emojiColumn && (
        <span aria-hidden={row.emoji ? undefined : true} className="w-7 shrink-0 self-start pt-px text-center text-[22px] leading-[22px]">
          {row.emoji}
        </span>
      )}
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="line-clamp-2 type-body">{row.title}</span>
        {(row.detail || row.subtitle || row.badge || people.length > 0) && (
          <span className="mt-1.5 flex flex-wrap items-center gap-x-1.5 gap-y-1 text-[14px] leading-[18px] text-label-2">
            {row.detail && <span className="min-w-0 font-semibold text-label tabular-nums">{row.detail}</span>}
            {row.subtitle && (
              <span className="min-w-0">
                {row.detail && <span aria-hidden>· </span>}
                {row.subtitle}
              </span>
            )}
            {row.badge && (
              <span className={cn('inline-block rounded-md px-[7px] py-0.5 text-[12px] leading-4 font-semibold whitespace-nowrap', badgeClass(row.badge.tone))}>{row.badge.text}</span>
            )}
            <span className="grow" />
            {people.length > 0 && <PeopleChips people={people} />}
          </span>
        )}
      </span>
      {link && <ExternalLink aria-hidden className="size-4 shrink-0 text-label-3" />}
    </>
  )
  const classes = cn(
    'flex min-w-0 flex-1 items-center gap-3 py-[11px] ps-4 text-start outline-offset-[-2px]',
    hasActions && !to ? 'pe-1' : 'pe-4',
    (to || link) && 'transition-colors duration-75 hover:bg-[color-mix(in_srgb,var(--row-pressed)_45%,transparent)] active:bg-[var(--row-pressed)]',
  )
  return (
    <div
      className={cn('fh-row flex items-center', emojiColumn ? '[--row-inset:56px]' : '[--row-inset:16px]')}
      onContextMenu={
        hasActions
          ? (e) => {
              e.preventDefault()
              onActions()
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
      ) : (
        <div className={classes}>{inner}</div>
      )}
      {hasActions && !to && (
        <button
          type="button"
          onClick={onActions}
          aria-label={t('tabpage.actions', { title: row.title })}
          className="me-2 inline-flex size-9 shrink-0 items-center justify-center rounded-full text-label-3 hover:text-label-2"
        >
          <Ellipsis aria-hidden className="size-5" />
        </button>
      )}
    </div>
  )
}

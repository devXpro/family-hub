import { EmptyState, Row, Section } from '@devxpro/mcp-gatekeeper-ui'
import { Ellipsis, ExternalLink, Inbox } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { badgeClass, hostOf, isEmptyDocument, rowsOf, sectionsOf, type TabDocument, type TabRow } from '@/lib/tabs'

// The module's document drawn as grouped lists (DESIGN.md §8.9, CONTRACT.md "Tabs"). Every string a module sends is a
// React text node: nothing here interprets markup, and nothing sets innerHTML. A row with a URL is a button that asks
// the page to confirm; a row with actions has a "…" button beside it.

export interface TabViewProps {
  doc: TabDocument
  /** a tap on a row with a URL */
  onOpenUrl: (row: TabRow) => void
  /** the "…" of a row: the page lists its actions */
  onActions: (section: string, row: TabRow) => void
}

export function TabView({ doc, onOpenUrl, onActions }: TabViewProps) {
  const { t } = useTranslation()
  if (isEmptyDocument(doc)) {
    return <EmptyState icon={Inbox} title={doc.empty?.title || t('tabpage.empty.title')} text={doc.empty ? doc.empty.text : t('tabpage.empty.text')} />
  }
  return (
    <>
      {sectionsOf(doc)
        .filter((s) => rowsOf(s).length > 0)
        .map((s) => (
          <Section key={s.id} id={`tab-section-${s.id}`} header={s.title} footer={s.footer} label={s.title ? undefined : t('tabpage.section')}>
            {rowsOf(s).map((row) => (
              <TabRowView key={row.id} row={row} onOpenUrl={onOpenUrl} onActions={() => onActions(s.id, row)} />
            ))}
          </Section>
        ))}
    </>
  )
}

function TabRowView({ row, onOpenUrl, onActions }: { row: TabRow; onOpenUrl: (row: TabRow) => void; onActions: () => void }) {
  const { t } = useTranslation()
  // Only an https URL with a host is ever offered; the hub checks it too, so anything else is just a row.
  const link = !!hostOf(row.url)
  const hasActions = (row.actions ?? []).length > 0
  const main = (
    <Row
      wrap
      leading={row.emoji ? <span className="w-[30px] text-center text-[24px] leading-none">{row.emoji}</span> : undefined}
      title={
        <>
          {row.title}
          {row.badge && (
            <span className={`ms-2 inline-block rounded-full px-2 py-px align-middle text-[12px] leading-4 font-semibold ${badgeClass(row.badge.tone)}`}>
              {row.badge.text}
            </span>
          )}
        </>
      }
      subtitle={row.subtitle}
      trailing={
        row.detail || link ? (
          <>
            {row.detail && <span className="min-w-0 truncate">{row.detail}</span>}
            {link && <ExternalLink aria-hidden className="size-4 shrink-0 text-label-3" />}
          </>
        ) : undefined
      }
      onClick={link ? () => onOpenUrl(row) : undefined}
    />
  )
  return (
    <div className={`fh-row ${row.emoji ? '[--row-inset:60px]' : ''}`}>
      {hasActions ? (
        <div className="flex items-center">
          <div className="min-w-0 flex-1">{main}</div>
          <button
            type="button"
            onClick={onActions}
            aria-label={t('tabpage.actions', { title: row.title })}
            className="me-3 inline-flex size-9 shrink-0 items-center justify-center rounded-full bg-fill text-label-2 hover:brightness-110"
          >
            <Ellipsis aria-hidden className="size-5" />
          </button>
        </div>
      ) : (
        main
      )}
    </div>
  )
}

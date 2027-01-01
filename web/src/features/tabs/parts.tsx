import { Button, ButtonLink, cn, Section } from '@devxpro/mcp-gatekeeper-ui'
import { Copy, Search } from 'lucide-react'
import { useMemo, useState, type Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { IntentLink } from '@/components/ui/intent-link'
import { StatusGlyph, TabSymbol } from '@/components/ui/lead'
import { MetaLine } from '@/components/ui/meta-line'
import { SectionTitle } from '@/components/ui/section-title'
import { attentionTone, metaParts, toneText, type TabAttention } from '@/lib/tabs'
import { copyWithToast, qrPath, usePhoneLayout } from '@/lib/tabui'

// The generic elements of a module's tab added in the UI build (docs/CONTRACT.md "Tabs"): the attention card, the
// section search, the QR element and the steps block. Each is drawn from contract fields only, every module text is a
// React text node (R12), and every control has a 44 px target (R10).

/**
 * AttentionCard is the document's `attention` under the hub's own header «Waiting for you»: the tone's status glyph in
 * the leading column, the title (3 lines, then cut), the subtitle (a meta line, never cut), and a full-width tinted
 * button on the tab's row margins (20) with the action's icon and label. It never speaks with the hub's voice: the glyph and the
 * words are the module's. A live action is a link to the hub's own viewer route; any other kind goes to `onAction`.
 */
export function AttentionCard({ attention, to, waiting, onAction }: { attention: TabAttention; to?: string; /** its form is on its way: the button spins */ waiting?: boolean; onAction: () => void }) {
  const { t } = useTranslation()
  const tone = attentionTone(attention)
  const icon = attention.action.icon && <TabSymbol name={attention.action.icon} className="size-5" strokeWidth={2.1} />
  return (
    <Section id="tab-attention" header={<SectionTitle>{t('tabpage.attention.header')}</SectionTitle>} className="mb-8">
      <div data-attention={tone} className="flex items-start gap-3 ps-5 pe-5 pt-[14px] pb-3">
        <span className={cn('-mt-1 shrink-0', toneText(tone))}>
          <StatusGlyph name={tone === 'danger' ? 'alert' : 'attention'} />
        </span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="line-clamp-3 type-body [overflow-wrap:anywhere]">{attention.title}</span>
          {attention.subtitle && <MetaLine parts={metaParts(attention.subtitle)} className="mt-1 type-subheadline text-label-2" />}
        </span>
      </div>
      {/* The button on the tab's row margins (20, as the rows; FIXES-polish P6, D-B5). */}
      <div className="px-5 pb-4">
        {to ? (
          <ButtonLink to={to} variant="tinted" size="md" className="min-h-11 w-full" icon={icon}>
            {attention.action.title}
          </ButtonLink>
        ) : (
          <Button variant="tinted" size="md" className="min-h-11 w-full" icon={icon} loading={waiting} onClick={onAction}>
            {attention.action.title}
          </Button>
        )}
      </div>
    </Section>
  )
}

/** SearchLink is the magnifier at the end of a section's header (BB2): it opens the section's page with its search focused. */
export function SearchLink({ to, label }: { to: string; label: string }) {
  return (
    <IntentLink to={to} aria-label={label} title={label} className="-my-2.5 -me-2 inline-grid size-11 shrink-0 place-items-center rounded-full text-accent-text hover:bg-fill">
      <Search aria-hidden className="size-5" strokeWidth={2.2} />
    </IntentLink>
  )
}

/**
 * SearchField is a section page's search: a pill with the magnifier, the placeholder, a visible accent focus ring and an
 * accent caret, and its own clear button (a circled ✕ in label-3, a 44 px target) while it holds text.
 */
export function SearchField({
  value,
  onChange,
  placeholder,
  autoFocus,
  className,
  inputRef,
}: {
  value: string
  onChange: (v: string) => void
  placeholder: string
  autoFocus?: boolean
  className?: string
  inputRef?: Ref<HTMLInputElement>
}) {
  const { t } = useTranslation()
  return (
    <div className={cn('relative', className)}>
      <Search aria-hidden className="pointer-events-none absolute start-3.5 top-1/2 size-[18px] -translate-y-1/2 text-label-2" />
      <input
        ref={inputRef}
        type="search"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        aria-label={placeholder}
        placeholder={placeholder}
        autoComplete="off"
        autoCorrect="off"
        spellCheck={false}
        // The magnifier asked for the field: focusing it is the point.
        autoFocus={autoFocus}
        // Tailwind 4's outline-none also sets the outline style to none: the ring needs outline-solid to show.
        className="h-10 w-full rounded-full bg-fill ps-10 pe-11 type-body text-label caret-accent outline-none placeholder:text-label-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent focus-visible:outline-solid [&::-webkit-search-cancel-button]:appearance-none"
      />
      {value && (
        <button
          type="button"
          aria-label={t('tabpage.search.clear')}
          onClick={() => onChange('')}
          className="absolute end-0 top-1/2 grid size-11 -translate-y-1/2 place-items-center text-label-3 hover:text-label-2"
        >
          <svg aria-hidden viewBox="0 0 20 20" className="size-[17px]">
            <circle cx="10" cy="10" r="9" fill="currentColor" />
            <path d="M7 7l6 6M13 7l-6 6" stroke="var(--surface-1)" strokeWidth="1.8" strokeLinecap="round" />
          </svg>
        </button>
      )}
    </div>
  )
}

/** QrImage draws the code on the device as inline SVG (no service, no blob: URL), black on a white plate in both appearances. */
function QrImage({ text, label }: { text: string; label: string }) {
  const { d, size } = useMemo(() => qrPath(text), [text])
  return (
    <span className="inline-flex rounded-lg bg-white p-1 shadow-[0_0_0_0.5px_rgba(0,0,0,0.08)]">
      <svg role="img" aria-label={label} data-qr width={192} height={192} viewBox={`0 0 ${size} ${size}`} shapeRendering="crispEdges">
        <rect width={size} height={size} fill="#ffffff" />
        <path d={d} fill="#000000" />
      </svg>
    </span>
  )
}

/**
 * QrBlock is a page's `qr` block. Wide: the QR first, then the code in mono, then «Copy». On a phone: the code first,
 * then «Copy» and «Show QR code» side by side at the element's width while both labels fit (words only), else one above
 * the other; «Show QR code» puts the QR above the code and goes away. «Copy» copies `text`, so a paste equals a scan.
 */
export function QrBlock({ text, caption }: { text: string; caption?: string }) {
  const { t } = useTranslation()
  const phone = usePhoneLayout()
  const [shown, setShown] = useState(false)
  const code = (
    <code dir="ltr" className="font-mono text-[20px] leading-7 tracking-[0.08em] [overflow-wrap:anywhere] text-label select-all">
      {caption || text}
    </code>
  )
  const copy = (bare: boolean) => (
    <Button
      variant="tinted"
      size="md"
      className={cn('min-h-11', bare && 'min-w-max grow basis-0')}
      icon={bare ? undefined : <Copy aria-hidden className="size-[18px]" />}
      onClick={() => void copyWithToast(text, t('tabpage.copied'))}
    >
      {t('tabpage.qr.copy')}
    </Button>
  )
  const qr = <QrImage text={text} label={caption || text} />
  if (phone) {
    return (
      <div className="flex flex-col items-center gap-3 px-4 pt-5 pb-4">
        {shown && qr}
        {code}
        <div className="flex w-full flex-wrap gap-2">
          {copy(true)}
          {!shown && (
            <Button variant="tinted" size="md" className="min-h-11 min-w-max grow basis-0" onClick={() => setShown(true)}>
              {t('tabpage.qr.show')}
            </Button>
          )}
        </div>
      </div>
    )
  }
  return (
    <div className="flex flex-col items-center gap-3 px-5 pt-5 pb-4">
      {qr}
      {code}
      {copy(false)}
    </div>
  )
}

/** StepsBlock is a page's `steps` block in the hub's StepList layout: a 22 px number circle and a hanging indent. */
export function StepsBlock({ steps }: { steps: string[] }) {
  return (
    <ol className="flex flex-col gap-4 px-5 py-4">
      {steps.map((s, i) => (
        <li key={i} className="flex gap-3">
          <span aria-hidden className="mt-px grid size-[22px] shrink-0 place-items-center rounded-full bg-accent-tint text-[13px] leading-none font-semibold text-accent-tinted tabular-nums">
            {i + 1}
          </span>
          <span className="min-w-0 flex-1 type-body [overflow-wrap:anywhere]">{s}</span>
        </li>
      ))}
    </ol>
  )
}

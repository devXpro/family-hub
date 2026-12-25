import { cn } from '@devxpro/mcp-gatekeeper-ui'
import { createElement, useId, type CSSProperties } from 'react'
import { monogramColorVars } from '@/lib/people'
import { DEFAULT_TAB_ICON, isStatusIcon, tabIcon, monogramOf, TAB_ICONS, TAB_TINTS, toneText, type TabLead } from '@/lib/tabs'

// What a row or a page draws in its leading slot (docs/CONTRACT.md "Tabs", `lead`; DESIGN.md §8.9): an emoji tile, a
// monogram tile tinted with its colour, an object symbol in its tone on the neutral tile, or a status symbol drawn bare
// and filled. Everything is decoration: the row's title names it, so every element here is hidden from assistive tech.

const ROUNDED: CSSProperties = { fontFamily: "ui-rounded, 'SF Pro Rounded', system-ui, sans-serif" }

/** EmojiTile is the emoji on the neutral tile: 42 px in rows (emoji 26, radius 10.5), 64 px in a page header (emoji 32, radius 16). */
export function EmojiTile({ emoji, size = 'row' }: { emoji: string; size?: 'row' | 'page' }) {
  return (
    <span
      aria-hidden
      className={cn('grid shrink-0 place-items-center bg-fill leading-none', size === 'row' ? 'size-[42px] rounded-[10.5px] text-[26px]' : 'size-16 rounded-2xl text-[32px]')}
    >
      {emoji}
    </span>
  )
}

/**
 * LeadTile draws a lead. `fallbackKey` is the row's id, the monogram's colour key when the lead names none. The row's
 * tile is 30 px (radius 7.5); the page's is 64 px (radius 16) with a 30 px monogram or symbol.
 */
export function LeadTile({ lead, fallbackKey, size = 'row' }: { lead: TabLead; fallbackKey: string; size?: 'row' | 'page' }) {
  const page = size === 'page'
  if (lead.monogram?.trim()) {
    return (
      <span
        aria-hidden
        data-lead="monogram"
        style={{ ...monogramColorVars(lead.key || fallbackKey), ...ROUNDED }}
        className={cn(
          'grid shrink-0 place-items-center leading-none font-semibold text-[var(--person-light)] dark:text-[var(--person-dark)]',
          'bg-[color-mix(in_srgb,var(--person-light)_16%,transparent)] dark:bg-[color-mix(in_srgb,var(--person-dark)_22%,transparent)]',
          page ? 'size-16 rounded-2xl text-[30px]' : 'size-[30px] rounded-[7.5px] text-[15px]',
        )}
      >
        {monogramOf(lead.monogram)}
      </span>
    )
  }
  const name = lead.symbol ?? ''
  if (isStatusIcon(name) && !page) return <StatusGlyph name={name} className={toneText(lead.tone)} />
  const Icon = TAB_ICONS[name] ?? DEFAULT_TAB_ICON
  // A symbol with its own colour (a file type) is drawn in it on the neutral tile, whatever the lead's tone.
  const tint = TAB_TINTS[name]
  return (
    <span
      aria-hidden
      data-lead="symbol"
      style={tint && ({ '--tint-light': tint.light, '--tint-dark': tint.dark } as CSSProperties)}
      className={cn(
        'grid shrink-0 place-items-center bg-fill',
        tint ? 'text-[var(--tint-light)] dark:text-[var(--tint-dark)]' : toneText(lead.tone),
        page ? 'size-16 rounded-2xl' : 'size-[30px] rounded-[7.5px]',
      )}
    >
      <Icon className={page ? 'size-[30px]' : 'size-5'} strokeWidth={page ? 1.8 : 2} />
    </span>
  )
}

// The status symbols, filled (SF's checkmark.circle.fill and its kin): a solid shape in the tone with the glyph cut out of it.
const SHAPE: Record<string, string> = {
  attention: 'M12 2.6c.65 0 1.3.35 1.65 1l8.05 14.2c.75 1.3-.2 2.9-1.65 2.9H3.95c-1.45 0-2.4-1.6-1.65-2.9L10.35 3.6c.35-.65 1-1 1.65-1z',
}
const GLYPH: Record<string, string> = {
  done: 'M7.4 12.4l3.2 3.2 6-6.6',
  failed: 'M8.6 8.6l6.8 6.8M15.4 8.6l-6.8 6.8',
  skipped: 'M7.6 12h8.8',
  attention: 'M12 8.8v5M12 17.2v.1',
  waiting: 'M8.8 7.2h6.4M8.8 16.8h6.4M9.2 7.2c0 3.2 2.8 3.4 2.8 4.8s-2.8 1.6-2.8 4.8M14.8 7.2c0 3.2-2.8 3.4-2.8 4.8s2.8 1.6 2.8 4.8',
  // Not a contract symbol: the attention card's danger glyph, «!» in a filled circle (exclamationmark.circle.fill).
  alert: 'M12 7.2v5.6M12 16.6v.1',
  // Not a contract symbol: a document, the tunnel's event «Profile uploaded» (a grey filled circle) and its profile tile.
  doc: 'M9 6.6h4.2l2.8 2.8v8H9zM13.2 6.6v2.8H16M10.8 12.6h3.4M10.8 15h3.4',
}

/** StatusGlyph is a status symbol bare: no tile, filled, 23 px centred in the 30 px slot. */
export function StatusGlyph({ name, className }: { name: string; className?: string }) {
  const id = useId()
  return (
    <span aria-hidden data-lead="status" className={cn('grid size-[30px] shrink-0 place-items-center', className)}>
      <svg viewBox="0 0 24 24" className="size-[23px]">
        <mask id={id} maskUnits="userSpaceOnUse" x="0" y="0" width="24" height="24">
          <rect width="24" height="24" fill="#fff" />
          <path d={GLYPH[name] ?? GLYPH.done} fill="none" stroke="#000" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" />
        </mask>
        <g mask={`url(#${id})`} fill="currentColor">
          {SHAPE[name] ? <path d={SHAPE[name]} /> : <circle cx="12" cy="12" r="10.4" />}
        </g>
      </svg>
    </span>
  )
}

/** DocTile is a grey 30 px tile with the white document glyph: the lead of a row about a file (the tunnel's «Profile»). */
export function DocTile() {
  return (
    <span aria-hidden className="inline-grid size-[30px] shrink-0 place-items-center rounded-sm bg-tile-gray text-white">
      <svg viewBox="0 0 24 24" className="size-[22px]">
        <path d={GLYPH.doc} fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    </span>
  )
}

/** WarningMark is the filled warning triangle at a footnote's size, in currentColor, so a warning line does not ride on its hue alone. */
export function WarningMark({ className }: { className?: string }) {
  const id = useId()
  return (
    <svg aria-hidden viewBox="0 0 24 24" className={cn('inline-block size-[14px] shrink-0', className)}>
      <mask id={id} maskUnits="userSpaceOnUse" x="0" y="0" width="24" height="24">
        <rect width="24" height="24" fill="#fff" />
        <path d={GLYPH.attention} fill="none" stroke="#000" strokeWidth="2.4" strokeLinecap="round" />
      </mask>
      <path d={SHAPE.attention} fill="currentColor" mask={`url(#${id})`} />
    </svg>
  )
}

/** TabSymbol is a contract symbol by name in the current colour (an unknown name: the default icon), for buttons and menus. */
export function TabSymbol({ name, className, strokeWidth = 2 }: { name: string; className?: string; strokeWidth?: number }) {
  return createElement(tabIcon(name), { 'aria-hidden': true, className, strokeWidth })
}

import { cn } from '@devxpro/mcp-gatekeeper-ui'
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'

// A row on the card grid (docs/CONTRACT.md "Tabs", renderer rule R1; FORKS.md "Card grid"): a 30 px leading column at
// the card's 16 px inset, the text at 58, the trailing elements on the card's 16 px edge, the separator at the hub's
// icon inset (60 px). Up to 3 lines the leading and trailing elements are centred on the text block; from 4 lines both
// sit on the title line, and the lines under the title run under the trailing column.

/** A title (22) and two more lines come to about 70 px; anything taller than 76 is 4 lines or more. */
const THREE_LINES = 76

export function CardRow({
  lead,
  title,
  body,
  trailing,
  onClick,
  interactiveTrailing,
  className,
  label,
  testId,
}: {
  lead?: ReactNode
  title: ReactNode
  /** the lines under the title (meta line, badges, the deployer's words), drawn in --label-2 */
  body?: ReactNode
  trailing?: ReactNode
  /** the row opens something: a button, or a clickable area when the trailing part has controls of its own */
  onClick?: () => void
  /** the trailing part holds buttons or switches, so the row cannot be one button */
  interactiveTrailing?: boolean
  className?: string
  label?: string
  testId?: string
}) {
  const text = useRef<HTMLSpanElement>(null)
  const [tall, setTall] = useState(false)
  useLayoutEffect(() => {
    const el = text.current
    if (!el || typeof ResizeObserver === 'undefined') return
    // Measured in the centred layout; once a row is tall it stays so, without flip-flopping as its text widens.
    const check = () => {
      if (el.getBoundingClientRect().height > THREE_LINES) setTall(true)
    }
    check()
    const ro = new ResizeObserver(check)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  const grid = cn(
    'fh-row grid w-full grid-cols-[30px_minmax(0,1fr)_auto] gap-x-3 px-4 text-start [--row-inset:60px]',
    body ? 'min-h-[60px] py-2.5' : 'min-h-[52px] py-[11px]',
    onClick && 'cursor-pointer outline-offset-[-2px] transition-colors duration-75 hover:bg-[color-mix(in_srgb,var(--row-pressed)_45%,transparent)] active:bg-[var(--row-pressed)]',
    className,
  )
  const inner = (
    <>
      <span className={cn('col-start-1 flex items-center justify-center', tall ? 'row-start-1 h-[1lh] self-start type-body' : 'row-span-2 self-center')}>{lead}</span>
      <span ref={text} className={cn('col-start-2 flex min-w-0 flex-col', tall ? 'row-start-1 self-start' : 'row-span-2 self-center')}>
        <span className="type-body [overflow-wrap:anywhere]">{title}</span>
        {body && !tall && <span className="mt-0.5 flex flex-col items-start gap-1 type-subheadline text-label-2">{body}</span>}
      </span>
      {body && tall && <span className="col-span-2 col-start-2 row-start-2 mt-0.5 flex min-w-0 flex-col items-start gap-1 type-subheadline text-label-2">{body}</span>}
      {/* Laid out 30 px tall like the leading column (44 px targets overflow it evenly), so a one-line row stays 52;
          on a tall row's title line both columns are one line tall, so the switch never sets the title line's height. */}
      {trailing && <span className={cn('col-start-3 flex items-center justify-end gap-1', tall ? 'row-start-1 h-[1lh] self-start type-body' : 'row-span-2 h-[30px] self-center')}>{trailing}</span>}
    </>
  )
  if (onClick && !interactiveTrailing) {
    return (
      <button type="button" onClick={onClick} aria-label={label} data-testid={testId} className={grid}>
        {inner}
      </button>
    )
  }
  return (
    <div className={grid} onClick={onClick} data-testid={testId}>
      {inner}
    </div>
  )
}

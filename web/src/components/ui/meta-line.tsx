import { cn } from '@devxpro/mcp-gatekeeper-ui'
import type { ReactNode } from 'react'

// A meta line (docs/CONTRACT.md "Tabs", renderer rules R3–R5): its parts, «12:10 · stays open until 13:00», break only
// between parts and never draw a «·» at the start of a line. Each part is an inline block that stays whole while it
// fits a line (and wraps at spaces inside only when it alone is wider); its «·» sits in the part's own 0.8 em start
// padding, the width of « · ». The line box is pulled 0.8 em to the start inside a clipping box, so the «·» of a part
// that opens a line falls outside, and every line's text starts at the edge. A badge comes after the text, 6 px on,
// without a «·», and moves whole to the next line when it does not fit after the text (R4): it never squeezes the text,
// and the text is cut only after that (R3).

type Part = ReactNode | false | null | undefined | ''

const PART = 'relative inline-block max-w-full ps-[0.8em] align-top'
const DOT = "before:absolute before:start-0 before:top-0 before:w-[0.8em] before:text-center before:text-label-3 before:content-['·']"

export function MetaLine({
  parts,
  badge,
  cut = false,
  className,
}: {
  parts: Part[]
  /** a tinted badge after the text: one line, never cut, wrapping as a whole */
  badge?: ReactNode
  /** an ordinary meta line: at most 3 lines, then cut (R3); a status or error line never is (R5) */
  cut?: boolean
  className?: string
}) {
  const list = parts.filter((p): p is Exclude<Part, false | null | undefined | ''> => p !== false && p !== null && p !== undefined && p !== '')
  if (list.length === 0 && !badge) return null
  const text = list.length > 0 && (
    <span data-meta-line className="block min-w-0 overflow-hidden [hyphens:manual] [overflow-wrap:anywhere]">
      <span className={cn('-ms-[0.8em] block', cut && 'line-clamp-3')}>
        {list.map((p, i) => (
          <span key={i} className={cn(PART, DOT)}>
            {p}
          </span>
        ))}
      </span>
    </span>
  )
  if (!badge) return <span className={cn('block min-w-0', className)}>{text}</span>
  return (
    <span className={cn('flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1', className)}>
      {text}
      <span className="flex shrink-0 whitespace-nowrap">{badge}</span>
    </span>
  )
}

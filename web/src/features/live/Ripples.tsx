import { cn } from '@devxpro/mcp-gatekeeper-ui'
import { fieldOnScreen, type Size, type ZoomView } from '@/lib/live'
import type { Ripple } from './useRipples'

/**
 * Ripples draws the tap rings over the picture (LIVE-SPEC «Ripples»): an expanding 2 px ring at each click, the
 * person's in accent blue, the agent's in orange, so it is clear who clicked and nothing tapped is hidden. Reduce
 * Motion gets a still ring that fades (styles/index.css). `box` and `view` place the page's points on screen.
 */
export function Ripples({ ripples, box, view }: { ripples: Ripple[]; box: Size; view: ZoomView }) {
  if (ripples.length === 0) return null
  return (
    <div aria-hidden className="pointer-events-none absolute inset-0 z-[5] overflow-hidden">
      {ripples.map((r) => {
        const p = fieldOnScreen({ x: r.at.x, y: r.at.y, w: 0, h: 0 }, box, view)
        return (
          <span
            key={r.id}
            data-ripple={r.by}
            style={{ left: p.x, top: p.y }}
            className={cn('live-ripple', r.by === 'agent' ? 'text-[#FF9F0A]' : 'text-[#0A84FF]')}
          />
        )
      })}
    </div>
  )
}

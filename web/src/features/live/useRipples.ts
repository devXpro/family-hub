import { useCallback, useEffect, useRef, useState } from 'react'
import type { Point } from '@/lib/live'

/** How long a ripple stays in the page: its 350 ms ring (200 ms under Reduce Motion) and a margin. */
export const RIPPLE_MS = 400

/** Who clicked: the person (drawn here, never echoed) or the agent (the module's `tap`). */
export type RippleBy = 'person' | 'agent'

export interface Ripple {
  id: number
  /** the page's point, 0..1 over the frame: the ring follows the picture if it moves meanwhile */
  at: Point
  by: RippleBy
}

/**
 * useRipples keeps the rings on screen: `add` draws one at a page's point, gone after RIPPLE_MS. Several may overlap.
 */
export function useRipples(): {
  ripples: Ripple[]
  add: (at: Point, by: RippleBy) => void
} {
  const [ripples, setRipples] = useState<Ripple[]>([])
  const next = useRef(0)
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>())
  useEffect(() => {
    const all = timers.current
    return () => all.forEach(clearTimeout)
  }, [])
  const add = useCallback((at: Point, by: RippleBy) => {
    const id = ++next.current
    setRipples((rs) => [...rs, { id, at, by }])
    const timer = setTimeout(() => {
      timers.current.delete(timer)
      setRipples((rs) => rs.filter((r) => r.id !== id))
    }, RIPPLE_MS)
    timers.current.add(timer)
  }, [])
  return { ripples, add }
}

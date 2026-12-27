import { usePageTitleRef } from '@devxpro/mcp-gatekeeper-ui'
import type { ReactNode, RefObject } from 'react'

/**
 * PageTitle is the large title of a page that wraps instead of ending in an ellipsis: "Notifications and calls" does not fit
 * one line of a phone, and a module's own document title may be long. Use it inside `<Page largeTitle={false}>`; it
 * registers itself as the title, so the nav bar's inline title still fades in as it scrolls away.
 */
export function PageTitle({ children }: { children: ReactNode }) {
  const ref = usePageTitleRef()
  return (
    <h1 ref={ref as RefObject<HTMLHeadingElement>} className="pt-1 pb-5 type-large-title text-balance lg:pt-5">
      {children}
    </h1>
  )
}

/**
 * InlineTitle makes a page's inline title (the nav bar's) show at once, for a page that has no large title: it registers a
 * zero-size element at the very top as the page's title, so the bar reads it as scrolled away. Use it inside
 * `<Page largeTitle={false}>`.
 */
export function InlineTitle() {
  const ref = usePageTitleRef()
  return <div ref={ref as RefObject<HTMLDivElement>} aria-hidden className="pointer-events-none absolute top-0 h-0 w-0" />
}

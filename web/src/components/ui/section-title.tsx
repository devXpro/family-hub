import type { ReactNode } from 'react'

/** SectionTitle is the text of a list section's header at the size of the iOS grouped-list headers: 15 px semibold, normal case, in the secondary label colour. */
export function SectionTitle({ children }: { children: ReactNode }) {
  return <span className="text-[15px] leading-5 font-semibold">{children}</span>
}

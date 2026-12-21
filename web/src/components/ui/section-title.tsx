import type { ReactNode } from 'react'

/** SectionTitle is the text of a list section's header: 17 px semibold in the secondary label colour, 4 px in so it lines up with the rows' titles. */
export function SectionTitle({ children }: { children: ReactNode }) {
  return <span className="block ps-1 text-[17px] leading-[22px] font-semibold">{children}</span>
}

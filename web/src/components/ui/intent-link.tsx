// A Link that readies its screen on intent: its code with the pointer over it or the keyboard on it, its data once a
// press starts (a hover reads nothing: the rows on screen were read with the list, and moving over a long list must not
// spend the person's read limit). The tap itself is the router's: the route's loader keeps the old screen until the new
// one is whole (lib/screen.ts), and meanwhile the pressed link stays lit, as a row does on an iPhone.
import { cn, useLang } from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import type { ComponentProps } from 'react'
import { NavLink, type Link } from 'react-router'
import { LIT, warm, warmCode } from '@/lib/screen'

export function IntentLink({ to, className, ...rest }: ComponentProps<typeof Link> & { to: string; className?: string }) {
  const qc = useQueryClient()
  const lang = useLang()
  const code = () => warmCode(to)
  return (
    <NavLink to={to} end className={({ isPending }) => cn(className, isPending && LIT)} onPointerEnter={code} onFocus={code} onPointerDown={() => warm(qc, to, lang)} {...rest} />
  )
}

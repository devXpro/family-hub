// A Link that readies its screen on intent: its code with the pointer over it or the keyboard on it, its data once a
// press starts (a hover reads nothing: the rows on screen were read with the list, and moving over a long list must not
// spend the person's read limit). The tap itself is the router's: the route's loader keeps the old screen until the new
// one is whole (lib/screen.ts).
import { useLang } from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import type { ComponentProps } from 'react'
import { Link } from 'react-router'
import { warm, warmCode } from '@/lib/screen'

export function IntentLink({ to, ...rest }: ComponentProps<typeof Link> & { to: string }) {
  const qc = useQueryClient()
  const lang = useLang()
  const ready = () => warmCode(to)
  return <Link to={to} onPointerEnter={ready} onFocus={ready} onPointerDown={() => warm(qc, to, lang)} {...rest} />
}

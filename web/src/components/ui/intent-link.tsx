// A Link that reads its screen ahead on intent: the pointer over it, a press starting, the keyboard on it. The tap
// itself is the router's: the route's loader keeps the old screen until the new one is whole (lib/screen.ts).
import { useLang } from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import type { ComponentProps } from 'react'
import { Link } from 'react-router'
import { warm } from '@/lib/screen'

export function IntentLink({ to, ...rest }: ComponentProps<typeof Link> & { to: string }) {
  const qc = useQueryClient()
  const lang = useLang()
  const start = () => warm(qc, to, lang)
  return <Link to={to} onPointerEnter={start} onPointerDown={start} onFocus={start} {...rest} />
}

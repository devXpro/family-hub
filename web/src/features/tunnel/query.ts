import { api, useMe } from '@devxpro/mcp-gatekeeper-ui'
import { useQuery } from '@tanstack/react-query'
import { tunnelPath, type TunnelScope, type TunnelState } from '@/lib/tunnel'

// The tunnel's state (GET /api/account/tunnel, /api/admin/tunnel), shared by the card and its ways in, so the entry
// rows do not pull the card's code into the main bundle.

export const tunnelKey = (scope: TunnelScope) => ['tunnel', scope] as const

/** How often the open card reads the tunnel again: soon while the server applies a change, else to keep it fresh. */
const APPLYING_MS = 3_000
const FRESH_MS = 30_000

/** useTunnel reads the tunnel's state; `poll` (the open card) reads it again while it is shown. */
export function useTunnel(scope: TunnelScope, poll = false) {
  return useQuery({
    queryKey: tunnelKey(scope),
    queryFn: () => api.get<TunnelState>(tunnelPath(scope)),
    refetchInterval: (q) => {
      const s = q.state.data
      if (!poll || !s?.profile) return false
      return !s.applied || s.status?.state === 'applying' ? APPLYING_MS : FRESH_MS
    },
  })
}

/** useFamilyTunnelEntry: only a family's owner has «Family internet»; a member never sees the row. */
export function useFamilyTunnelEntry() {
  return useMe().data?.person.role === 'owner'
}

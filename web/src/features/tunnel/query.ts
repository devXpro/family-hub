import { api, useMe, type Read } from '@devxpro/mcp-gatekeeper-ui'
import { useQuery } from '@tanstack/react-query'
import { tunnelPath, type TunnelScope, type TunnelState } from '@/lib/tunnel'

// The tunnel's state (GET /api/account/tunnel, /api/admin/tunnel), shared by the card and its ways in, so the entry
// rows do not pull the card's code into the main bundle.

export const tunnelKey = (scope: TunnelScope) => ['tunnel', scope] as const

/** How often the open card reads the tunnel again: soon while the server applies a change, else to keep it fresh. */
const APPLYING_MS = 3_000
const FRESH_MS = 30_000

/** tunnelQuery is the tunnel's state; on its own page (`live`) the card reads it again in place. */
export const tunnelQuery = (scope: TunnelScope, live = false): Read<TunnelState> => ({
  queryKey: tunnelKey(scope),
  queryFn: () => api.get<TunnelState>(tunnelPath(scope)),
  live,
})

export function useTunnel(scope: TunnelScope, live = false) {
  return useQuery({
    ...tunnelQuery(scope, live),
    refetchOnMount: live,
    refetchInterval: (q) => {
      const s = q.state.data
      if (!live || !s?.profile) return false
      return !s.applied || s.status?.state === 'applying' ? APPLYING_MS : FRESH_MS
    },
  })
}

/** useFamilyTunnelEntry: only a family's owner has «Family internet»; a member never sees the row. */
export function useFamilyTunnelEntry() {
  return useMe().data?.person.role === 'owner'
}

import { api } from '@devxpro/mcp-gatekeeper-ui'
import { useQuery } from '@tanstack/react-query'
import { tunnelPath, type TunnelScope, type TunnelState } from '@/lib/tunnel'

// The tunnel's state (GET /api/account/tunnel, /api/admin/tunnel), shared by the card and its ways in, so the entry
// rows do not pull the card's code into the main bundle.

export const tunnelKey = (scope: TunnelScope) => ['tunnel', scope] as const

export function useTunnel(scope: TunnelScope, enabled = true) {
  return useQuery({ queryKey: tunnelKey(scope), queryFn: () => api.get<TunnelState>(tunnelPath(scope)), enabled })
}

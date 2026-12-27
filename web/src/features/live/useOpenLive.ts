import { useQueryClient } from '@tanstack/react-query'
import { useCallback } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { isLiveSession, livePath } from '@/lib/live'
import { tabDiscovery } from '@/lib/queries'
import { moduleScreenPath } from '@/lib/tabs'
import type { AccountModule } from '@/lib/types'

/**
 * useOpenLive opens a live session of module m: a `live` action, or the `live` of an action's answer (UI0 §1.2). The
 * session's screen viewer opens in the same tab on a hub whose discovery says `live`; anywhere else (an older hub, an
 * id of the wrong form) the module's own screen opens instead. The id only ever goes into the hub's own route.
 */
export function useOpenLive(m: Pick<AccountModule, 'id' | 'tab'>) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const { id, tab } = m
  return useCallback(
    async (session: string) => {
      let on = false
      if (isLiveSession(session)) {
        try {
          on = (await qc.fetchQuery(tabDiscovery)).live === true
        } catch {
          on = false
        }
      }
      const to = on ? livePath(id, session) : moduleScreenPath({ id, tab })
      if (to !== pathname) navigate(to)
    },
    [qc, navigate, pathname, id, tab],
  )
}

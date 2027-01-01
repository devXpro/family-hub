// Revisions of the module documents (SPEC-API §1): the hub names each tab document, row page and form with a rev
// (ETag); a read that names the rev of the copy on screen gets 304 when nothing changed, and then nothing is sent or
// drawn again. A rev lives in memory only, next to its copy in the query cache: a WeakMap from the cached object to
// its rev, so a copy the cache drops takes its rev with it. HTTP stays no-store.

import { api, type RequestOptions } from '@devxpro/mcp-gatekeeper-ui'
import { replaceEqualDeep, type QueryClient, type QueryKey } from '@tanstack/react-query'

const revs = new WeakMap<object, string>()

/** remember ties a rev to a copy (nothing for a value that is not an object, or without a rev). */
export function remember<T>(data: T, rev: string | undefined): T {
  if (rev && data && typeof data === 'object') revs.set(data, rev)
  return data
}

/** revOfCopy is the rev of a copy the cache holds, if the hub named one. */
export function revOfCopy(data: unknown): string | undefined {
  return data && typeof data === 'object' ? revs.get(data) : undefined
}

/**
 * keepRev is the queries' structuralSharing: TanStack's own (unchanged parts keep their objects, so nothing redraws),
 * and the rev moves to the object the cache keeps.
 */
export function keepRev(old: unknown, next: unknown): unknown {
  const out = replaceEqualDeep(old, next)
  const rev = revOfCopy(next)
  if (rev) remember(out, rev)
  return out
}

/**
 * readRevised reads a document with the rev of the copy cached under `key`: on 304 the cached copy itself comes back
 * (the same object, so nothing on screen changes), else the new one with its rev. A copy that came into the cache
 * meanwhile wins over this answer.
 */
export async function readRevised<T>(client: QueryClient, key: QueryKey, path: string, opts: RequestOptions): Promise<T> {
  const held = client.getQueryData<T>(key)
  const r = await api.getRevised<T>(path, revOfCopy(held), opts)
  // An action's answer, or a batch, put a copy here while this read was on its way: this read began before it.
  const now = client.getQueryData<T>(key)
  if (now !== undefined && now !== held) return now
  if (!r.same) return remember(r.data, r.rev)
  if (held !== undefined) return held
  // The copy left the cache while the answer was on its way: one ordinary read.
  const again = await api.getRevised<T>(path, undefined, opts)
  return again.same ? (undefined as T) : remember(again.data, again.rev)
}

/** store puts a copy the hub sent with its rev (a batch entry, an action's answer) into the cache. */
export function store<T>(client: QueryClient, key: QueryKey, data: T, rev: string | undefined) {
  remember(data, rev)
  const kept = client.setQueryData<T>(key, data)
  if (rev && kept !== undefined) remember(kept, rev)
}

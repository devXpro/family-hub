// Who may use a service (DESIGN.md §8.4): the words of the owner's "Who can use it" row.

import { shownName, type Member } from '@devxpro/mcp-gatekeeper-ui'
import type { TFunction } from 'i18next'
import type { ModuleAccess } from './types'

/** accessValue is the row's value: who may use the service, in words. Ids of people the account no longer lists are skipped. */
export function accessValue(t: TFunction, access: ModuleAccess, members: Member[]): string {
  if (access.mode !== 'selected') return t('access.all')
  const people = access.people ?? []
  const names = members.filter((m) => people.includes(m.id)).map((m) => shownName(m.name, t))
  if (names.length === 0) return t('access.value.only_you')
  if (names.length > 2) return t('access.value.count', { count: names.length })
  return t('access.value.names', { names: names.join(', ') })
}

import { api, Button, CheckList, errorText, quote, Section, seg, Sheet, SheetFooter, shownName, spring, toast, useLang, useStepUp, type Member } from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { Check, Lock } from 'lucide-react'
import { AnimatePresence, motion } from 'motion/react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { qk } from '@/lib/queries'
import type { AccountModule, FHAccount, ModuleAccess } from '@/lib/types'

// Who may use a service (DESIGN.md §8.4): the owner's choice between the whole family and selected people, saved with
// PUT /api/account/modules/{id}/access after a step-up. Built like the superadmin's visibility sheet.

type Mode = ModuleAccess['mode']

export function AccessSheet({ open, module: m, members, onClose }: { open: boolean; module: AccountModule; members: Member[]; onClose: () => void }) {
  const { t } = useTranslation()
  return (
    <Sheet open={open} onClose={onClose} title={t('access.title')}>
      <AccessForm module={m} members={members} onDone={onClose} />
    </Sheet>
  )
}

function AccessForm({ module: m, members, onDone }: { module: AccountModule; members: Member[]; onDone: () => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const owners = members.filter((p) => p.role === 'owner').sort((a, b) => Number(b.you) - Number(a.you))
  const others = members.filter((p) => p.role !== 'owner')
  const [mode, setMode] = useState<Mode>(m.access?.mode ?? 'all')
  const [chosen, setChosen] = useState<string[]>(m.access?.people ?? [])
  const [busy, setBusy] = useState(false)

  const save = async () => {
    setBusy(true)
    try {
      // Only people of the family who are not owners go to the hub; the owner always has access.
      const body = mode === 'all' ? { mode } : { mode, people: others.filter((p) => chosen.includes(p.id)).map((p) => p.id) }
      const stored = await withStepUp(() => api.put<ModuleAccess>(`/account/modules/${seg(m.id)}/access`, body), t('stepup.action.access', { module: quote(m.title ?? m.name, lang) }))
      if (!stored) return
      qc.setQueryData<FHAccount>(qk.account, (a) => a && { ...a, modules: (a.modules ?? []).map((x) => (x.id === m.id ? { ...x, access: stored } : x)) })
      void qc.invalidateQueries({ queryKey: qk.account })
      toast(t('common.saved'))
      onDone()
    } catch (err) {
      toast(errorText(err, t), 'warning')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div>
      <Section>
        <CheckList<Mode>
          label={t('access.title')}
          options={[
            { value: 'all', label: t('access.all') },
            { value: 'selected', label: t('access.selected') },
          ]}
          selected={[mode]}
          onToggle={setMode}
        />
      </Section>
      <AnimatePresence initial={false}>
        {mode === 'selected' && (
          <motion.div initial={{ height: 0, opacity: 0 }} animate={{ height: 'auto', opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={spring.smooth} className="overflow-hidden">
            <Section header={t('access.people')} footer={t('access.footer')} className="mt-6">
              {owners.map((p) => (
                <LockedRow key={p.id} name={shownName(p.name, t)} />
              ))}
              {others.length > 0 && (
                <div className="fh-sep">
                  <CheckList<string>
                    multiple
                    label={t('access.people')}
                    options={others.map((p) => ({ value: p.id, label: shownName(p.name, t) }))}
                    selected={chosen}
                    onToggle={(id) => setChosen((c) => (c.includes(id) ? c.filter((x) => x !== id) : [...c, id]))}
                  />
                </div>
              )}
            </Section>
          </motion.div>
        )}
      </AnimatePresence>
      <SheetFooter>
        <Button variant="filled" size="lg" loading={busy} onClick={() => void save()}>
          {t('common.save')}
        </Button>
      </SheetFooter>
    </div>
  )
}

/**
 * LockedRow is an owner in the list of people: always ticked, never a button (the shared CheckList has no disabled
 * item), with the lock to say so.
 */
function LockedRow({ name }: { name: string }) {
  const { t } = useTranslation()
  return (
    <div role="checkbox" aria-checked="true" aria-disabled="true" className="fh-row flex min-h-[60px] w-full items-center gap-3 px-4 py-2.5 text-start">
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="type-body">{name}</span>
        <span className="type-subheadline text-label-2">{t('access.owner')}</span>
      </span>
      <Lock aria-hidden className="size-4 shrink-0 text-label-3" strokeWidth={2.5} />
      <Check aria-hidden className="size-5 shrink-0 text-accent" strokeWidth={2.5} />
    </div>
  )
}

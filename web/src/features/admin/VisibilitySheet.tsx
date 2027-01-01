import {
  api,
  Button,
  CheckList,
  errorText,
  quote,
  Section,
  seg,
  Sheet,
  SheetFooter,
  shownName,
  spring,
  SwitchRow,
  toast,
  useAdminAccounts,
  useLang,
  useStepUp,
  useRefresh,
} from '@devxpro/mcp-gatekeeper-ui'
import { AnimatePresence, motion } from 'motion/react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { qk } from '@/lib/queries'
import { adminName } from '@/lib/tabs'
import type { AdminModule } from '@/lib/types'

// Which families may switch a module on (docs/SECURITY.md §4: PUT /api/admin/modules/{id}/visibility, step-up). Each
// family's owner still decides whether to switch it on.

export function VisibilitySheet({ open, module: m, onClose }: { open: boolean; module: AdminModule; onClose: () => void }) {
  const { t } = useTranslation()
  return (
    <Sheet open={open} onClose={onClose} title={t('module.visibility')}>
      <VisibilityForm module={m} onDone={onClose} />
    </Sheet>
  )
}

function VisibilityForm({ module: m, onDone }: { module: AdminModule; onDone: () => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const refresh = useRefresh()
  const { withStepUp } = useStepUp()
  const accounts = useAdminAccounts()
  const [all, setAll] = useState(m.visibility.all)
  const [chosen, setChosen] = useState<string[]>(m.visibility.accounts ?? [])
  const [busy, setBusy] = useState(false)

  const save = async () => {
    setBusy(true)
    try {
      const visibility = { all, accounts: all ? [] : chosen }
      const done = await withStepUp(async () => {
        await api.put(`/admin/modules/${seg(m.id)}/visibility`, visibility)
        return true
      }, t('stepup.action.visibility', { module: quote(adminName(m, lang), lang) }))
      if (!done) return
      onDone()
      await refresh(qk.adminModules)
      toast(t('common.saved'))
    } catch (err) {
      toast(errorText(err, t), 'warning')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div>
      <Section footer={t('module.visibility.footer')}>
        <SwitchRow title={t('module.visibility.all')} checked={all} onChange={setAll} />
      </Section>
      <AnimatePresence initial={false}>
        {!all && (
          <motion.div initial={{ height: 0, opacity: 0 }} animate={{ height: 'auto', opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={spring.smooth} className="overflow-hidden">
            <Section header={t('module.visibility.families')} className="mt-6">
              {accounts.data && (
                <CheckList<string>
                  multiple
                  label={t('module.visibility.families')}
                  options={accounts.data.map((a) => ({ value: a.id, label: shownName(a.name, t) }))}
                  selected={chosen}
                  onToggle={(id) => setChosen((c) => (c.includes(id) ? c.filter((x) => x !== id) : [...c, id]))}
                />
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

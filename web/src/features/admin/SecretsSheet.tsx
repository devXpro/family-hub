import { api, Button, errorText, quote, seg, Sheet, SheetFooter, TextField, toast, useLang, useStepUp } from '@devxpro/mcp-gatekeeper-ui'
import { Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { adminName } from '@/lib/tabs'
import type { AdminModule } from '@/lib/types'

// A module's secrets (docs/SECURITY.md §4: PUT /api/admin/modules/{id}/secrets, step-up). The names are the ones the
// deployed version's manifest declares, as GET /api/admin/modules lists them (no plan of the commit: a module
// deployed from a folder by an earlier version cannot be planned there); when it declares none, the superadmin types them.
// Values are write-only: the hub never shows them back, and an empty field changes nothing.

const NAME = /^[A-Z][A-Z0-9_]{0,63}$/

export function SecretsSheet({ open, module: m, onClose }: { open: boolean; module: AdminModule; onClose: () => void }) {
  const { t } = useTranslation()
  return (
    <Sheet open={open} onClose={onClose} title={t('secrets.title')}>
      <SecretsForm module={m} onDone={onClose} />
    </Sheet>
  )
}

function SecretsForm({ module: m, onDone }: { module: AdminModule; onDone: () => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const { withStepUp } = useStepUp()
  const declared = m.secrets ?? []
  const [values, setValues] = useState<Record<string, string>>({})
  const [extra, setExtra] = useState<{ name: string; value: string }[]>([])
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const free = declared.length === 0
  const rows = free && extra.length === 0 ? [{ name: '', value: '' }] : extra

  const save = async () => {
    const all: Record<string, string> = {}
    for (const [k, v] of Object.entries(values)) if (v !== '') all[k] = v
    for (const r of rows) {
      if (!r.name && !r.value) continue
      if (!NAME.test(r.name) || r.name === 'HUB_KEK' || r.name === 'HUB_DB_URL') return setError(t('secrets.name.invalid'))
      if (r.value !== '') all[r.name] = r.value
    }
    if (Object.keys(all).length === 0) return onDone()
    setBusy(true)
    setError(undefined)
    try {
      const done = await withStepUp(async () => {
        await api.put(`/admin/modules/${seg(m.id)}/secrets`, { values: all })
        return true
      }, t('stepup.action.secrets', { module: quote(adminName(m, lang), lang) }))
      if (!done) return
      toast(t('secrets.saved'))
      onDone()
    } catch (err) {
      setError(errorText(err, t))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form
      id="secrets-form"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void save()
      }}
    >
      <p className="mb-5 px-1 type-subheadline text-label-2">{t('secrets.text', { module: quote(adminName(m, lang), lang) })}</p>
      <div className="flex flex-col gap-5">
        {declared.map((n) => (
          <TextField
            key={n}
            label={n}
            secret
            mono
            placeholder={t('secrets.keep')}
            value={values[n] ?? ''}
            onChange={(e) => setValues((v) => ({ ...v, [n]: e.target.value }))}
            autoComplete="new-password"
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
          />
        ))}
        {free && (
          <>
            <p className="px-1 type-footnote text-label-2">{t('secrets.none')}</p>
            {rows.map((r, i) => (
              <div key={i} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <TextField
                  label={t('secrets.name')}
                  mono
                  value={r.name}
                  placeholder="API_TOKEN"
                  onChange={(e) => setExtra(rows.map((x, j) => (j === i ? { ...x, name: e.target.value.toUpperCase() } : x)))}
                  autoCapitalize="characters"
                  autoCorrect="off"
                  spellCheck={false}
                />
                <TextField
                  label={t('secrets.value')}
                  secret
                  mono
                  value={r.value}
                  onChange={(e) => setExtra(rows.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)))}
                  autoComplete="new-password"
                  autoCapitalize="none"
                  autoCorrect="off"
                  spellCheck={false}
                />
              </div>
            ))}
            <Button variant="plain" size="sm" className="self-start" icon={<Plus aria-hidden className="size-4" />} onClick={() => setExtra([...rows, { name: '', value: '' }])}>
              {t('secrets.add')}
            </Button>
          </>
        )}
      </div>
      {error && (
        <p role="alert" className="mt-4 px-1 type-footnote text-danger-text">
          {error}
        </p>
      )}
      <SheetFooter>
        <Button type="submit" form="secrets-form" variant="filled" size="lg" loading={busy}>
          {t('common.save')}
        </Button>
      </SheetFooter>
    </form>
  )
}

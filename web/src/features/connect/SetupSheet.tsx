import {
  api,
  Badge,
  Button,
  ErrorState,
  errorText,
  label,
  quote,
  seg,
  Sheet,
  SheetFooter,
  Skeleton,
  TextField,
  toast,
  useLang,
  useStepUp,
  useSticky,
} from '@devxpro/mcp-gatekeeper-ui'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CircleAlert } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { qk, useSetup } from '@/lib/queries'
import type { AccountModule, FHAccount, SetupState } from '@/lib/types'

// The owner's setup form of one service (docs/SECURITY.md §4 "Setup"; DESIGN.md §8.4): the module's own fields, e.g.
// the school portal's login and password. Values are never sent back by the hub, so every field starts empty; a set
// field says so in its placeholder, and an empty field is left as it is.

export function SetupSheet({ module: m, open, onClose }: { module: AccountModule; open: boolean; onClose: () => void }) {
  const { t } = useTranslation()
  const shown = useSticky(open ? m : undefined)
  return (
    <Sheet open={open} onClose={onClose} title={t('setup.title', { module: shown?.name ?? '' })}>
      {shown && <SetupForm key={shown.id} module={shown} onDone={onClose} />}
    </Sheet>
  )
}

function SetupForm({ module: m, onDone }: { module: AccountModule; onDone: () => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const setup = useSetup(m.id)
  const [values, setValues] = useState<Record<string, string>>({})
  const [missing, setMissing] = useState<string[]>([])

  const save = useMutation({
    // A setup write needs a fresh passkey (step-up); withStepUp asks for it only when the hub does.
    mutationFn: (v: Record<string, string>) =>
      withStepUp(() => api.put<SetupState>(`/account/modules/${seg(m.id)}/setup`, { values: v }), t('stepup.action.setup', { module: quote(m.name, lang) })),
    onSuccess: (state, sent) => {
      if (!state) return // the confirmation was cancelled: the form keeps what was typed
      qc.setQueryData(qk.setup(m.id), state)
      qc.setQueryData<FHAccount>(qk.account, (a) => a && { ...a, modules: (a.modules ?? []).map((x) => (x.id === m.id ? { ...x, configured: state.configured } : x)) })
      void qc.invalidateQueries({ queryKey: qk.account })
      // Forget what was sent (values are never shown back); keep anything typed while the module was checking.
      setValues((cur) => Object.fromEntries(Object.entries(cur).filter(([k, v]) => sent[k] !== v)))
      if (state.configured && !state.error) {
        toast(t('setup.saved'))
        onDone()
      }
    },
    onError: (err) => toast(errorText(err, t), 'warning'),
  })

  if (setup.error) return <ErrorState compact text={errorText(setup.error, t)} onRetry={() => void setup.refetch()} />
  if (!setup.data) {
    return (
      <div aria-busy="true" className="flex flex-col gap-5 pt-1">
        <Skeleton className="h-11 w-full rounded-md" />
        <Skeleton className="h-11 w-full rounded-md" />
      </div>
    )
  }
  const fields = setup.data.fields ?? []
  const submit = () => {
    const need = fields.filter((f) => f.required && !f.set && !values[f.key]?.trim()).map((f) => f.key)
    setMissing(need)
    if (need.length > 0) return
    const v = Object.fromEntries(Object.entries(values).filter(([, x]) => x.trim() !== ''))
    if (Object.keys(v).length === 0) return onDone()
    save.mutate(v)
  }
  return (
    <form
      id="setup-form"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        submit()
      }}
    >
      <p className="mb-5 px-1 type-subheadline text-label-2">{t('setup.text')}</p>
      {setup.data.error && (
        <div role="alert" className="mb-5 flex gap-3 rounded-lg bg-fill p-3.5">
          <CircleAlert aria-hidden className="mt-0.5 size-5 shrink-0 text-warning" />
          <p className="type-subheadline">{t(`setup.error.${setup.data.error}`, { defaultValue: t('setup.error.generic') })}</p>
        </div>
      )}
      <div className="flex flex-col gap-5">
        {fields.map((f, i) => (
          <TextField
            key={f.key}
            label={label(f.label, lang) || f.key}
            badge={!f.required ? <Badge>{t('common.optional')}</Badge> : undefined}
            secret={f.type === 'secret'}
            value={values[f.key] ?? ''}
            onChange={(e) => setValues((v) => ({ ...v, [f.key]: e.target.value }))}
            placeholder={f.set ? t('setup.placeholder.set') : undefined}
            error={missing.includes(f.key) ? t('form.required') : undefined}
            autoComplete={f.type === 'secret' ? 'new-password' : 'off'}
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            autoFocusOnOpen={i === 0}
          />
        ))}
      </div>
      <p className="mt-5 px-1 type-footnote text-label-2">{t('setup.footer')}</p>
      <SheetFooter>
        <Button type="submit" form="setup-form" variant="filled" size="lg" loading={save.isPending}>
          {t('common.save')}
        </Button>
      </SheetFooter>
    </form>
  )
}

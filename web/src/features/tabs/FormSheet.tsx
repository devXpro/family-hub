import {
  api,
  ErrorState,
  errorText,
  isApiError,
  label,
  toast,
  useLang,
  useMe,
  useSkeleton,
  useSticky,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { CircleAlert, Info } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { DeviceOnly, UpdateNeeded } from '@/components/ui/field-input'
import { ModalSheet, SheetSubmit } from '@/components/ui/modal-sheet'
import { FormSkeleton } from '@/components/ui/skeletons'
import { ChoiceField, EmojiField, FormCard, HeaderRow, PeopleField, TextareaField, TextRow } from '@/components/ui/form-fields'
import { emojiTitleHeader, fieldOptions, formsPath, formVerdict, toLocalInput, toRfc3339, type FormDef, type FormField, type FormOpener, type FormRequest, type FormResult } from '@/lib/forms'
import { formQuery, useForm } from '@/lib/queries'
import { samePerson, type EarlyForm } from '@/lib/screen'
import { MAX_SEALED_BYTES, sealedBytes, sealForm, SealError } from '@/lib/sealed'

// A module's form in a sheet (docs/CONTRACT.md "Forms", DESIGN.md §8.9): the fields of the manifest's form with the
// module's prefill, drawn with the setup form's own input. A sealed value is encrypted here to the module's key, under
// the form's label, and its plaintext leaves the form as soon as it is sent. A field this app does not know is not drawn,
// and then nothing is sent.

/** The form on screen: the module's id, the form to read and the action that opened it. */
export interface OpenForm {
  module: string
  form: string
  /** the action's own title, until the form's arrives */
  title: string
  opener: FormOpener
  /** what was read before the sheet opened (lib/screen.ts openForm): the form, or its read on the way */
  early?: EarlyForm
}

export interface FormSheetProps {
  /** the open form; undefined closes the sheet */
  open: OpenForm | undefined
  onClose: () => void
  /** the module took the form: its answer (the new document, a toast) */
  onDone: (res: FormResult | undefined) => void
  /** the module or its tab is gone, or switched off: the page reads its tab again */
  onGone: () => void
}

export function FormSheet({ open, onClose, onDone, onGone }: FormSheetProps) {
  const lang = useLang()
  const shown = useSticky(open)
  const form = useForm(shown?.module ?? '', shown?.form, shown?.opener, lang, shown?.early)
  // The page held the form's read up to 300 ms before the sheet opened: a placeholder now shows at once, and for 300 ms
  // at least. The form's own title comes with its fields, in the same commit.
  const showSkeleton = useSkeleton(!!open && form.isPending, 0)
  // The form's own title comes with its fields, in one commit: while the card of bars stands in (a form that came after
  // the 300 ms hold), the bar has the action's title.
  const title = (!showSkeleton && form.data && label(form.data.title, lang)) || shown?.title || ''
  return (
    <ModalSheet open={!!open} onClose={onClose} title={title}>
      {shown && <FormBody key={`${shown.module}/${shown.form}`} open={shown} query={form} skeleton={showSkeleton} onClose={onClose} onDone={onDone} onGone={onGone} />}
    </ModalSheet>
  )
}

/** What a module's refusal or the hub's error says, and where: at a field when the module names one. */
interface Problem {
  field?: string
  text: string
}

function FormBody({
  open,
  query,
  skeleton: showSkeleton,
  onClose,
  onDone,
  onGone,
}: {
  open: OpenForm
  query: ReturnType<typeof useForm>
  skeleton: boolean
  onClose: () => void
  onDone: FormSheetProps['onDone']
  onGone: () => void
}) {
  const { t } = useTranslation()
  // The module will not open the form now (422 form_refused, also on GET): its own sentence, and no form.
  if (isApiError(query.error, 'form_refused')) return <ErrorState compact text={query.error.message} onRetry={() => void query.refetch()} />
  if (query.error) return <ErrorState compact text={errorText(query.error, t)} onRetry={() => void query.refetch()} />
  if (!query.data || showSkeleton) {
    if (!showSkeleton) return null
    // The card of field-shaped bars, and the ✓ already in the bar, off until the fields are there.
    return (
      <>
        <FormSkeleton />
        <SheetSubmit form="module-form" label={t('common.save')} disabled />
      </>
    )
  }
  // A new key (after key_expired) replaces the data but not the form: what was typed stays.
  return <FormFields open={open} form={query.data} onClose={onClose} onDone={onDone} onGone={onGone} />
}

function FormFields({ open, form, onClose, onDone, onGone }: { open: OpenForm; form: FormDef; onClose: () => void; onDone: FormSheetProps['onDone']; onGone: () => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const me = useMe().data
  const fields = form.fields ?? []
  // Typed values; a datetime prefill is shown in the person's own time zone.
  const [values, setValues] = useState<Record<string, string>>(() =>
    Object.fromEntries(fields.map((f) => [f.key, f.type === 'datetime' ? toLocalInput(f.value) : (f.value ?? '')])),
  )
  const [pending, setPending] = useState(false)
  const [problem, setProblem] = useState<Problem>()
  const [tooLong, setTooLong] = useState<string[]>([])
  const formRef = useRef<HTMLFormElement>(null)
  const nameOf = (f: FormField) => label(f.label, lang) || f.key

  // Not for the web: a field of a newer contract, or one sealed to the person's iPhone. Nothing is drawn or sent.
  const verdict = formVerdict(fields)
  if (verdict === 'update') return <UpdateNeeded />
  if (verdict === 'device') return <DeviceOnly />

  const header = emojiTitleHeader(fields)
  const ready = fields.every((f) => !f.required || values[f.key]?.trim())

  /** focusField moves the keyboard to a field (by its key) once its error is on screen; the error itself is announced (role="alert"). */
  const focusField = (key: string | undefined) => {
    if (!key) return
    requestAnimationFrame(() => {
      const row = Array.from(formRef.current?.querySelectorAll<HTMLElement>('[data-field]') ?? []).find((el) => el.dataset.field === key)
      const target = row?.querySelector<HTMLElement>('input, textarea, select, button')
      target?.focus()
      row?.scrollIntoView?.({ block: 'center' })
    })
  }

  /** values is what is sent: the typed ones, a datetime as RFC 3339, a sealed one sealed to `key` (never plaintext). */
  const prepare = async (typed: Record<string, string>, key: FormDef['key']) => {
    const out: Record<string, string> = {}
    for (const f of fields) {
      const v = typed[f.key] ?? ''
      if (f.type === 'datetime') out[f.key] = v ? (toRfc3339(v) ?? v) : ''
      else if (f.type === 'sealed' && v) {
        if (!me) throw new SealError('key')
        out[f.key] = await sealForm(key, v, { module: open.module, account: me.account.id, person: me.person.id, form: open.form, field: f.key })
      } else out[f.key] = v
    }
    return out
  }

  const post = (sent: Record<string, string>) =>
    // `page=1`: a form about a row brings the row's page back with the list (a hub without it ignores the parameter).
    api.post<FormResult | undefined>(formsPath(open.module, open.form), { values: sent, ...open.opener } satisfies FormRequest, { query: { lang, ...(open.opener.row && { page: 1 }) } })

  const submit = async () => {
    const long = fields.filter((f) => f.type === 'sealed' && sealedBytes(values[f.key] ?? '') > MAX_SEALED_BYTES).map((f) => f.key)
    setTooLong(long)
    if (long.length > 0) return focusField(long[0])
    setProblem(undefined)
    setPending(true)
    const still = samePerson(qc)
    // A sealed value's plaintext leaves the form here, whatever happens next. It lives on in this call only, so that a
    // key the module has replaced meanwhile (key_expired) is answered once with a fresh key, without typing it again.
    const typed = values
    setValues((cur) => Object.fromEntries(Object.entries(cur).map(([k, v]) => [k, fields.find((f) => f.key === k)?.type === 'sealed' ? '' : v])))
    try {
      let key = form.key
      for (let attempt = 0; ; attempt++) {
        try {
          const res = await post(await prepare(typed, key))
          return still() ? onDone(res) : undefined
        } catch (err) {
          const expired = isApiError(err, 'form_refused') && err.details.code === 'key_expired'
          if (!expired || attempt > 0) throw err
          // The module's key changed: read the form again for the new one (it keeps the open sheet's data fresh too).
          key = (await qc.fetchQuery({ ...formQuery(open.module, open.form, open.opener, lang), staleTime: 0 })).key
        }
      }
    } catch (err) {
      // Signed out meanwhile: the answer is not the next person's to see.
      if (!still()) return
      if (err instanceof SealError) {
        // No key, or one a browser must not encrypt to: nothing was sent. A fresh form may bring a good one.
        setProblem({ text: t('setup.sealed.bad_key') })
        void qc.invalidateQueries({ queryKey: formQuery(open.module, open.form, open.opener, lang).queryKey })
      } else if (isApiError(err, 'form_refused')) {
        // The module's own sentence, at the field it names (if it is one of this form's), else above the fields.
        const field = typeof err.details.field === 'string' && fields.some((f) => f.key === err.details.field) ? err.details.field : undefined
        setProblem({ field, text: err.message })
        focusField(field)
      } else {
        toast(errorText(err, t), 'warning')
        // The module may be gone, or switched off, meanwhile.
        if (isApiError(err) && (err.status === 403 || err.status === 404)) {
          onGone()
          onClose()
        }
      }
    } finally {
      setPending(false)
    }
  }

  const description = form.description && label(form.description, lang)
  return (
    <form
      ref={formRef}
      id="module-form"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      {description && <p className="mb-3 px-5 type-subheadline text-label-2">{description}</p>}
      {form.notice && (
        <div className="mb-5 flex gap-3 rounded-lg bg-fill p-3.5">
          <Info aria-hidden className="mt-0.5 size-5 shrink-0 text-label-2" />
          <p className="type-subheadline">{form.notice}</p>
        </div>
      )}
      {problem && !problem.field && (
        <div role="alert" className="mb-5 flex gap-3 rounded-lg bg-fill p-3.5">
          <CircleAlert aria-hidden className="mt-0.5 size-5 shrink-0 text-warning" />
          <p className="type-subheadline">{problem.text}</p>
        </div>
      )}
      <FormCard>
        {fields.map((f, i) => {
          // An emoji field followed by a text field: the tile and the title side by side in the card's first row.
          if (header && i === 0) return null
          const common = {
            label: nameOf(f),
            help: f.help ? label(f.help, lang) || undefined : undefined,
            error: problem?.field === f.key ? problem.text : tooLong.includes(f.key) ? t('setup.sealed.long') : undefined,
          }
          const set = (value: string) => setValues((v) => ({ ...v, [f.key]: value }))
          const value = values[f.key] ?? ''
          const first = i === (header ? 1 : 0)
          if (f.type === 'textarea') return <TextareaField key={f.key} fieldKey={f.key} required={f.required} {...common} value={value} onChange={set} autoFocusOnOpen={first} />
          if (f.type === 'emoji') return <EmojiField key={f.key} fieldKey={f.key} {...common} value={value} onChange={set} autoFocusOnOpen={first} />
          if (f.type === 'choice') return <ChoiceField key={f.key} fieldKey={f.key} {...common} value={value} onChange={set} options={fieldOptions(f)} />
          if (f.type === 'people') return <PeopleField key={f.key} fieldKey={f.key} {...common} value={value} onChange={set} options={fieldOptions(f)} />
          const input = (
            <TextRow
              key={f.key}
              field={f}
              {...common}
              inline={header && i === 1}
              placeholder={header && i === 1 ? common.label : undefined}
              hint={f.type === 'sealed' ? t('setup.sealed.hint') : undefined}
              value={value}
              onChange={set}
              autoFocusOnOpen={first}
              className={header && i === 1 ? 'h-[28px]! text-[19px]! font-semibold' : undefined}
            />
          )
          if (!header || i !== 1) return input
          const emoji = fields[0]
          return (
            <HeaderRow key={f.key}>
              <EmojiField fieldKey={emoji.key} label={nameOf(emoji)} hideLabel value={values[emoji.key] ?? ''} onChange={(v) => setValues((cur) => ({ ...cur, [emoji.key]: v }))} />
              <div className="min-w-0 flex-1">{input}</div>
            </HeaderRow>
          )
        })}
      </FormCard>
      <SheetSubmit form="module-form" label={(form.submit && label(form.submit, lang)) || t('common.save')} loading={pending} disabled={!ready} />
    </form>
  )
}

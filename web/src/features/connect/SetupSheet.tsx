import {
  ActionSheet,
  api,
  Badge,
  Button,
  CardDivider,
  ErrorState,
  errorText,
  inlineSign,
  label,
  quote,
  Row,
  Section,
  seg,
  Sheet,
  SheetFooter,
  Skeleton,
  spring,
  toast,
  useLang,
  useMe,
  useStepUp,
  useSticky,
} from '@devxpro/mcp-gatekeeper-ui'
import { useMutation, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { CircleAlert, CircleCheck } from 'lucide-react'
import { motion } from 'motion/react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CodeField } from '@/components/ui/code-field'
import { FieldInput, UpdateNeeded } from '@/components/ui/field-input'
import { setupFieldKnown } from '@/lib/forms'
import { qk, useSetup } from '@/lib/queries'
import { MAX_SEALED_BYTES, seal, SealError, sealedBytes } from '@/lib/sealed'
import { clearKeys, codeOf, isCode, isPersonal, SETUP_WAIT_FAILS, setupErrorText, stepFields, stepOf, turnedAway, waiting, waitMs, type StepAt } from '@/lib/setup'
import type { AccountModule, FHAccount, SetupField, SetupState } from '@/lib/types'

// The setup form of one service (docs/SECURITY.md §4 "Setup"; DESIGN.md §8.4): the module's own fields, e.g. the
// school portal's login and password; the owner's for the family, or with a personal setup (setup_scope "person")
// each person's own. Values are never sent back by the hub, so every field starts empty; a set field says so in its
// placeholder, and an empty field is left as it is. A module may split the form into steps: it names the step to
// show, and only that step's fields are sent; once done it shows no form, only the reset, and halfway through it can
// start over. A sealed field is encrypted here to the module's key; its plaintext leaves the form as soon as it is sent.
// A code field is the module's short code, shown read-only with «Copy» and never sent; a step of only code fields waits
// for something outside the hub (the code typed on another device): while the sheet is open it reads the setup again
// every few seconds and offers "Check" (one more read, a GET); a read that finds it done shows the done line in place,
// whichever read it was. After SETUP_WAIT_FAILS failed reads in a row it stops and says so, with "Try again".

export function SetupSheet({ module: m, open, onClose }: { module: AccountModule; open: boolean; onClose: () => void }) {
  const { t } = useTranslation()
  const shown = useSticky(open ? m : undefined)
  return (
    <Sheet open={open} onClose={onClose} title={t('setup.title', { module: shown ? (shown.title ?? shown.name) : '' })}>
      {shown && <SetupForm key={shown.id} module={shown} open={open} onDone={onClose} />}
    </Sheet>
  )
}

/** SetupTarget is what a setup write needs of its module: also a bare card of /connect, which is no AccountModule. */
type SetupTarget = Pick<AccountModule, 'id' | 'name' | 'title' | 'setup_scope'>

const setupPath = (m: SetupTarget) => `/account/modules/${seg(m.id)}/setup`

/** saved keeps the caches in step with a setup answer; a personal setup is the viewer's own, not the family's. */
function saved(qc: QueryClient, m: SetupTarget, state: SetupState) {
  qc.setQueryData(qk.setup(m.id), state)
  if (!isPersonal(m)) {
    qc.setQueryData<FHAccount>(qk.account, (a) => a && { ...a, modules: (a.modules ?? []).map((x) => (x.id === m.id ? { ...x, configured: state.configured } : x)) })
  }
  void qc.invalidateQueries({ queryKey: qk.account })
}

function SetupForm({ module: m, open, onDone }: { module: AccountModule; open: boolean; onDone: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  // Reads that failed in a row (a 429 aside, which only waits), counted once per read; a good read starts again at 0.
  const [reads, setReads] = useState({ failures: 0, error: 0, data: 0 })
  const failures = reads.failures
  // A waiting step is read again while the sheet is open and the page in view; any other step, or a done setup, is not.
  const setup = useSetup(m.id, true, (s, err) => open && waitMs(m, s, err, failures))
  if (setup.dataUpdatedAt !== reads.data) setReads({ failures: 0, error: setup.errorUpdatedAt, data: setup.dataUpdatedAt })
  else if (setup.errorUpdatedAt !== reads.error) setReads({ ...reads, error: setup.errorUpdatedAt, failures: failures + (turnedAway(setup.error) ? 0 : 1) })
  const at = setup.data && stepOf(m, setup.data)
  // A read that finds a waiting step done keeps the account in step, as a save does; the sheet shows the done line.
  const wasWaiting = useRef(false)
  useEffect(() => {
    const s = setup.data
    if (!s) return
    const before = wasWaiting.current
    wasWaiting.current = waiting(m, s)
    if (before && s.configured && !s.error) saved(qc, m, s)
  }, [setup.data, m, qc])
  // A step the module moves to slides in from its side (1 forward, -1 back) and takes the focus; the first one shown
  // does neither.
  const [shownIndex, setShownIndex] = useState(at?.index)
  const [slide, setSlide] = useState(0)
  if (at?.index !== shownIndex) {
    setShownIndex(at?.index)
    if (shownIndex !== undefined && at) setSlide(at.index > shownIndex ? 1 : -1)
  }

  // A read of a waiting step that fails keeps the step on screen: the next one may well answer.
  if (setup.error && !(setup.data && waiting(m, setup.data))) return <ErrorState compact text={errorText(setup.error, t)} onRetry={() => void setup.refetch()} />
  if (!setup.data) {
    return (
      <div aria-busy="true" className="flex flex-col gap-5 pt-1">
        <Skeleton className="h-11 w-full rounded-md" />
        <Skeleton className="h-11 w-full rounded-md" />
      </div>
    )
  }
  const state = setup.data
  const fields = state.fields ?? []
  // A finished stepped setup has no form: to change anything, the person resets it and goes through the steps again.
  if (at && state.configured && !state.error) {
    return (
      <>
        <div className="flex gap-3 rounded-lg bg-fill p-3.5">
          <CircleCheck aria-hidden className="mt-0.5 size-5 shrink-0 text-success" />
          <p className="type-subheadline">{t(isPersonal(m) ? 'setup.done.person' : 'setup.done')}</p>
        </div>
        <Reset module={m} fields={fields} onDone={onDone} />
      </>
    )
  }
  return (
    <>
      <StepForm
        key={at?.step.id ?? ''}
        module={m}
        state={state}
        at={at}
        slide={slide}
        stalled={failures >= SETUP_WAIT_FAILS && waiting(m, state) ? setup.error : null}
        onDone={onDone}
      />
      {state.configured ? <Reset module={m} fields={fields} onDone={onDone} /> : at && at.index > 0 && <StartOver module={m} fields={fields} />}
    </>
  )
}

/** own is a typed value of the form: its own entry only, never one an object inherits (a field keyed `constructor`). */
const own = (values: Record<string, string>, key: string) => (Object.hasOwn(values, key) ? values[key] : undefined)

/**
 * StepForm is the form of one step (or of the whole setup, without steps); a new step is a new form. `stalled` is the
 * last error once a waiting step stopped reading by itself.
 */
function StepForm({
  module: m,
  state,
  at,
  slide,
  stalled,
  onDone,
}: {
  module: AccountModule
  state: SetupState
  at?: StepAt
  slide: number
  stalled: Error | null
  onDone: () => void
}) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const me = useMe().data
  const { withStepUp } = useStepUp()
  const [values, setValues] = useState<Record<string, string>>({})
  const [missing, setMissing] = useState<string[]>([])
  const [tooLong, setTooLong] = useState<string[]>([])
  // What the form itself has to say: the module's key changed under a sealed value, or it cannot be encrypted to.
  const [notice, setNotice] = useState<'key_expired' | 'bad_key'>()
  const fields = stepFields(m, state)
  // A step of only code fields has nothing to type: its button is "Check", one more read of the setup (a GET). Its answer
  // lands where the sheet's own reads do, so a finished setup shows the same done line either way.
  const wait = waiting(m, state)
  const nameOf = (f: SetupField) => label(f.label, lang) || f.key

  const save = useMutation({
    // A setup write needs a fresh passkey (step-up); withStepUp asks for it only when the hub does.
    mutationFn: (v: Record<string, string>) => withStepUp(() => api.put<SetupState>(setupPath(m), { values: v }), t('stepup.action.setup', { module: quote(m.title ?? m.name, lang) })),
    onSuccess: (next, sent) => {
      if (!next) return // the confirmation was cancelled: the form keeps what was typed (sealed values are gone already)
      saved(qc, m, next)
      // Forget what was sent (values are never shown back); keep anything typed while the module was checking.
      setValues((cur) => Object.fromEntries(Object.entries(cur).filter(([k, v]) => sent[k] !== v)))
      if (next.error === 'key_expired') {
        // The module's key changed meanwhile: fetch the new one and ask for the sealed values again.
        setNotice('key_expired')
        void qc.invalidateQueries({ queryKey: qk.setup(m.id) })
      } else if (next.configured && !next.error) {
        toast(t('setup.saved'))
        onDone()
      }
    },
    onError: (err) => toast(errorText(err, t), 'warning'),
  })
  const check = useMutation({
    mutationFn: () => qc.refetchQueries({ queryKey: qk.setup(m.id), exact: true }, { throwOnError: true }),
    // Turned away (429 rate_limited) is no error: the step goes on waiting, and its reads go on.
    onError: (err) => (turnedAway(err) ? undefined : toast(errorText(err, t), 'warning')),
  })

  const submit = async () => {
    const need = fields.filter((f) => f.required && !f.set && !own(values, f.key)?.trim()).map((f) => f.key)
    const long = fields.filter((f) => f.type === 'sealed' && sealedBytes(own(values, f.key) ?? '') > MAX_SEALED_BYTES).map((f) => f.key)
    setMissing(need)
    setTooLong(long)
    if (need.length > 0 || long.length > 0) return
    // Only this step's fields are sent, and of them only the filled ones; a code field never.
    const v = Object.fromEntries(fields.filter((f) => !isCode(f) && own(values, f.key)?.trim()).map((f) => [f.key, values[f.key]]))
    if (wait) return check.mutate()
    if (Object.keys(v).length === 0) return onDone()
    setNotice(undefined)
    const sealed = fields.filter((f) => f.type === 'sealed' && f.key in v).map((f) => f.key)
    if (sealed.length > 0) {
      // A sealed value's plaintext leaves the form here, whatever happens next; only its ciphertext goes out.
      setValues((cur) => Object.fromEntries(Object.entries(cur).filter(([k]) => !sealed.includes(k))))
      try {
        if (!me) throw new SealError('key')
        for (const k of sealed) v[k] = await seal(state.key, v[k], { module: m.id, account: me.account.id, person: me.person.id, field: k })
      } catch {
        // No key, or one a browser must not encrypt to: nothing is sent. A fresh state may bring a good one.
        setNotice('bad_key')
        void qc.invalidateQueries({ queryKey: qk.setup(m.id) })
        return
      }
    }
    save.mutate(v)
  }

  // The setup state brings the manifest's texts of its step and error too: the freshest copy, read first.
  const code = notice === 'key_expired' ? notice : notice ? undefined : state.error
  const sealedNames = fields
    .filter((f) => f.type === 'sealed')
    .map((f) => quote(nameOf(f), lang))
    .join(', ')
  const problem =
    notice === 'bad_key'
      ? t('setup.sealed.bad_key')
      : code && setupErrorText(m, code, lang, t, { fields: sealedNames }, code === state.error ? state.error_text : undefined)
  const note = at && label(state.note ?? at.step.note ?? undefined, lang)
  const last = !at || at.index === at.total - 1
  // A field of a newer contract (a type or a seal this app does not know; a datetime is for forms only) is not drawn and nothing is sent.
  if (!fields.every(setupFieldKnown)) return <UpdateNeeded />
  return (
    <form
      id="setup-form"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      {!wait && <p className="mb-5 px-1 type-subheadline text-label-2">{t('setup.text')}</p>}
      <motion.div initial={slide ? { opacity: 0, x: 24 * slide * inlineSign() } : false} animate={{ opacity: 1, x: 0 }} transition={spring.smooth}>
        {at && (
          <div className="mb-5 px-1">
            <p className="type-footnote font-semibold text-label-2">{t('setup.step', { n: at.index + 1, total: at.total })}</p>
            {note && <p className="mt-1 type-subheadline">{note}</p>}
          </div>
        )}
        {problem && (
          <div role="alert" className="mb-5 flex gap-3 rounded-lg bg-fill p-3.5">
            <CircleAlert aria-hidden className="mt-0.5 size-5 shrink-0 text-warning" />
            <p className="type-subheadline">{problem}</p>
          </div>
        )}
        {stalled && (
          <div role="alert" className="mb-5 flex gap-3 rounded-lg bg-fill p-3.5">
            <CircleAlert aria-hidden className="mt-0.5 size-5 shrink-0 text-warning" />
            <div className="flex min-w-0 flex-1 flex-col items-start gap-3">
              <p className="type-subheadline">
                {t('setup.wait.stalled')} {errorText(stalled, t)}
              </p>
              <Button variant="tinted" size="md" className="min-h-11" loading={check.isPending} onClick={() => check.mutate()}>
                {t('common.retry')}
              </Button>
            </div>
          </div>
        )}
        <div className="flex flex-col gap-5">
          {fields.map((f, i) => {
            if (isCode(f)) {
              return (
                <CodeField
                  key={f.key}
                  label={nameOf(f)}
                  value={codeOf(state, f.key)}
                  hint={f.help ? label(f.help, lang) : undefined}
                  autoFocus={slide !== 0 && i === 0}
                />
              )
            }
            const sealed = f.type === 'sealed'
            return (
              <FieldInput
                key={f.key}
                field={f}
                label={nameOf(f)}
                badge={!f.required ? <Badge>{t('common.optional')}</Badge> : undefined}
                value={own(values, f.key) ?? ''}
                onChange={(value) => setValues((v) => ({ ...v, [f.key]: value }))}
                placeholder={f.set ? t('setup.placeholder.set') : undefined}
                error={missing.includes(f.key) ? t('form.required') : tooLong.includes(f.key) ? t('setup.sealed.long') : undefined}
                hint={
                  f.help || sealed ? (
                    <>
                      {f.help ? label(f.help, lang) : null}
                      {f.help && sealed ? <br /> : null}
                      {sealed ? t('setup.sealed.hint') : null}
                    </>
                  ) : undefined
                }
                autoFocusOnOpen={i === 0}
                autoFocus={slide !== 0 && i === 0}
              />
            )
          })}
        </div>
      </motion.div>
      <p className="mt-5 px-1 type-footnote text-label-2">{t(wait ? 'setup.footer.wait' : last ? 'setup.footer' : 'setup.footer.next')}</p>
      <SheetFooter>
        <Button type="submit" form="setup-form" variant="filled" size="lg" loading={save.isPending || check.isPending}>
          {t(wait ? 'setup.check' : last ? 'common.save' : 'common.next')}
        </Button>
      </SheetFooter>
    </form>
  )
}

/**
 * useClear sends every setup field empty (a PUT of "" for each key, with step-up as for every setup write), but a code
 * field, whose key a PUT never carries. Without the fields at hand (a card's "Sign out") it reads them from the setup
 * first: the hub takes a sign-out of a switched-off service only with every such key "".
 */
function useClear(m: SetupTarget, fields: SetupField[] | undefined, action: string, onCleared: () => void) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  return useMutation({
    mutationFn: async () => {
      const keys = clearKeys(fields ?? (await api.get<SetupState>(setupPath(m))).fields ?? [])
      return withStepUp(() => api.put<SetupState>(setupPath(m), { values: Object.fromEntries(keys.map((k) => [k, ''])) }), action)
    },
    onSuccess: (next) => {
      if (!next) return // the confirmation was cancelled
      saved(qc, m, next)
      onCleared()
    },
    onError: (err) => toast(errorText(err, t), 'warning'),
  })
}

/**
 * Reset clears a configured setup after a confirmation: "Sign out" for a personal setup, which forgets the person, and
 * "Reset setup" for the family's. Its words differ from "Disconnect" of an assistant's connection on the card.
 * As the last row of a card (card: a personal service switched off or hidden), its text says that the person cannot
 * sign in again while the service is off.
 */
function Reset({ module: m, fields, card, onDone }: { module: SetupTarget; fields?: SetupField[]; card?: boolean; onDone: () => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const [asking, setAsking] = useState(false)
  const name = quote(m.title ?? m.name, lang)
  const personal = isPersonal(m)
  const words = personal ? 'setup.signout' : 'setup.reset'
  const off = useClear(m, fields, t(personal ? 'stepup.action.signout' : 'stepup.action.reset', { module: name }), () => {
    toast(t(`${words}.done`, { module: name }))
    onDone()
  })
  const row = <Row title={t(words)} destructive centered disabled={off.isPending} onClick={() => setAsking(true)} />
  return (
    <>
      {card ? (
        <>
          <CardDivider />
          {row}
        </>
      ) : (
        <Section className="mt-8">{row}</Section>
      )}
      <ActionSheet
        open={asking}
        title={t(`${words}.confirm`, { module: name })}
        text={t(card ? 'setup.signout.text.off' : `${words}.text`)}
        action={t(words)}
        onConfirm={() => {
          setAsking(false)
          off.mutate()
        }}
        onCancel={() => setAsking(false)}
      />
    </>
  )
}

/**
 * SignOutRow is "Sign out" at the end of a service card (DESIGN.md §8.4): a personal service switched off or hidden while
 * the viewer is still signed in to it (GET /api/account "leaving"), where signing out is all that is left to do.
 */
export function SignOutRow({ module: m }: { module: SetupTarget }) {
  return <Reset module={m} card onDone={() => undefined} />
}

/**
 * StartOver takes a stepped setup that is not done back to its first step, e.g. after a mistyped e-mail address in
 * the middle of a sign-in: every field is cleared, without a question, since nothing finished is lost.
 */
function StartOver({ module: m, fields }: { module: AccountModule; fields: SetupField[] }) {
  const { t } = useTranslation()
  const lang = useLang()
  const again = useClear(m, fields, t('stepup.action.start_over', { module: quote(m.title ?? m.name, lang) }), () => undefined)
  return (
    <Section className="mt-8">
      <Row title={t('setup.start_over')} accent centered disabled={again.isPending} onClick={() => again.mutate()} />
    </Section>
  )
}

import { configure, dismissToast, i18n, StepUpProvider, toastStore, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { focusManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import type { AccountModule, FHAccount, SealKey, SetupField, SetupState } from '@/lib/types'
import { SetupSheet } from './SetupSheet'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })

// The setup sheet against a hub played by a fake fetch: the steps a module names, the sealed field encrypted to the
// module's key (opened here with its private key), the plaintext leaving the form, key_expired, the texts of errors,
// the form without steps of before, and "Disconnect".

const me = (role: 'owner' | 'member'): Me => ({
  person: { id: 'per_1', name: 'Member', role, superadmin: false },
  account: { id: 'acc_1', name: 'Example family' },
})

const notes: AccountModule = {
  id: 'notes',
  name: 'Notes',
  description: 'Everyone has their own notebook.',
  enabled: true,
  configured: false, // never written for a personal setup
  healthy: true,
  mcp_url: 'https://hub.example.test/m/notes/mcp',
  setup_scope: 'person',
  setup_steps: [
    { id: 'login', note: { en: 'We mail a code to this address.' } },
    { id: 'code', note: { en: 'Enter the code from the mail.' } },
  ],
  setup_errors: { invalid_code: { en: "The code didn't fit. Ask for a new one." } },
}

const diary: AccountModule = {
  id: 'diary',
  name: 'Diary',
  description: 'The school diary.',
  enabled: true,
  configured: false,
  healthy: true,
  mcp_url: 'https://hub.example.test/m/diary/mcp',
}

const notesFields = (set: string[] = []): SetupField[] => [
  { key: 'login', label: { en: 'Email' }, type: 'text', required: true, set: set.includes('login'), step: 'login' },
  { key: 'code', label: { en: 'Code' }, type: 'text', required: true, set: set.includes('code'), step: 'code' },
  { key: 'password', label: { en: 'Password' }, type: 'sealed', required: false, set: false, step: 'code' },
]
const atLogin = (): SetupState => ({ fields: notesFields(), configured: false, step: 'login' })
const atCode = (key: SealKey | null, over: Partial<SetupState> = {}): SetupState => ({ fields: notesFields(['login']), configured: false, step: 'code', key, ...over })
const signedIn = (): SetupState => ({ fields: notesFields(['login']), configured: true, step: 'login' })

const diaryState = (configured: boolean): SetupState => ({
  fields: [
    { key: 'login', label: { en: 'Login' }, type: 'text', required: true, set: configured },
    { key: 'password', label: { en: 'Password' }, type: 'secret', required: true, set: configured },
  ],
  configured,
})

// ---------------------------------------------------------------- the module's keys

const b64 = (buf: ArrayBuffer) => btoa(String.fromCharCode(...new Uint8Array(buf)))

async function keyPair(kid: string, bits = 3072) {
  const pair = (await crypto.subtle.generateKey(
    { name: 'RSA-OAEP', modulusLength: bits, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-256' },
    true,
    ['encrypt', 'decrypt'],
  )) as CryptoKeyPair
  const key: SealKey = { kid, alg: 'RSA-OAEP-256', spki: b64(await crypto.subtle.exportKey('spki', pair.publicKey)) }
  return { key, priv: pair.privateKey }
}

let k1: Awaited<ReturnType<typeof keyPair>>
let k2: Awaited<ReturnType<typeof keyPair>>
let weak: Awaited<ReturnType<typeof keyPair>>

beforeAll(async () => {
  await i18n.changeLanguage('en')
  ;[k1, k2, weak] = await Promise.all([keyPair('k1'), keyPair('k2'), keyPair('k1', 2048)])
})

afterEach(() => {
  for (const t of toastStore.getSnapshot()) dismissToast(t.id)
})

/** open is the module's side: the sealed value of field for this person, opened with priv under the contract label. */
async function open(value: string, priv: CryptoKey, kid: string, field = 'password', person = 'per_1') {
  const m = /^sealed\.v1\.([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)$/.exec(value)
  if (!m || m[1] !== kid) throw new Error(`not sealed to ${kid}: ${value}`)
  const std = m[2].replace(/-/g, '+').replace(/_/g, '/')
  const ct = Uint8Array.from(atob(std + '='.repeat((4 - (std.length % 4)) % 4)), (c) => c.charCodeAt(0))
  const label = new TextEncoder().encode(['fh-sealed/v1', 'notes', 'acc_1', person, field, kid].join('|'))
  return new TextDecoder().decode(await crypto.subtle.decrypt({ name: 'RSA-OAEP', label }, priv, ct))
}

// ---------------------------------------------------------------- the hub

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

interface Put {
  values: Record<string, string>
  /** the request body as sent */
  raw: string
}

/** hub answers one module's setup: get() for every GET, put(values) for every PUT; it keeps what it was sent. */
function hub(id: string, answers: { get: (n: number) => Response | Promise<Response>; put?: (values: Record<string, string>, n: number) => Response | Promise<Response> }) {
  let gets = 0
  const puts: Put[] = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const method = init?.method ?? 'GET'
    if (String(input) === `/api/account/modules/${id}/setup`) {
      if (method === 'GET') return answers.get(++gets)
      if (method === 'PUT' && answers.put) {
        const raw = String(init?.body)
        const { values } = JSON.parse(raw) as { values: Record<string, string> }
        puts.push({ values, raw })
        return answers.put(values, puts.length)
      }
    }
    return json({ error: 'not_found', message: 'not found' }, 404)
  })
  return { gets: () => gets, puts }
}

/** sheet opens the setup sheet of m for a person of the family, with /api/me and /api/account answered already. */
function sheet(m: AccountModule, role: 'owner' | 'member' = 'member') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData<Me>(qk.me, me(role))
  qc.setQueryData<FHAccount>(qk.account, { id: 'acc_1', name: 'Example family', members: [], invites: [], modules: [m] })
  const onClose = vi.fn()
  const tree = (open: boolean) => (
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <SetupSheet module={m} open={open} onClose={onClose} />
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>
  )
  const r = render(tree(true))
  return { qc, onClose, close: () => r.rerender(tree(false)) }
}

const toasts = () => toastStore.getSnapshot().map((t) => t.text)
const field = (name: string) => screen.getByLabelText(name)

/** codeStep fills the code and the password and sends them. */
async function sendCode(user: ReturnType<typeof userEvent.setup>, password = 'hunter2') {
  await user.type(await screen.findByLabelText('Code'), '123456')
  await user.type(field('Password'), password)
  await user.click(screen.getByRole('button', { name: 'Save' }))
}

// ---------------------------------------------------------------- the tests

describe('a stepped, personal setup', () => {
  it('shows one step at a time and sends only its fields; the sealed one leaves the browser encrypted', async () => {
    const user = userEvent.setup()
    const h = hub('notes', {
      get: () => json(atLogin()),
      put: (_v, n) => json(n === 1 ? atCode(k1.key) : signedIn()),
    })
    const { qc, onClose } = sheet(notes)

    expect(await screen.findByText('Step 1 of 2')).toBeInTheDocument()
    expect(screen.getByText('We mail a code to this address.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Code')).toBeNull()
    expect(screen.queryByLabelText('Password')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull()
    await user.type(field('Email'), 'me@example.org')
    await user.click(screen.getByRole('button', { name: 'Next' }))

    expect(await screen.findByText('Step 2 of 2')).toBeInTheDocument()
    expect(h.puts[0].values).toEqual({ login: 'me@example.org' })
    expect(screen.getByText('Enter the code from the mail.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Email')).toBeNull()
    const password = field('Password')
    expect(password).toHaveAttribute('type', 'password')
    expect(password).toHaveAttribute('autocomplete', 'off')
    expect(password).toHaveAttribute('data-1p-ignore')
    expect(password).toHaveAttribute('data-lpignore', 'true')
    expect(password).toHaveAttribute('data-bwignore')
    expect(password).toHaveAccessibleDescription('Encrypted right on this device — the hub never sees it.')
    const code = field('Code')
    expect(code).toHaveAttribute('type', 'text')
    expect(code).not.toHaveAttribute('data-1p-ignore')
    expect(code).toHaveFocus() // the step that slid in takes the focus

    await sendCode(user)
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    const { values, raw } = h.puts[1]
    expect(Object.keys(values).sort()).toEqual(['code', 'password'])
    expect(values.code).toBe('123456')
    expect(raw).not.toContain('hunter2')
    expect(await open(values.password, k1.priv, 'k1')).toBe('hunter2')
    await expect(open(values.password, k1.priv, 'k1', 'code'), 'another field').rejects.toThrow()
    await expect(open(values.password, k1.priv, 'k1', 'password', 'per_2'), 'another person').rejects.toThrow()
    expect(toasts()).toContain('Settings saved')
    expect(qc.getQueryData<SetupState>(qk.setup('notes'))?.configured).toBe(true)
    // A personal setup is the person's own: the family's flag is not touched.
    expect(qc.getQueryData<FHAccount>(qk.account)?.modules?.[0].configured).toBe(false)
  })

  it('drops the sealed plaintext as it is sent: while the hub answers, and after an error', async () => {
    const user = userEvent.setup()
    let answer!: (r: Response) => void
    const h = hub('notes', { get: () => json(atCode(k1.key)), put: () => new Promise<Response>((r) => (answer = r)) })
    sheet(notes)
    await sendCode(user)
    await waitFor(() => expect(h.puts).toHaveLength(1))
    expect(field('Password')).toHaveValue('')
    expect(field('Code')).toHaveValue('123456')

    await act(async () => answer(json({ error: 'invalid', message: 'the module refused the values' }, 400)))
    expect(toasts()).toContain('Check what you entered.')
    expect(field('Password')).toHaveValue('')
    expect(field('Code')).toHaveValue('123456') // a value that was not sealed stays for another try
  })

  it('a cancelled confirmation keeps the code, never the password', async () => {
    const user = userEvent.setup()
    const h = hub('notes', { get: () => json(atCode(k1.key)), put: () => json({ error: 'step_up_required', message: 'confirm it is you' }, 403) })
    const { onClose } = sheet(notes)
    await sendCode(user)
    const dialog = await screen.findByRole('dialog', { name: "Confirm it's you" })
    expect(dialog).toHaveTextContent('To change the setup of “Notes”, confirm with your passkey.')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: "Confirm it's you" })).toBeNull())
    expect(h.puts).toHaveLength(1)
    expect(field('Password')).toHaveValue('')
    expect(field('Code')).toHaveValue('123456')
    expect(onClose).not.toHaveBeenCalled()
  })

  it('key_expired: fetches the module’s new key and asks for the sealed value again', async () => {
    const user = userEvent.setup()
    const h = hub('notes', {
      get: (n) => json(n === 1 ? atCode(k1.key) : atCode(k2.key, { fields: notesFields(['login', 'code']) })),
      // The module took the code and could not open the password: it was sealed to the key it had replaced.
      put: (_v, n) => json(n === 1 ? atCode(k1.key, { fields: notesFields(['login', 'code']), error: 'key_expired' }) : signedIn()),
    })
    const { onClose } = sheet(notes)
    await sendCode(user)

    expect(await screen.findByRole('alert')).toHaveTextContent('The encryption key changed while you were typing. Enter again: “Password”.')
    await waitFor(() => expect(h.gets()).toBe(2))
    expect(field('Password')).toHaveValue('')
    expect(field('Code')).toHaveAttribute('placeholder', 'Saved — leave empty to keep')
    expect(onClose).not.toHaveBeenCalled()
    expect(screen.getByRole('alert')).toBeInTheDocument() // the refetch does not hide why the password is asked again

    await user.type(field('Password'), 'hunter2')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    const { values } = h.puts[1]
    expect(Object.keys(values)).toEqual(['password'])
    expect(values.password).toMatch(/^sealed\.v1\.k2\./)
    expect(await open(values.password, k2.priv, 'k2')).toBe('hunter2')
  })

  it.each([
    ['a 2048-bit key', () => weak.key],
    ['no key at all', () => null],
  ])('sends nothing to %s: it says so, drops the password and asks the hub again', async (_why, bad) => {
    const user = userEvent.setup()
    const h = hub('notes', { get: () => json(atCode(bad())), put: () => json(signedIn()) })
    sheet(notes)
    await sendCode(user)
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't encrypt this: the service's key didn't fit. Try again a little later.")
    await waitFor(() => expect(h.gets()).toBe(2))
    expect(h.puts).toHaveLength(0)
    expect(field('Password')).toHaveValue('')
    expect(field('Code')).toHaveValue('123456')
  })

  it('a sealed value too long for the key is not sent', async () => {
    const user = userEvent.setup()
    const h = hub('notes', { get: () => json(atCode(k1.key)), put: () => json(signedIn()) })
    sheet(notes)
    await user.type(await screen.findByLabelText('Code'), '123456')
    await user.click(field('Password'))
    await user.paste('é'.repeat(160)) // 320 bytes in UTF-8, over the 318 of RSA-OAEP 3072
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Too long for this field')).toBeInTheDocument()
    expect(h.puts).toHaveLength(0)
  })

  it.each([
    ['the manifest’s text', 'invalid_code', "The code didn't fit. Ask for a new one."],
    ['the hub’s own text', 'invalid_credentials', "The service couldn't sign in with these. Check the login and password."],
    ['the generic text', 'mailbox_full', "The service didn't accept these. Check them and save again."],
  ])('words an error code with %s', async (_why, code, text) => {
    hub('notes', { get: () => json(atCode(k1.key, { error: code })) })
    sheet(notes)
    expect(await screen.findByRole('alert')).toHaveTextContent(text)
  })

  it('takes the step’s note and the error’s text from the setup state first, the freshest copy of the manifest', async () => {
    hub('notes', {
      get: () =>
        json(
          atCode(k1.key, {
            error: 'invalid_code',
            note: { en: 'The code is in the email.' },
            error_text: { en: 'This code was used already.' },
          }),
        ),
    })
    sheet(notes)
    expect(await screen.findByRole('alert')).toHaveTextContent('This code was used already.')
    expect(screen.getByText('The code is in the email.')).toBeInTheDocument()
    expect(screen.queryByText('Enter the code from the mail.')).toBeNull()
  })

  it('speaks the person’s language: the manifest’s English note and error', async () => {
    await i18n.changeLanguage('en')
    try {
      hub('notes', { get: () => json(atCode(k1.key, { error: 'invalid_code' })) })
      sheet(notes)
      expect(await screen.findByText('Step 2 of 2')).toBeInTheDocument()
      expect(screen.getByText('Enter the code from the mail.')).toBeInTheDocument()
      expect(screen.getByRole('alert')).toHaveTextContent("The code didn't fit. Ask for a new one.")
      expect(screen.getByRole('button', { name: 'Save' })).toBeInTheDocument()
    } finally {
      await i18n.changeLanguage('en')
    }
  })
})

describe('help under a setup field', () => {
  it('draws the field’s help under its input, as its description', async () => {
    const state = diaryState(false)
    state.fields = (state.fields ?? []).map((f) => (f.key === 'login' ? { ...f, help: { en: 'The name you use on the portal.' } } : f))
    hub('diary', { get: () => json(state) })
    sheet(diary, 'owner')
    const login = await screen.findByLabelText('Login')
    expect(screen.getByText('The name you use on the portal.')).toBeInTheDocument()
    expect(login).toHaveAccessibleDescription('The name you use on the portal.')
  })
})

describe('a setup without steps (every module of before)', () => {
  it('is the form it was: every field, plain secrets, the family’s flag', async () => {
    const user = userEvent.setup()
    const h = hub('diary', { get: () => json(diaryState(false)), put: () => json(diaryState(true)) })
    const { onClose } = sheet(diary, 'owner')

    const login = await screen.findByLabelText('Login')
    const password = field('Password')
    expect(screen.queryByText(/^Step /)).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Reset setup' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Start over' })).toBeNull()
    expect(login).toHaveAttribute('autocomplete', 'off')
    expect(password).toHaveAttribute('type', 'password')
    expect(password).toHaveAttribute('autocomplete', 'new-password')
    for (const a of ['data-1p-ignore', 'data-lpignore', 'data-bwignore']) expect(password).not.toHaveAttribute(a)
    expect(password).not.toHaveAccessibleDescription()

    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(screen.getAllByText('Fill in this field')).toHaveLength(2)
    expect(h.puts).toHaveLength(0)

    await user.type(login, 'parent')
    await user.type(password, 'secret')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(h.puts[0].values).toEqual({ login: 'parent', password: 'secret' })
    expect(toasts()).toContain('Settings saved')
    expect(vi.mocked(fetch).mock.calls.some(([u]) => String(u) === '/api/account')).toBe(false) // nothing else is on screen here
  })
})

// The same steps with the family's setup (setup_scope "account").
const shared: AccountModule = { ...notes, id: 'shared', name: 'Shared', setup_scope: 'account' }

describe('a finished stepped setup', () => {
  it.each([
    ['a personal one', notes, "You're signed in. To change anything, sign out and set it up again.", 'Sign out'],
    ['the family’s', shared, 'The service is set up. To change anything, reset the setup and set it up again.', 'Reset setup'],
  ])('%s shows no form: a done line and the reset only', async (_why, m, done, reset) => {
    hub(m.id, { get: () => json(signedIn()) })
    sheet(m, 'owner')
    expect(await screen.findByText(done)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: reset })).toBeInTheDocument()
    expect(screen.queryAllByRole('textbox')).toHaveLength(0)
    expect(screen.queryByText(/^Step /)).toBeNull()
    for (const name of ['Save', 'Next', 'Start over']) expect(screen.queryByRole('button', { name })).toBeNull()
  })

  it('with an error, the module wants the step again: its form, and the reset', async () => {
    hub('notes', { get: () => json({ ...atCode(k1.key), configured: true, error: 'invalid_code' }) })
    sheet(notes)
    expect(await screen.findByRole('alert')).toHaveTextContent("The code didn't fit. Ask for a new one.")
    expect(screen.getByLabelText('Code')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Start over' })).toBeNull()
  })
})

describe('"Start over"', () => {
  it('past the first step, clears every field without a question and goes back to the first', async () => {
    const user = userEvent.setup()
    const h = hub('notes', { get: () => json(atCode(k1.key)), put: () => json(atLogin()) })
    const { onClose } = sheet(notes)
    await user.type(await screen.findByLabelText('Code'), '123')
    await user.click(screen.getByRole('button', { name: 'Start over' }))
    expect(await screen.findByText('Step 1 of 2')).toBeInTheDocument()
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(h.puts).toHaveLength(1)
    expect(h.puts[0].values).toEqual({ login: '', code: '', password: '' })
    expect(field('Email')).toHaveFocus()
    expect(field('Email')).not.toHaveAttribute('placeholder')
    expect(screen.queryByRole('button', { name: 'Start over' })).toBeNull()
    expect(onClose).not.toHaveBeenCalled()
  })

  it('is not offered on the first step', async () => {
    hub('notes', { get: () => json({ ...atLogin(), error: 'invalid_code' }) })
    sheet(notes)
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Start over' })).toBeNull()
  })

  it('needs step-up like every setup write; a cancel keeps the step', async () => {
    const user = userEvent.setup()
    const h = hub('notes', { get: () => json(atCode(k1.key)), put: () => json({ error: 'step_up_required', message: 'confirm it is you' }, 403) })
    sheet(notes)
    await user.click(await screen.findByRole('button', { name: 'Start over' }))
    const dialog = await screen.findByRole('dialog', { name: "Confirm it's you" })
    expect(dialog).toHaveTextContent('To start the setup of “Notes” over, confirm with your passkey.')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: "Confirm it's you" })).toBeNull())
    expect(h.puts).toHaveLength(1)
    expect(screen.getByText('Step 2 of 2')).toBeInTheDocument()
  })
})

describe('the reset: "Sign out" and "Reset setup"', () => {
  it.each([
    [
      'a personal setup signs the person out',
      notes,
      signedIn,
      ['login', 'code', 'password'],
      ['Sign out', 'Sign out of “Notes”?', 'The service forgets you: it signs out of your account and erases your data. You can set it up again any time.', 'Signed out of “Notes”'],
    ],
    [
      'a family setup is reset for everyone, its form still there',
      diary,
      () => diaryState(true),
      ['login', 'password'],
      ['Reset setup', 'Reset the setup of “Diary”?', "The service forgets these settings and stops working for the family until it's set up again.", '“Diary” setup reset'],
    ],
  ])('%s: after a confirmation, every field is sent empty', async (_why, m, state, keys, [action, question, text, done]) => {
    const user = userEvent.setup()
    const h = hub(m.id, { get: () => json(state()), put: () => json({ ...state(), configured: false }) })
    const { onClose } = sheet(m, 'owner')
    const reset = await screen.findByRole('button', { name: action })
    if (m === diary) expect(screen.getByLabelText('Login')).toBeInTheDocument() // a family setup keeps its form
    await user.click(reset)
    const ask = await screen.findByRole('alertdialog', { name: question })
    expect(ask).toHaveTextContent(text)
    await user.click(within(ask).getByRole('button', { name: action }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(h.puts).toHaveLength(1)
    expect(h.puts[0].values).toEqual(Object.fromEntries(keys.map((k) => [k, ''])))
    expect(toasts()).toContain(done)
  })

  it('a cancelled question sends nothing', async () => {
    const user = userEvent.setup()
    const h = hub('notes', { get: () => json(signedIn()), put: () => json(atLogin()) })
    sheet(notes)
    await user.click(await screen.findByRole('button', { name: 'Sign out' }))
    const ask = await screen.findByRole('alertdialog', { name: 'Sign out of “Notes”?' })
    await user.click(within(ask).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(h.puts).toHaveLength(0)
  })

  it('asks for step-up in its own words', async () => {
    const user = userEvent.setup()
    hub('diary', { get: () => json(diaryState(true)), put: () => json({ error: 'step_up_required', message: 'confirm it is you' }, 403) })
    sheet(diary, 'owner')
    await user.click(await screen.findByRole('button', { name: 'Reset setup' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Reset setup' }))
    const dialog = await screen.findByRole('dialog', { name: "Confirm it's you" })
    expect(dialog).toHaveTextContent('To reset the setup of “Diary”, confirm with your passkey.')
  })
})

describe('a setup field’s autocomplete token, and fields of a newer contract', () => {
  const state = (fields: SetupField[], key: SealKey | null = null): SetupState => ({ fields, configured: false, key })

  it('puts the token of each field on its input; a sealed field that names one is open to a password manager', async () => {
    const h = hub('diary', {
      get: () =>
        json(
          state(
            [
              { key: 'login', label: { en: 'Login' }, type: 'text', required: true, set: false, autocomplete: 'username' },
              { key: 'password', label: { en: 'Password' }, type: 'secret', required: true, set: false, autocomplete: 'current-password' },
              { key: 'token', label: { en: 'Token' }, type: 'sealed', required: false, set: false, autocomplete: 'one-time-code' },
              { key: 'other', label: { en: 'Other' }, type: 'sealed', required: false, set: false },
              { key: 'phone', label: { en: 'Phone' }, type: 'text', required: false, set: false, autocomplete: 'tel' },
            ],
            k1.key,
          ),
        ),
    })
    sheet(diary, 'owner')
    expect(await screen.findByLabelText('Login')).toHaveAttribute('autocomplete', 'username')
    expect(field('Login')).toHaveAttribute('type', 'text')
    expect(field('Login')).not.toHaveAttribute('inputmode')
    // A phone number gets the dial pad.
    expect(field('Phone')).toHaveAttribute('type', 'tel')
    expect(field('Phone')).toHaveAttribute('inputmode', 'tel')
    expect(field('Phone')).toHaveAttribute('autocomplete', 'tel')
    expect(field('Password')).toHaveAttribute('autocomplete', 'current-password')
    expect(field('Token')).toHaveAttribute('autocomplete', 'one-time-code')
    expect(field('Token')).not.toHaveAttribute('data-1p-ignore')
    expect(field('Other')).toHaveAttribute('autocomplete', 'off')
    expect(field('Other')).toHaveAttribute('data-1p-ignore')
    expect(h.puts).toHaveLength(0)
  })

  it.each([
    ['a field of an unknown type', { type: 'color' }],
    ['a datetime field (forms only)', { type: 'datetime' }],
    ['a sealed field with a seal this app does not know', { type: 'sealed', seal: 'device' }],
  ])('%s: the step is not drawn, "Update needed", nothing is sent', async (_name, over) => {
    const h = hub('diary', {
      get: () =>
        json(
          state(
            [
              { key: 'login', label: { en: 'Login' }, type: 'text', required: true, set: false },
              { key: 'x', label: { en: 'X' }, required: false, set: false, ...over },
            ],
            k1.key,
          ),
        ),
    })
    sheet(diary, 'owner')
    expect(await screen.findByText('Update needed: reload the page')).toBeInTheDocument()
    expect(screen.queryByLabelText('Login')).toBeNull()
    expect(screen.queryByLabelText('X')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull()
    expect(h.puts).toHaveLength(0)
  })
})

// ---------------------------------------------------------------- setup codes

// A module that links an app on another device (CONTRACT.md "Setup codes"): a phone number, then a step that only shows
// the pairing code the module made, which the person types on the phone, and waits.
const linked: AccountModule = {
  ...notes,
  id: 'linked',
  name: 'Linked',
  setup_steps: [
    { id: 'phone', note: { en: 'The phone number of the app.' } },
    { id: 'code', note: { en: 'Type this code on the phone.' } },
  ],
  setup_errors: { code_expired: { en: 'The code ran out. Start over for a new one.' } },
}
const linkedFields = (): SetupField[] => [
  { key: 'phone', label: { en: 'Phone number' }, type: 'text', required: true, set: true, step: 'phone' },
  { key: 'pairing', label: { en: 'Pairing code' }, type: 'code', required: false, set: false, step: 'code', help: { en: 'It works for a few minutes.' } },
]
const waitingState = (over: Partial<SetupState> = {}): SetupState => ({ fields: linkedFields(), configured: false, step: 'code', codes: { pairing: 'K7QD-2M9X' }, ...over })
const linkedDone = (): SetupState => ({ fields: linkedFields(), configured: true, step: 'phone' })

describe('a setup code', () => {
  afterEach(() => {
    vi.useRealTimers()
    focusManager.setFocused(undefined)
  })

  it('is drawn read-only and large in mono, with its label, help and «Copy», never as an input', async () => {
    const user = userEvent.setup()
    const write = vi.fn(async () => undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: write }, configurable: true })
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
    hub('linked', { get: () => json(waitingState()) })
    sheet(linked)
    const group = await screen.findByRole('group', { name: 'Pairing code' })
    expect(group).toHaveAccessibleDescription('It works for a few minutes.')
    const code = within(group).getByText('K7QD-2M9X')
    expect(code.tagName).toBe('CODE')
    expect(within(group).getByText('K 7 Q D - 2 M 9 X')).toHaveClass('sr-only') // a screen reader spells it out
    expect(code).toHaveClass('font-mono')
    expect(code).toHaveClass('select-none') // «Copy» is the one way to copy it
    expect(code).toHaveAttribute('dir', 'ltr')
    expect(screen.queryAllByRole('textbox')).toHaveLength(0)
    expect(screen.getByText('Type this code on the phone.')).toBeInTheDocument()
    expect(screen.getByText('Step 2 of 2')).toBeInTheDocument()
    // Nothing to type: neither the sentence about typed values nor "Save".
    expect(screen.queryByText(en['setup.text'])).toBeNull()
    expect(screen.getByText(en['setup.footer.wait'])).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull()

    await user.click(within(group).getByRole('button', { name: 'Copy' }))
    expect(write).toHaveBeenCalledWith('K7QD-2M9X')
    expect(within(group).getByRole('button', { name: 'Copied' })).toBeInTheDocument()
    await waitFor(() => expect(within(group).getByRole('button', { name: 'Copy' })).toBeInTheDocument(), { timeout: 3000 })
  })

  it('without a value yet says so, and «Copy» is off', async () => {
    hub('linked', { get: () => json(waitingState({ codes: undefined })) })
    sheet(linked)
    const group = await screen.findByRole('group', { name: 'Pairing code' })
    expect(within(group).getByText('The code will show up here in a moment.')).toBeInTheDocument()
    expect(within(group).getByRole('button', { name: 'Copy' })).toBeDisabled()
  })

  it('"Check" is one more read (a GET, never a PUT); the module done shows the done line in place, with no toast', async () => {
    const user = userEvent.setup()
    const h = hub('linked', { get: (n) => json(n < 3 ? waitingState() : linkedDone()), put: () => json(linkedDone()) })
    const { qc, onClose } = sheet(linked)
    await user.click(await screen.findByRole('button', { name: 'Check' }))
    await waitFor(() => expect(h.gets()).toBe(2))
    expect(screen.getByText('K7QD-2M9X')).toBeInTheDocument()
    const account = vi.spyOn(qc, 'invalidateQueries')
    await user.click(screen.getByRole('button', { name: 'Check' }))
    expect(await screen.findByText("You're signed in. To change anything, sign out and set it up again.")).toBeInTheDocument()
    expect(h.gets()).toBe(3)
    expect(h.puts).toHaveLength(0)
    expect(account).toHaveBeenCalled() // the page behind is read again
    expect(onClose).not.toHaveBeenCalled()
    expect(toasts()).toEqual([])
  })

  it('a waiting step reads the setup every 3 s while the sheet is open, and shows the done line once the module is done', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const h = hub('linked', { get: (n) => json(n < 3 ? waitingState() : linkedDone()) })
    const { qc, onClose } = sheet(linked)
    expect(await screen.findByText('K7QD-2M9X')).toBeInTheDocument()
    expect(h.gets()).toBe(1)
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(h.gets()).toBe(2)
    const account = vi.spyOn(qc, 'invalidateQueries')
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(await screen.findByText("You're signed in. To change anything, sign out and set it up again.")).toBeInTheDocument()
    expect(h.gets()).toBe(3)
    expect(screen.queryByText('K7QD-2M9X')).toBeNull()
    expect(account).toHaveBeenCalled() // the page behind is read again
    expect(onClose).not.toHaveBeenCalled()
    expect(qc.getQueryData<SetupState>(qk.setup('linked'))?.configured).toBe(true)
    await act(() => vi.advanceTimersByTimeAsync(9000))
    expect(h.gets()).toBe(3) // done: nothing more to wait for
    expect(h.puts).toHaveLength(0)
  })

  it('"Check" turned away (429) says nothing and keeps waiting', async () => {
    const user = userEvent.setup()
    const h = hub('linked', { get: (n) => (n === 1 ? json(waitingState()) : json({ error: 'rate_limited', message: 'slow down' }, 429)) })
    const { onClose } = sheet(linked)
    await user.click(await screen.findByRole('button', { name: 'Check' }))
    await waitFor(() => expect(h.gets()).toBe(2))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Check' })).toBeEnabled())
    expect(h.puts).toHaveLength(0)
    expect(toasts()).toEqual([])
    expect(screen.getByText('K7QD-2M9X')).toBeInTheDocument()
    expect(onClose).not.toHaveBeenCalled()
  })

  it('a read turned away (429) is no error: the next one waits for Retry-After', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const h = hub('linked', {
      get: (n) => (n === 2 ? new Response(JSON.stringify({ error: 'rate_limited', message: 'slow down' }), { status: 429, headers: { 'content-type': 'application/json', 'retry-after': '10' } }) : json(waitingState())),
    })
    sheet(linked)
    expect(await screen.findByText('K7QD-2M9X')).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(h.gets()).toBe(2)
    expect(screen.getByText('K7QD-2M9X')).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(6000))
    expect(h.gets()).toBe(2)
    await act(() => vi.advanceTimersByTimeAsync(4100))
    expect(h.gets()).toBe(3)
  })

  it('a Retry-After of an hour waits a minute at most', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const h = hub('linked', {
      get: (n) => (n === 2 ? new Response(JSON.stringify({ error: 'rate_limited', message: 'slow down' }), { status: 429, headers: { 'content-type': 'application/json', 'retry-after': '3600' } }) : json(waitingState())),
    })
    sheet(linked)
    expect(await screen.findByText('K7QD-2M9X')).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(h.gets()).toBe(2)
    await act(() => vi.advanceTimersByTimeAsync(59_000))
    expect(h.gets()).toBe(2)
    await act(() => vi.advanceTimersByTimeAsync(1100))
    expect(h.gets()).toBe(3)
  })

  it('stops reading after 5 failed reads in a row, says so with "Try again", and goes on after a good read', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
    let down = true
    const h = hub('linked', { get: (n) => (n > 1 && down ? json({ error: 'upstream', message: 'the module did not answer' }, 502) : json(waitingState())) })
    sheet(linked)
    expect(await screen.findByText('K7QD-2M9X')).toBeInTheDocument()
    for (let i = 0; i < 4; i++) await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(h.gets()).toBe(5) // four failed reads: still reading, nothing said
    expect(screen.queryByText(/Couldn't refresh/)).toBeNull()
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(h.gets()).toBe(6)
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent("Couldn't refresh — the code may be out of date.")
    // The code stays: the hub never said the step changed.
    expect(screen.getByText('K7QD-2M9X')).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(30_000))
    expect(h.gets()).toBe(6) // stopped
    // "Try again" that fails once more says so still; one that answers starts the beat again.
    await user.click(within(alert).getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(h.gets()).toBe(7))
    expect(screen.getByRole('alert')).toHaveTextContent("Couldn't refresh")
    down = false
    await user.click(within(screen.getByRole('alert')).getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull())
    expect(h.gets()).toBe(8)
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(h.gets()).toBe(9)
  })

  it('a 429 does not count as a failed read', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const h = hub('linked', { get: (n) => (n > 1 ? json({ error: 'rate_limited', message: 'slow down' }, 429) : json(waitingState())) })
    sheet(linked)
    expect(await screen.findByText('K7QD-2M9X')).toBeInTheDocument()
    for (let i = 0; i < 7; i++) await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(h.gets()).toBe(8)
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it.each([
    ['an inherited key', { notes: 'AB12' }],
    ['lower case', { pairing: 'k7qd-2m9x' }],
    ['a dash at the end', { pairing: 'K7QD-' }],
    ['too long', { pairing: 'A'.repeat(33) }],
    ['not a string', { pairing: 7 as unknown as string }],
  ])('a code the hub would not pass (%s) is no code', async (_why, codes) => {
    hub('linked', { get: () => json(waitingState({ codes })) })
    sheet(linked)
    const group = await screen.findByRole('group', { name: 'Pairing code' })
    expect(within(group).getByText('The code will show up here in a moment.')).toBeInTheDocument()
    expect(within(group).getByRole('button', { name: 'Copy' })).toBeDisabled()
  })

  it('a code field keyed like an object property reads only the answer’s own codes', async () => {
    const fields: SetupField[] = [
      { key: 'phone', label: { en: 'Phone number' }, type: 'text', required: true, set: true, step: 'phone' },
      { key: 'constructor', label: { en: 'First code' }, type: 'code', required: false, set: false, step: 'code' },
      { key: 'pairing', label: { en: 'Second code' }, type: 'code', required: false, set: false, step: 'code' },
    ]
    hub('linked', { get: () => json(waitingState({ fields, codes: { pairing: 'AB12' } })) })
    sheet(linked)
    expect(await screen.findByText('AB12')).toBeInTheDocument()
    const first = screen.getByRole('group', { name: 'First code' })
    expect(within(first).getByText('The code will show up here in a moment.')).toBeInTheDocument()
  })

  it('stops reading once the sheet is closed, or the page is out of view', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const h = hub('linked', { get: () => json(waitingState()) })
    const { close } = sheet(linked)
    expect(await screen.findByText('K7QD-2M9X')).toBeInTheDocument()
    act(() => focusManager.setFocused(false))
    await act(() => vi.advanceTimersByTimeAsync(7000))
    expect(h.gets()).toBe(1)
    act(() => focusManager.setFocused(true))
    await act(() => vi.advanceTimersByTimeAsync(3100))
    const seen = h.gets()
    expect(seen).toBeGreaterThan(1)
    close()
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    const closed = h.gets()
    expect(closed - seen).toBeLessThanOrEqual(1) // at most one read while the sheet slid away
    await act(() => vi.advanceTimersByTimeAsync(10_000))
    expect(h.gets()).toBe(closed)
  })

  it('stops reading when the module moves to a step with something to type, and shows its error', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const h = hub('linked', { get: (n) => json(n === 1 ? waitingState() : { fields: linkedFields(), configured: false, step: 'phone', error: 'code_expired' }) })
    sheet(linked)
    expect(await screen.findByText('K7QD-2M9X')).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(await screen.findByRole('alert')).toHaveTextContent('The code ran out. Start over for a new one.')
    expect(screen.getByLabelText('Phone number')).toBeInTheDocument()
    expect(screen.queryByText('K7QD-2M9X')).toBeNull()
    await act(() => vi.advanceTimersByTimeAsync(9000))
    expect(h.gets()).toBe(2)
  })

  it('a read that fails keeps the code on screen, and the next one goes on', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const h = hub('linked', { get: (n) => (n === 2 ? json({ error: 'upstream', message: 'the module did not answer' }, 502) : json(waitingState())) })
    sheet(linked)
    expect(await screen.findByText('K7QD-2M9X')).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(h.gets()).toBe(2)
    expect(screen.getByText('K7QD-2M9X')).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(h.gets()).toBe(3)
    expect(screen.getByText('K7QD-2M9X')).toBeInTheDocument()
  })

  it('a field keyed like an object property is typed and sent as any other', async () => {
    const user = userEvent.setup()
    const fields: SetupField[] = [{ key: 'constructor', label: { en: 'Device name' }, type: 'text', required: true, set: false }]
    const h = hub('diary', { get: () => json({ fields, configured: false }), put: () => json({ fields, configured: true }) })
    sheet(diary, 'owner')
    await user.click(await screen.findByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Fill in this field')).toBeInTheDocument()
    expect(h.puts).toHaveLength(0)
    await user.type(field('Device name'), 'Kitchen')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(h.puts).toHaveLength(1))
    expect(h.puts[0].values).toEqual({ constructor: 'Kitchen' })
  })

  it('the footer of a step before the last says the service checks it on the next step, not "once you save"', async () => {
    hub('notes', { get: () => json(atLogin()) })
    sheet(notes)
    expect(await screen.findByText(en['setup.footer.next'])).toBeInTheDocument()
    expect(screen.queryByText(en['setup.footer'])).toBeNull()
    expect(screen.getByRole('button', { name: 'Next' })).toBeInTheDocument()
  })

  it('a step with a code and a field to type sends only the typed one', async () => {
    const user = userEvent.setup()
    const mixed: SetupState = {
      fields: [
        { key: 'pairing', label: { en: 'Pairing code' }, type: 'code', required: false, set: false, step: 'code' },
        { key: 'name', label: { en: 'Device name' }, type: 'text', required: true, set: false, step: 'code' },
      ],
      configured: false,
      step: 'code',
      codes: { pairing: 'AB12' },
    }
    const h = hub('linked', { get: () => json(mixed), put: () => json(linkedDone()) })
    sheet(linked)
    expect(await screen.findByText('AB12')).toBeInTheDocument()
    expect(screen.getByText(en['setup.text'])).toBeInTheDocument()
    await user.type(field('Device name'), 'Kitchen')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(h.puts).toHaveLength(1))
    expect(h.puts[0].values).toEqual({ name: 'Kitchen' })
  })

  it.each([
    ['"Start over"', waitingState, 'Start over', undefined],
    ['"Sign out"', () => ({ ...waitingState(), configured: true, error: 'code_expired' }), 'Sign out', 'Sign out'],
  ])('%s sends every key empty but the code’s', async (_why, state, action, confirm) => {
    const user = userEvent.setup()
    const h = hub('linked', { get: () => json(state()), put: () => json({ fields: linkedFields(), configured: false, step: 'phone' }) })
    sheet(linked)
    await user.click(await screen.findByRole('button', { name: action }))
    if (confirm) await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: confirm }))
    await waitFor(() => expect(h.puts).toHaveLength(1))
    expect(h.puts[0].values).toEqual({ phone: '' })
  })

  it('a code field with a seal is a newer contract’s: "Update needed", nothing sent', async () => {
    const h = hub('linked', { get: () => json(waitingState({ fields: [{ ...linkedFields()[1], seal: 'device' }] })) })
    sheet(linked)
    expect(await screen.findByText('Update needed: reload the page')).toBeInTheDocument()
    expect(screen.queryByText('K7QD-2M9X')).toBeNull()
    expect(h.puts).toHaveLength(0)
  })
})

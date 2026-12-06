import { configure, dismissToast, i18n, StepUpProvider, toastStore, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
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
// the form without steps of before, and «Отключить».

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
    { id: 'login', note: { ru: 'Пришлём код на эту почту.', en: 'We mail a code to this address.' } },
    { id: 'code', note: { ru: 'Введите код из письма.', en: 'Enter the code from the mail.' } },
  ],
  setup_errors: { invalid_code: { ru: 'Код не подошёл. Попросите новый.', en: "The code didn't fit. Ask for a new one." } },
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
  { key: 'login', label: { ru: 'Почта', en: 'Email' }, type: 'text', required: true, set: set.includes('login'), step: 'login' },
  { key: 'code', label: { ru: 'Код из письма', en: 'Code' }, type: 'text', required: true, set: set.includes('code'), step: 'code' },
  { key: 'password', label: { ru: 'Пароль', en: 'Password' }, type: 'sealed', required: false, set: false, step: 'code' },
]
const atLogin = (): SetupState => ({ fields: notesFields(), configured: false, step: 'login' })
const atCode = (key: SealKey | null, over: Partial<SetupState> = {}): SetupState => ({ fields: notesFields(['login']), configured: false, step: 'code', key, ...over })
const signedIn = (): SetupState => ({ fields: notesFields(['login']), configured: true, step: 'login' })

const diaryState = (configured: boolean): SetupState => ({
  fields: [
    { key: 'login', label: { ru: 'Логин', en: 'Login' }, type: 'text', required: true, set: configured },
    { key: 'password', label: { ru: 'Пароль', en: 'Password' }, type: 'secret', required: true, set: configured },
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
  await i18n.changeLanguage('ru')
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
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <SetupSheet module={m} open onClose={onClose} />
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return { qc, onClose }
}

const toasts = () => toastStore.getSnapshot().map((t) => t.text)
const field = (name: string) => screen.getByLabelText(name)

/** codeStep fills the code and the password and sends them. */
async function sendCode(user: ReturnType<typeof userEvent.setup>, password = 'hunter2') {
  await user.type(await screen.findByLabelText('Код из письма'), '123456')
  await user.type(field('Пароль'), password)
  await user.click(screen.getByRole('button', { name: 'Сохранить' }))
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

    expect(await screen.findByText('Шаг 1 из 2')).toBeInTheDocument()
    expect(screen.getByText('Пришлём код на эту почту.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Код из письма')).toBeNull()
    expect(screen.queryByLabelText('Пароль')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Сохранить' })).toBeNull()
    await user.type(field('Почта'), 'me@example.org')
    await user.click(screen.getByRole('button', { name: 'Дальше' }))

    expect(await screen.findByText('Шаг 2 из 2')).toBeInTheDocument()
    expect(h.puts[0].values).toEqual({ login: 'me@example.org' })
    expect(screen.getByText('Введите код из письма.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Почта')).toBeNull()
    const password = field('Пароль')
    expect(password).toHaveAttribute('type', 'password')
    expect(password).toHaveAttribute('autocomplete', 'off')
    expect(password).toHaveAttribute('data-1p-ignore')
    expect(password).toHaveAttribute('data-lpignore', 'true')
    expect(password).toHaveAttribute('data-bwignore')
    expect(password).toHaveAccessibleDescription('Шифруется прямо на этом устройстве — хаб его не видит.')
    const code = field('Код из письма')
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
    expect(toasts()).toContain('Настройки сохранены')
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
    expect(field('Пароль')).toHaveValue('')
    expect(field('Код из письма')).toHaveValue('123456')

    await act(async () => answer(json({ error: 'invalid', message: 'the module refused the values' }, 400)))
    expect(toasts()).toContain('Проверьте введённые данные.')
    expect(field('Пароль')).toHaveValue('')
    expect(field('Код из письма')).toHaveValue('123456') // a value that was not sealed stays for another try
  })

  it('a cancelled confirmation keeps the code, never the password', async () => {
    const user = userEvent.setup()
    const h = hub('notes', { get: () => json(atCode(k1.key)), put: () => json({ error: 'step_up_required', message: 'confirm it is you' }, 403) })
    const { onClose } = sheet(notes)
    await sendCode(user)
    const dialog = await screen.findByRole('dialog', { name: 'Подтвердите, что это вы' })
    expect(dialog).toHaveTextContent('Чтобы поменять настройки «Notes», нужен Face ID или Touch ID.')
    await user.click(within(dialog).getByRole('button', { name: 'Отмена' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Подтвердите, что это вы' })).toBeNull())
    expect(h.puts).toHaveLength(1)
    expect(field('Пароль')).toHaveValue('')
    expect(field('Код из письма')).toHaveValue('123456')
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

    expect(await screen.findByRole('alert')).toHaveTextContent('Ключ шифрования сменился, пока вы вводили данные. Введите ещё раз: «Пароль».')
    await waitFor(() => expect(h.gets()).toBe(2))
    expect(field('Пароль')).toHaveValue('')
    expect(field('Код из письма')).toHaveAttribute('placeholder', 'Сохранено — пусто значит не менять')
    expect(onClose).not.toHaveBeenCalled()
    expect(screen.getByRole('alert')).toBeInTheDocument() // the refetch does not hide why the password is asked again

    await user.type(field('Пароль'), 'hunter2')
    await user.click(screen.getByRole('button', { name: 'Сохранить' }))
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
    expect(await screen.findByRole('alert')).toHaveTextContent('Не получилось зашифровать данные: ключ сервиса не подошёл. Попробуйте ещё раз чуть позже.')
    await waitFor(() => expect(h.gets()).toBe(2))
    expect(h.puts).toHaveLength(0)
    expect(field('Пароль')).toHaveValue('')
    expect(field('Код из письма')).toHaveValue('123456')
  })

  it('a sealed value too long for the key is not sent', async () => {
    const user = userEvent.setup()
    const h = hub('notes', { get: () => json(atCode(k1.key)), put: () => json(signedIn()) })
    sheet(notes)
    await user.type(await screen.findByLabelText('Код из письма'), '123456')
    await user.click(field('Пароль'))
    await user.paste('я'.repeat(160)) // 320 bytes in UTF-8, over the 318 of RSA-OAEP 3072
    await user.click(screen.getByRole('button', { name: 'Сохранить' }))
    expect(await screen.findByText('Слишком длинно для этого поля')).toBeInTheDocument()
    expect(h.puts).toHaveLength(0)
  })

  it.each([
    ['the manifest’s text', 'invalid_code', 'Код не подошёл. Попросите новый.'],
    ['the hub’s own text', 'invalid_credentials', 'Сервис не смог войти с этими данными. Проверьте логин и пароль.'],
    ['the generic text', 'mailbox_full', 'Сервис не принял эти данные. Проверьте их и сохраните ещё раз.'],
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
            note: { ru: 'Код пришёл в письме от Блокнота.', en: 'The code is in the email.' },
            error_text: { ru: 'Этот код уже использован.', en: 'This code was used already.' },
          }),
        ),
    })
    sheet(notes)
    expect(await screen.findByRole('alert')).toHaveTextContent('Этот код уже использован.')
    expect(screen.getByText('Код пришёл в письме от Блокнота.')).toBeInTheDocument()
    expect(screen.queryByText('Введите код из письма.')).toBeNull()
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
      await i18n.changeLanguage('ru')
    }
  })
})

describe('a setup without steps (every module of before)', () => {
  it('is the form it was: every field, plain secrets, the family’s flag', async () => {
    const user = userEvent.setup()
    const h = hub('diary', { get: () => json(diaryState(false)), put: () => json(diaryState(true)) })
    const { qc, onClose } = sheet(diary, 'owner')

    const login = await screen.findByLabelText('Логин')
    const password = field('Пароль')
    expect(screen.queryByText(/^Шаг /)).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Сбросить настройку' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Начать заново' })).toBeNull()
    expect(login).toHaveAttribute('autocomplete', 'off')
    expect(password).toHaveAttribute('type', 'password')
    expect(password).toHaveAttribute('autocomplete', 'new-password')
    for (const a of ['data-1p-ignore', 'data-lpignore', 'data-bwignore']) expect(password).not.toHaveAttribute(a)
    expect(password).not.toHaveAccessibleDescription()

    await user.click(screen.getByRole('button', { name: 'Сохранить' }))
    expect(screen.getAllByText('Заполните это поле')).toHaveLength(2)
    expect(h.puts).toHaveLength(0)

    await user.type(login, 'parent')
    await user.type(password, 'secret')
    await user.click(screen.getByRole('button', { name: 'Сохранить' }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(h.puts[0].values).toEqual({ login: 'parent', password: 'secret' })
    expect(toasts()).toContain('Настройки сохранены')
    expect(qc.getQueryData<FHAccount>(qk.account)?.modules?.[0].configured).toBe(true)
  })
})

// The same steps with the family's setup (setup_scope "account").
const shared: AccountModule = { ...notes, id: 'shared', name: 'Shared', setup_scope: 'account' }

describe('a finished stepped setup', () => {
  it.each([
    ['a personal one', notes, 'Вы вошли. Чтобы что-то поменять, выйдите и настройте заново.', 'Выйти'],
    ['the family’s', shared, 'Сервис настроен. Чтобы что-то поменять, сбросьте настройку и настройте его заново.', 'Сбросить настройку'],
  ])('%s shows no form: a done line and the reset only', async (_why, m, done, reset) => {
    hub(m.id, { get: () => json(signedIn()) })
    sheet(m, 'owner')
    expect(await screen.findByText(done)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: reset })).toBeInTheDocument()
    expect(screen.queryAllByRole('textbox')).toHaveLength(0)
    expect(screen.queryByText(/^Шаг /)).toBeNull()
    for (const name of ['Сохранить', 'Дальше', 'Начать заново']) expect(screen.queryByRole('button', { name })).toBeNull()
  })

  it('with an error, the module wants the step again: its form, and the reset', async () => {
    hub('notes', { get: () => json({ ...atCode(k1.key), configured: true, error: 'invalid_code' }) })
    sheet(notes)
    expect(await screen.findByRole('alert')).toHaveTextContent('Код не подошёл. Попросите новый.')
    expect(screen.getByLabelText('Код из письма')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Выйти' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Начать заново' })).toBeNull()
  })
})

describe('«Начать заново»', () => {
  it('past the first step, clears every field without a question and goes back to the first', async () => {
    const user = userEvent.setup()
    const h = hub('notes', { get: () => json(atCode(k1.key)), put: () => json(atLogin()) })
    const { onClose } = sheet(notes)
    await user.type(await screen.findByLabelText('Код из письма'), '123')
    await user.click(screen.getByRole('button', { name: 'Начать заново' }))
    expect(await screen.findByText('Шаг 1 из 2')).toBeInTheDocument()
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(h.puts).toHaveLength(1)
    expect(h.puts[0].values).toEqual({ login: '', code: '', password: '' })
    expect(field('Почта')).toHaveFocus()
    expect(field('Почта')).not.toHaveAttribute('placeholder')
    expect(screen.queryByRole('button', { name: 'Начать заново' })).toBeNull()
    expect(onClose).not.toHaveBeenCalled()
  })

  it('is not offered on the first step', async () => {
    hub('notes', { get: () => json({ ...atLogin(), error: 'invalid_code' }) })
    sheet(notes)
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Начать заново' })).toBeNull()
  })

  it('needs step-up like every setup write; a cancel keeps the step', async () => {
    const user = userEvent.setup()
    const h = hub('notes', { get: () => json(atCode(k1.key)), put: () => json({ error: 'step_up_required', message: 'confirm it is you' }, 403) })
    sheet(notes)
    await user.click(await screen.findByRole('button', { name: 'Начать заново' }))
    const dialog = await screen.findByRole('dialog', { name: 'Подтвердите, что это вы' })
    expect(dialog).toHaveTextContent('Чтобы начать настройку «Notes» заново, нужен Face ID или Touch ID.')
    await user.click(within(dialog).getByRole('button', { name: 'Отмена' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Подтвердите, что это вы' })).toBeNull())
    expect(h.puts).toHaveLength(1)
    expect(screen.getByText('Шаг 2 из 2')).toBeInTheDocument()
  })
})

describe('the reset: «Выйти» and «Сбросить настройку»', () => {
  it.each([
    [
      'a personal setup signs the person out',
      notes,
      signedIn,
      ['login', 'code', 'password'],
      ['Выйти', 'Выйти из «Notes»?', 'Сервис забудет вас: выйдет из вашей учётной записи и сотрёт ваши данные. Настроить заново можно в любой момент.', 'Вы вышли из «Notes»'],
    ],
    [
      'a family setup is reset for everyone, its form still there',
      diary,
      () => diaryState(true),
      ['login', 'password'],
      ['Сбросить настройку', 'Сбросить настройку «Diary»?', 'Сервис забудет эти настройки и перестанет работать для семьи, пока его не настроят снова.', 'Настройка «Diary» сброшена'],
    ],
  ])('%s: after a confirmation, every field is sent empty', async (_why, m, state, keys, [action, question, text, done]) => {
    const user = userEvent.setup()
    const h = hub(m.id, { get: () => json(state()), put: () => json({ ...state(), configured: false }) })
    const { onClose } = sheet(m, 'owner')
    const reset = await screen.findByRole('button', { name: action })
    if (m === diary) expect(screen.getByLabelText('Логин')).toBeInTheDocument() // a family setup keeps its form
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
    await user.click(await screen.findByRole('button', { name: 'Выйти' }))
    const ask = await screen.findByRole('alertdialog', { name: 'Выйти из «Notes»?' })
    await user.click(within(ask).getByRole('button', { name: 'Отмена' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(h.puts).toHaveLength(0)
  })

  it('asks for step-up in its own words', async () => {
    const user = userEvent.setup()
    hub('diary', { get: () => json(diaryState(true)), put: () => json({ error: 'step_up_required', message: 'confirm it is you' }, 403) })
    sheet(diary, 'owner')
    await user.click(await screen.findByRole('button', { name: 'Сбросить настройку' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Сбросить настройку' }))
    const dialog = await screen.findByRole('dialog', { name: 'Подтвердите, что это вы' })
    expect(dialog).toHaveTextContent('Чтобы сбросить настройку «Diary», нужен Face ID или Touch ID.')
  })
})

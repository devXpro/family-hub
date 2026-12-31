import { configure, dismissToast, i18n, toastStore, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import type { FormDef, FormField } from '@/lib/forms'
import { qk } from '@/lib/queries'
import type { SealKey } from '@/lib/types'
import { FormSheet, type OpenForm } from './FormSheet'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })

// The form sheet against a hub played by a fake fetch: every field type, the autocomplete tokens, the prefill, the
// sealed value (opened here with the module's private key under the FORM label), a refusal at a field, key_expired
// answered once, and the client rule for a field this app does not know.

process.env.TZ = 'Europe/Warsaw'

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
  vi.restoreAllMocks()
  for (const t of toastStore.getSnapshot()) dismissToast(t.id)
})

/** open is the module's side: a sealed value of `field` of form site_login opened with priv under a label. */
async function openWith(value: string, priv: CryptoKey, label: string) {
  const m = /^sealed\.v1\.([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)$/.exec(value)
  if (!m) throw new Error(`not sealed: ${value}`)
  const std = m[2].replace(/-/g, '+').replace(/_/g, '/')
  const ct = Uint8Array.from(atob(std + '='.repeat((4 - (std.length % 4)) % 4)), (c) => c.charCodeAt(0))
  return new TextDecoder().decode(await crypto.subtle.decrypt({ name: 'RSA-OAEP', label: new TextEncoder().encode(label) }, priv, ct))
}
const formLabel = (kid: string, field = 'password', form = 'site_login') => `fh-sealed-form/v1|notes|acc_1|per_1|${form}|${field}|${kid}`

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

const fields = (over: Record<string, Partial<FormField>> = {}): FormField[] =>
  (
    [
      { key: 'site', label: { en: 'Site' }, type: 'text', required: true, autocomplete: 'url', value: 'https://example.com' },
      { key: 'login', label: { en: 'Login' }, type: 'text', required: false, autocomplete: 'username' },
      { key: 'password', label: { en: 'Password' }, type: 'sealed', required: true, autocomplete: 'current-password' },
      { key: 'pin', label: { en: 'PIN' }, type: 'secret', required: false },
      { key: 'when', label: { en: 'When' }, type: 'datetime', required: false, value: '2026-12-12T09:00:00+01:00' },
    ] satisfies FormField[]
  ).map((f) => ({ ...f, ...over[f.key] }))

const formDef = (key: SealKey | null = k1.key, over: Partial<FormDef> = {}): FormDef => ({
  id: 'site_login',
  title: { en: 'Add a login' },
  description: { en: 'The assistant can sign in for you.' },
  submit: { en: 'Add' },
  fields: fields(),
  key,
  notice: 'Changes reach every device.',
  ...over,
})

const GET = '/api/account/modules/notes/forms/site_login'
const opener = (over: Partial<OpenForm['opener']> = {}): OpenForm => ({ module: 'notes', form: 'site_login', title: 'Add', opener: { section: '', row: '', action: 'add', ...over } })

interface Post {
  url: string
  values: Record<string, string>
  body: Record<string, unknown>
  raw: string
  headers: Headers
}

/** hub plays GET (get(n) for the n-th) and POST (post(values, n)) of the form; it keeps what it was sent. */
function hub(answers: { get?: (n: number) => Response; post?: (p: Post, n: number) => Response }) {
  const gets: string[] = []
  const posts: Post[] = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = String(input)
    if (!url.startsWith(GET)) return json({ error: 'not_found', message: 'not found' }, 404)
    if ((init?.method ?? 'GET') === 'GET') {
      gets.push(url)
      return (answers.get ?? (() => json(formDef())))(gets.length)
    }
    const raw = String(init?.body)
    const body = JSON.parse(raw) as { values: Record<string, string> }
    const p: Post = { url, values: body.values, body, raw, headers: new Headers(init?.headers) }
    posts.push(p)
    return (answers.post ?? (() => json({ toast: 'Added' })))(p, posts.length)
  })
  return { gets, posts }
}

function sheet(open: OpenForm | null = opener()) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData<Me>(qk.me, { person: { id: 'per_1', name: 'Alice', role: 'member', superadmin: false }, account: { id: 'acc_1', name: 'Example family' } })
  const onClose = vi.fn()
  const onDone = vi.fn()
  const onGone = vi.fn()
  render(
    <QueryClientProvider client={qc}>
      <FormSheet open={open ?? undefined} onClose={onClose} onDone={onDone} onGone={onGone} />
    </QueryClientProvider>,
  )
  return { qc, onClose, onDone, onGone }
}

const field = (name: string) => screen.getByLabelText(name)
const send = () => screen.getByRole('button', { name: 'Add' })

/** fill types what a person types into the sheet. */
async function fill(user: ReturnType<typeof userEvent.setup>, password = 'hunter2') {
  await screen.findByLabelText('Site')
  await user.type(field('Login'), 'alice')
  await user.type(field('Password'), password)
}

describe('the form sheet', () => {
  it('asks for the form with the ids of the action that opened it, in the language the person reads', async () => {
    const h = hub({})
    sheet(opener({ section: 'today', row: 'r1', action: 'edit' }))
    await screen.findByLabelText('Site')
    expect(h.gets).toEqual([`${GET}?lang=en&section=today&row=r1&action=edit`])
  })

  it('a document action sends only its own id (the empty section and row stay out of the query)', async () => {
    const h = hub({})
    sheet()
    await screen.findByLabelText('Site')
    expect(h.gets).toEqual([`${GET}?lang=en&action=add`])
  })

  it('draws the title, description, notice and every field type, with the prefill and the autocomplete tokens', async () => {
    hub({})
    // The form read before the sheet opened (openForm): its own title from the first frame.
    sheet({ ...opener(), early: { data: formDef(), take: () => undefined } })
    expect(await screen.findByRole('heading', { name: 'Add a login' })).toBeInTheDocument()
    expect(screen.getByText('The assistant can sign in for you.')).toBeInTheDocument()
    expect(screen.getByText('Changes reach every device.')).toBeInTheDocument()

    const site = field('Site')
    expect(site).toHaveAttribute('type', 'text')
    expect(site).toHaveAttribute('autocomplete', 'url')
    expect(site).toHaveValue('https://example.com')
    expect(field('Login')).toHaveAttribute('autocomplete', 'username')
    const password = field('Password')
    expect(password).toHaveAttribute('type', 'password')
    expect(password).toHaveAttribute('autocomplete', 'current-password')
    expect(password).not.toHaveAttribute('data-1p-ignore') // it asked for a password manager's help
    expect(password).toHaveAccessibleDescription('Encrypted right on this device — the hub never sees it.')
    expect(field('PIN')).toHaveAttribute('type', 'password')
    expect(field('PIN')).toHaveAttribute('autocomplete', 'new-password')
    const when = field('When')
    expect(when).toHaveAttribute('type', 'datetime-local')
    expect(when).toHaveAttribute('autocomplete', 'off')
    expect(when).toHaveValue('2026-12-12T09:00') // the prefill, in the person's own time zone (Warsaw here)
    // Required and optional are said in the placeholder, with no pill: a url field shows what one looks like.
    expect(site).toHaveAttribute('placeholder', 'example.com')
    expect(password).toHaveAttribute('placeholder', 'Required')
    expect(field('Login')).toHaveAttribute('placeholder', 'Optional')
    expect(field('PIN')).toHaveAttribute('placeholder', 'Optional')
    expect(screen.queryByText('optional')).toBeNull()
  })

  it('the submit button says what the form says, else "Save"; it waits for the required fields', async () => {
    const user = userEvent.setup()
    hub({ get: () => json(formDef(k1.key, { fields: fields({ site: { value: undefined } }), submit: undefined })) })
    sheet()
    await screen.findByLabelText('Site')
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    await user.type(field('Site'), 'https://example.com')
    expect(save).toBeDisabled() // the sealed password is required too
    await user.type(field('Password'), 'x')
    expect(save).toBeEnabled()
    await user.clear(field('Site'))
    expect(save).toBeDisabled()
  })

  it('sends the typed values: the datetime as RFC 3339 with the offset, the sealed one sealed under the form label', async () => {
    const user = userEvent.setup()
    const h = hub({ post: () => json({ document: { version: 1, sections: [] }, toast: 'Added' }) })
    const { onDone, onClose } = sheet(opener({ section: 'today', row: 'r1', action: 'edit' }))
    await fill(user)
    await user.clear(field('When'))
    await user.type(field('When'), '2026-07-01T07:30')
    await user.click(send())

    await waitFor(() => expect(onDone).toHaveBeenCalledWith({ document: { version: 1, sections: [] }, toast: 'Added' }))
    expect(h.posts).toHaveLength(1)
    const post = h.posts[0]
    // A form about a row asks for the row's page in the answer (`page=1`).
    expect(post.url).toBe(`${GET}?lang=en&page=1`)
    expect(post.headers.get('X-Family-Hub')).toBe('1')
    expect(post.body).toMatchObject({ section: 'today', row: 'r1', action: 'edit' })
    expect(post.values).toMatchObject({ site: 'https://example.com', login: 'alice', pin: '', when: '2026-07-01T07:30:00+02:00' })
    expect(Object.keys(post.values).sort()).toEqual(['login', 'password', 'pin', 'site', 'when'])

    const sealed = post.values.password
    expect(sealed).toMatch(/^sealed\.v1\.k1\.[A-Za-z0-9_-]+$/)
    expect(post.raw).not.toContain('hunter2')
    expect(await openWith(sealed, k1.priv, formLabel('k1'))).toBe('hunter2')
    // Not under the setup label, nor for another form or field: the form label binds all of it.
    await expect(openWith(sealed, k1.priv, 'fh-sealed/v1|notes|acc_1|per_1|password|k1')).rejects.toThrow()
    await expect(openWith(sealed, k1.priv, formLabel('k1', 'password', 'other_form'))).rejects.toThrow()
    await expect(openWith(sealed, k1.priv, formLabel('k1', 'login'))).rejects.toThrow()
    expect(onClose).not.toHaveBeenCalled() // the page closes it with the answer
  })

  it('a required sealed field left empty cannot be sent', async () => {
    const user = userEvent.setup()
    const h = hub({})
    const { onDone } = sheet()
    await screen.findByLabelText('Site')
    await user.type(field('Password'), 'x')
    await user.clear(field('Password'))
    // Required, so it cannot be sent empty; an optional sealed field can.
    expect(send()).toBeDisabled()
    expect(h.posts).toHaveLength(0)
    expect(onDone).not.toHaveBeenCalled()
  })

  it('an optional sealed field left empty goes out as ""', async () => {
    const user = userEvent.setup()
    const h = hub({ get: () => json(formDef(k1.key, { fields: fields({ password: { required: false } }) })) })
    const { onDone } = sheet()
    await screen.findByLabelText('Site')
    await user.click(send())
    await waitFor(() => expect(onDone).toHaveBeenCalled())
    expect(h.posts[0].values.password).toBe('')
  })

  it('sends a form without any sealed field without ever needing a key', async () => {
    const user = userEvent.setup()
    const h = hub({ get: () => json(formDef(null, { fields: fields().filter((f) => f.type === 'text') })) })
    const { onDone } = sheet()
    await screen.findByLabelText('Site')
    await user.click(send())
    await waitFor(() => expect(onDone).toHaveBeenCalled())
    expect(h.posts[0].values).toEqual({ site: 'https://example.com', login: '' })
  })

  it('a field to scan that pins a receiver is a plain text input here, sent as typed', async () => {
    const user = userEvent.setup()
    const scanned = fields({ login: { scan: 'qr', pins: 'receiver', required: true } }).filter((f) => f.type === 'text')
    const h = hub({ get: () => json(formDef(null, { fields: scanned })) })
    const { onDone } = sheet()
    const code = await screen.findByLabelText('Login')
    expect(code).toHaveAttribute('type', 'text')
    expect(code).not.toHaveAttribute('scan')
    expect(code).not.toHaveAttribute('pins')
    expect(screen.queryByText('Update needed')).not.toBeInTheDocument()
    await user.type(code, 'abcd efgh ijkl mnop')
    await user.click(send())
    await waitFor(() => expect(onDone).toHaveBeenCalled())
    expect(h.posts[0].values).toEqual({ site: 'https://example.com', login: 'abcd efgh ijkl mnop' })
  })

  it('a refusal at a field shows the module’s sentence there, keeps the text, empties the sealed field', async () => {
    const user = userEvent.setup()
    const h = hub({ post: () => json({ error: 'form_refused', message: 'That is not a web address.', field: 'site' }, 422) })
    const { onDone, onClose } = sheet()
    await fill(user)
    await user.click(send())

    const site = await screen.findByLabelText('Site')
    // Sealing (RSA-OAEP) runs before the post; under a loaded machine it outlasts waitFor's 1 s default, so the waits here are longer.
    await waitFor(() => expect(site).toHaveAttribute('aria-invalid', 'true'), { timeout: 10_000 })
    expect(site).toHaveAccessibleDescription('That is not a web address.')
    expect(field('Login')).toHaveValue('alice')
    expect(field('Password')).toHaveValue('') // the plaintext left the form with the send
    expect(field('Password')).not.toHaveAttribute('aria-invalid')
    expect(onDone).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()
    expect(h.posts).toHaveLength(1)
    // The refusal moves the keyboard to its field one frame later (focusField's requestAnimationFrame). Typing before
    // that frame lets the focus jump to «Site» in the middle of the word: the password stays short of «again» or empty,
    // the form is not ready, and the second click sends nothing. A person never types within that frame; wait for it.
    await waitFor(() => expect(site).toHaveFocus(), { timeout: 10_000 })
    // The person types it again and sends again; the refusal is gone with the next send.
    await user.type(field('Password'), 'again')
    expect(field('Password')).toHaveValue('again')
    await user.click(send())
    await waitFor(() => expect(h.posts).toHaveLength(2), { timeout: 10_000 })
  }, 30_000)

  it('a refusal without a field, or at a field this form does not have, shows above the fields', async () => {
    const user = userEvent.setup()
    hub({ post: (_p, n) => json({ error: 'form_refused', message: n === 1 ? 'Try later.' : 'Not here.', ...(n === 2 && { field: 'nope' }) }, 422) })
    sheet()
    await fill(user)
    await user.click(send())
    expect(await screen.findByRole('alert')).toHaveTextContent('Try later.')
    expect(field('Site')).not.toHaveAttribute('aria-invalid')
    await user.type(field('Password'), 'again')
    await user.click(send())
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('Not here.'))
  })

  it('key_expired: reads the form again for the new key, seals to it and sends once more, with nothing typed again', async () => {
    const user = userEvent.setup()
    const h = hub({
      get: (n) => json(formDef(n === 1 ? k1.key : k2.key)),
      post: (_p, n) => (n === 1 ? json({ error: 'form_refused', message: 'The form expired. Send it again.', field: 'password', code: 'key_expired' }, 422) : json({ toast: 'Added' })),
    })
    const { onDone } = sheet()
    await fill(user)
    await user.click(send())

    await waitFor(() => expect(onDone).toHaveBeenCalledWith({ toast: 'Added' }))
    expect(h.gets).toHaveLength(2)
    expect(h.posts).toHaveLength(2)
    expect(h.posts[0].values.password).toMatch(/^sealed\.v1\.k1\./)
    expect(h.posts[1].values.password).toMatch(/^sealed\.v1\.k2\./)
    expect(await openWith(h.posts[1].values.password, k2.priv, formLabel('k2'))).toBe('hunter2')
    expect(h.posts[1].values).toMatchObject({ site: 'https://example.com', login: 'alice' })
    expect(h.posts[1].raw).not.toContain('hunter2')
  })

  it('key_expired twice: it stops after one resend and shows the module’s sentence at the field', async () => {
    const user = userEvent.setup()
    const h = hub({
      get: (n) => json(formDef(n === 1 ? k1.key : k2.key)),
      post: () => json({ error: 'form_refused', message: 'The form expired. Send it again.', field: 'password', code: 'key_expired' }, 422),
    })
    const { onDone } = sheet()
    await fill(user)
    await user.click(send())

    await waitFor(() => expect(field('Password')).toHaveAttribute('aria-invalid', 'true'))
    expect(field('Password')).toHaveAccessibleDescription('The form expired. Send it again.')
    expect(h.posts).toHaveLength(2)
    expect(h.gets).toHaveLength(2)
    expect(field('Password')).toHaveValue('')
    expect(onDone).not.toHaveBeenCalled()
  })

  it('a key a browser must not encrypt to: nothing is sent', async () => {
    const user = userEvent.setup()
    const h = hub({ get: () => json(formDef(weak.key)) })
    const { onDone } = sheet()
    await fill(user)
    await user.click(send())
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't encrypt this")
    expect(h.posts).toHaveLength(0)
    expect(onDone).not.toHaveBeenCalled()
  })

  it('no key at all for a sealed field: nothing is sent', async () => {
    const user = userEvent.setup()
    const h = hub({ get: () => json(formDef(null)) })
    sheet()
    await fill(user)
    await user.click(send())
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't encrypt this")
    expect(h.posts).toHaveLength(0)
  })

  it('a sealed value too long for the key is not sent', async () => {
    const user = userEvent.setup()
    const h = hub({})
    sheet()
    await screen.findByLabelText('Site')
    await user.click(field('Password'))
    await user.paste('a'.repeat(319))
    await user.click(send())
    expect(await screen.findByText('Too long for this field')).toBeInTheDocument()
    expect(h.posts).toHaveLength(0)
  })

  it('a module that is gone or switched off meanwhile: the words of the hub, the page reads its tab again, the sheet closes', async () => {
    const user = userEvent.setup()
    hub({ post: () => json({ error: 'module_off', message: 'off' }, 403) })
    const { onGone, onClose } = sheet()
    await fill(user)
    await user.click(send())
    await waitFor(() => expect(onGone).toHaveBeenCalledOnce())
    expect(onClose).toHaveBeenCalledOnce()
    expect(toastStore.getSnapshot().map((t) => t.text).join(' ')).toMatch(/switched off/i)
  })

  it('any other error is the hub’s words in a toast and the form stays', async () => {
    const user = userEvent.setup()
    hub({ post: () => json({ error: 'upstream', message: 'the module did not answer' }, 502) })
    const { onGone, onClose } = sheet()
    await fill(user)
    await user.click(send())
    await waitFor(() => expect(toastStore.getSnapshot().map((t) => t.text)).toContain("The service didn't answer. Try later."))
    expect(onGone).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()
    expect(field('Login')).toHaveValue('alice')
  })

  it('a module that will not open the form (422 on GET): its sentence, no form, nothing to send', async () => {
    const h = hub({ get: () => json({ error: 'form_refused', message: 'This note no longer exists.', field: 'text' }, 422) })
    sheet()
    expect(await screen.findByText('This note no longer exists.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Site')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Add' })).toBeNull()
    expect(h.posts).toHaveLength(0)
  })

  it('says why the form did not load, with a retry', async () => {
    const user = userEvent.setup()
    const h = hub({ get: (n) => (n === 1 ? json({ error: 'upstream', message: 'down' }, 502) : json(formDef())) })
    sheet()
    expect(await screen.findByText("The service didn't answer. Try later.")).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByLabelText('Site')).toBeInTheDocument()
    expect(h.gets).toHaveLength(2)
  })

  it('shows nothing and asks for nothing while no form is open', () => {
    const h = hub({})
    sheet(null)
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(h.gets).toHaveLength(0)
  })
})

describe('the client rule: a field this app does not know', () => {
  it.each([
    ['an unknown type', { when: { type: 'color' } }],
    ['a seal this app has never heard of', { password: { seal: 'hpke' } }],
  ])('%s: nothing is drawn, "Update needed", nothing is sent', async (_name, over) => {
    const h = hub({ get: () => json(formDef(k1.key, { fields: fields(over) })) })
    const { onDone } = sheet()
    expect(await screen.findByRole('alert')).toHaveTextContent('Update needed: reload the page')
    expect(screen.queryByLabelText('Site')).toBeNull()
    expect(screen.queryByLabelText('Password')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Add' })).toBeNull()
    expect(within(screen.getByRole('dialog')).queryAllByRole('textbox')).toHaveLength(0)
    expect(h.posts).toHaveLength(0)
    expect(onDone).not.toHaveBeenCalled()
  })

  it('a field sealed to the device is the app’s: "Use the Family Hub app on your iPhone", nothing drawn, nothing sent', async () => {
    const h = hub({ get: () => json(formDef(null, { fields: fields({ password: { seal: 'device' } }) })) })
    const { onDone } = sheet()
    expect(await screen.findByRole('alert')).toHaveTextContent('Use the Family Hub app on your iPhone')
    expect(screen.queryByText('Update needed: reload the page')).toBeNull()
    expect(screen.queryByLabelText('Site')).toBeNull()
    expect(screen.queryByLabelText('Password')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Add' })).toBeNull()
    expect(within(screen.getByRole('dialog')).queryAllByRole('textbox')).toHaveLength(0)
    expect(h.posts).toHaveLength(0)
    expect(onDone).not.toHaveBeenCalled()
  })

  it('a field of an unknown type next to one sealed to the device is still "Update needed"', async () => {
    hub({ get: () => json(formDef(null, { fields: fields({ password: { seal: 'device' }, when: { type: 'color' } }) })) })
    sheet()
    expect(await screen.findByRole('alert')).toHaveTextContent('Update needed: reload the page')
  })

  it('a seal of "module" is the sealed field it always was', async () => {
    hub({ get: () => json(formDef(k1.key, { fields: fields({ password: { seal: 'module' } }) })) })
    sheet()
    expect(await screen.findByLabelText('Password')).toHaveAttribute('type', 'password')
    expect(screen.queryByText('Update needed: reload the page')).toBeNull()
  })
})

describe('the newer field types', () => {
  const newFields = (): FormField[] => [
    { key: 'emoji', label: { en: 'Icon' }, type: 'emoji', required: false, value: '🎢' },
    { key: 'title', label: { en: 'Title' }, type: 'text', required: true, value: 'Trip' },
    { key: 'notes', label: { en: 'Text' }, type: 'textarea', required: false, value: 'Line one\nLine two' },
    {
      key: 'who',
      label: { en: 'Who for' },
      type: 'people',
      required: true,
      value: 'alice,carlos',
      options: [
        { id: 'alice', label: 'You', initial: 'Y', me: true },
        { id: 'bella', label: 'Bella' },
        { id: 'carlos', label: 'Carlos' },
      ],
    },
    {
      key: 'alert',
      label: { en: 'How to remind' },
      type: 'choice',
      required: true,
      value: 'call',
      options: [
        { id: 'call', label: 'Call', emoji: '📞' },
        { id: 'none', label: 'List only' },
      ],
    },
    {
      key: 'kind',
      label: { en: 'Kind' },
      type: 'choice',
      required: false,
      options: ['home', 'school', 'trip', 'other'].map((id) => ({ id, label: id })),
    },
  ]
  const def = (over: Partial<FormDef> = {}): FormDef => ({
    id: 'site_login',
    title: { en: 'Edit' },
    submit: { en: 'Save' },
    fields: newFields(),
    ...over,
  })

  it('draws the emoji tile beside the title, then the textarea, the people chips and the choices, all prefilled', async () => {
    hub({ get: () => json(def()) })
    sheet()
    const tile = await screen.findByLabelText('Icon')
    const title = field('Title')
    expect(tile).toHaveValue('🎢')
    expect(title).toHaveValue('Trip')
    // Side by side: the same row of the layout holds both.
    expect(tile.closest('.flex.items-center')).toBe(title.closest('.flex.items-center'))
    // The title field has no label of its own beside the tile: its name is the input's, and its placeholder.
    expect(title).toHaveAccessibleName('Title')
    expect(title).toHaveAttribute('placeholder', 'Title')
    const notes = field('Text')
    expect(notes.tagName).toBe('TEXTAREA')
    expect(notes).toHaveValue('Line one\nLine two')
    const who = screen.getByRole('group', { name: 'Who for' })
    expect(within(who).getByRole('button', { name: /You/ })).toHaveAttribute('aria-pressed', 'true')
    expect(within(who).getByRole('button', { name: /Bella/ })).toHaveAttribute('aria-pressed', 'false')
    expect(within(who).getByRole('button', { name: /Carlos/ })).toHaveAttribute('aria-pressed', 'true')
    // Two options: a segmented control; four: a list.
    const alert = screen.getByRole('radiogroup', { name: 'How to remind' })
    expect(within(alert).getByRole('radio', { name: '📞 Call' })).toHaveAttribute('aria-checked', 'true')
    expect(within(alert).getByRole('radio', { name: 'List only' })).toHaveAttribute('aria-checked', 'false')
    const kind = field('Kind')
    expect(kind.tagName).toBe('SELECT')
    expect(within(kind).getAllByRole('option').map((o) => o.textContent)).toEqual(['—', 'home', 'school', 'trip', 'other'])
  })

  it('keeps one emoji of what is typed, and never a letter', async () => {
    const user = userEvent.setup()
    hub({ get: () => json(def()) })
    sheet()
    const tile = await screen.findByLabelText('Icon')
    await user.clear(tile)
    expect(tile).toHaveValue('')
    await user.type(tile, 'abc')
    expect(tile).toHaveValue('')
    // An emoji keyboard (or a paste) puts a whole emoji in: the field keeps the last one.
    await user.click(tile)
    await user.paste('ab🎟️c')
    expect(tile).toHaveValue('🎟️')
    await user.click(tile)
    await user.paste('🧺')
    expect(tile).toHaveValue('🧺')
  })

  it('sends the people as ids joined by a comma in the options’ order, the choices and the text with its line breaks', async () => {
    const user = userEvent.setup()
    const h = hub({ get: () => json(def()), post: () => json({ toast: 'Saved' }) })
    const { onDone } = sheet()
    await screen.findByLabelText('Icon')
    const who = screen.getByRole('group', { name: 'Who for' })
    await user.click(within(who).getByRole('button', { name: /Bella/ }))
    await user.click(within(who).getByRole('button', { name: /You/ }))
    await user.click(screen.getByRole('radio', { name: 'List only' }))
    await user.selectOptions(field('Kind'), 'trip')
    await user.type(field('Text'), '!')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(onDone).toHaveBeenCalled())
    expect(h.posts[0].values).toEqual({ emoji: '🎢', title: 'Trip', notes: 'Line one\nLine two!', who: 'bella,carlos', alert: 'none', kind: 'trip' })
  })

  it('a required people field needs at least one person', async () => {
    const user = userEvent.setup()
    hub({ get: () => json(def()) })
    sheet()
    await screen.findByLabelText('Icon')
    const who = screen.getByRole('group', { name: 'Who for' })
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toBeEnabled()
    await user.click(within(who).getByRole('button', { name: /You/ }))
    await user.click(within(who).getByRole('button', { name: /Carlos/ }))
    expect(save).toBeDisabled()
  })

  it('without an emoji field in front of the title the fields are drawn one after another', async () => {
    hub({ get: () => json(def({ fields: newFields().slice(1) })) })
    sheet()
    const title = await screen.findByLabelText('Title')
    expect(title.closest('.flex.items-center')?.querySelector('input[aria-label]')).toBeNull()
    expect(screen.queryByLabelText('Icon')).toBeNull()
  })

  it('a refusal at a people field is shown at it', async () => {
    const user = userEvent.setup()
    hub({
      get: () => json(def()),
      post: () => json({ error: 'form_refused', message: 'Pick someone else.', field: 'who' }, 422),
    })
    sheet()
    await screen.findByLabelText('Icon')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Pick someone else.')).toBeInTheDocument()
  })
})

describe('the sheet’s header', () => {
  it('is final from the first frame: a late form shows the card of bars and an inactive ✓, then its fields', async () => {
    let release: (r: Response) => void = () => undefined
    vi.spyOn(globalThis, 'fetch').mockImplementation(() => new Promise<Response>((r) => (release = r)))
    sheet()
    const title = await screen.findByRole('heading', { name: 'Add' })
    expect(within(title.parentElement as HTMLElement).getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(document.querySelectorAll('.fh-skeleton').length).toBeGreaterThan(0)
    release(json(formDef()))
    expect(await screen.findByLabelText('Site', {}, { timeout: 2000 })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Add' })).toBeInTheDocument()
  })

  it('has Cancel on the left, the title, and the submit word on the right; no close cross and no bottom button', async () => {
    const user = userEvent.setup()
    hub({})
    const { onClose } = sheet()
    // A form that comes after the sheet opened keeps the action's title: the bar never changes its words.
    await screen.findByLabelText('Site')
    const title = screen.getByRole('heading', { name: 'Add' })
    const bar = title.parentElement as HTMLElement
    expect(within(bar).getByRole('button', { name: 'Cancel' })).toBeInTheDocument()
    const add = within(bar).getByRole('button', { name: 'Add' })
    expect(add).toBeDisabled()
    expect(add).toHaveAttribute('form', 'module-form')
    expect(screen.queryByRole('button', { name: 'Close' })).toBeNull()
    expect(screen.getAllByRole('button', { name: 'Add' })).toHaveLength(1)
    await user.click(within(bar).getByRole('button', { name: 'Cancel' }))
    expect(onClose).toHaveBeenCalled()
  })
})


describe('help, errors and the card', () => {
  const withHelp = (): FormDef =>
    formDef(k1.key, {
      fields: [
        { key: 'site', label: { en: 'Site' }, type: 'text', required: true, autocomplete: 'url', help: { en: 'The address, without https.' } },
        { key: 'name', label: { en: 'Short name' }, type: 'text', required: false, help: { en: 'What assistants call it.', pl: 'Tak to nazywają.' } },
        {
          key: 'who',
          label: { en: 'Who' },
          type: 'people',
          required: false,
          options: [
            { id: 'alice', label: 'Alice', color: 1 },
            { id: 'bella', label: 'Bella' },
          ],
        },
      ],
    })

  it('draws the field’s help under its input and gives it to assistive tech as the description', async () => {
    hub({ get: () => json(withHelp()) })
    sheet()
    const name = await screen.findByLabelText('Short name')
    expect(screen.getByText('What assistants call it.')).toBeInTheDocument()
    expect(name).toHaveAccessibleDescription('What assistants call it.')
    expect(field('Site')).toHaveAccessibleDescription('The address, without https.')
  })

  it('draws the rows of one card, the label above the input with no box of its own', async () => {
    hub({ get: () => json(withHelp()) })
    sheet()
    const site = await screen.findByLabelText('Site')
    expect(site.className).toContain('bg-transparent')
    const row = site.closest('[data-field="site"]') as HTMLElement
    expect(row.className).toContain('min-h-16')
    // Both rows share the card.
    expect(row.parentElement).toBe((field('Short name').closest('[data-field]') as HTMLElement).parentElement)
    expect(row.parentElement?.className).toContain('rounded-lg')
  })

  it('takes the hub’s colour for a person of a people field', async () => {
    hub({ get: () => json(withHelp()) })
    sheet()
    const who = await screen.findByRole('group', { name: 'Who' })
    const circles = who.querySelectorAll<HTMLElement>('[data-person-circle]')
    expect(circles[0].style.getPropertyValue('--person-light')).toBe('#AF52DE')
    expect(circles[0].style.getPropertyValue('--person-dark-solid')).toBe('#7F57AD')
  })

  it('a refusal at a field announces it, with its icon, and moves the keyboard to that field', async () => {
    const user = userEvent.setup()
    hub({ get: () => json(withHelp()), post: () => json({ error: 'form_refused', message: 'That is not a web address.', field: 'site' }, 422) })
    sheet()
    await user.type(await screen.findByLabelText('Site'), 'nope')
    await user.click(field('Short name'))
    await user.click(screen.getByRole('button', { name: 'Add' }))
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('That is not a web address.')
    expect(alert.querySelector('svg')).not.toBeNull()
    await waitFor(() => expect(field('Site')).toHaveFocus())
    expect(field('Site')).toHaveAccessibleDescription('That is not a web address.')
    // The error replaces the help.
    expect(screen.queryByText('The address, without https.')).toBeNull()
  })
})

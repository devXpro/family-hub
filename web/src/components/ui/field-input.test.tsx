import { configure, i18n } from '@devxpro/mcp-gatekeeper-ui'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { useState } from 'react'
import { beforeAll, describe, expect, it } from 'vitest'
import autocomplete from '../../../../docs/snippets/autocomplete.json'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { FieldInput, UpdateNeeded } from './field-input'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})

function Input({ field }: { field: { type: string; autocomplete?: string } }) {
  const [value, setValue] = useState('')
  return <FieldInput field={field} label="Field" value={value} onChange={setValue} />
}

describe('FieldInput', () => {
  it('draws text, secret, sealed and datetime fields as the inputs they are', () => {
    const types = Object.fromEntries(
      ['text', 'secret', 'sealed', 'datetime'].map((type) => {
        const { unmount } = render(<Input field={{ type }} />)
        const t = screen.getByLabelText('Field').getAttribute('type')
        unmount()
        return [type, t]
      }),
    )
    expect(types).toEqual({ text: 'text', secret: 'password', sealed: 'password', datetime: 'datetime-local' })
  })

  it('reports what is typed', async () => {
    const user = userEvent.setup()
    render(<Input field={{ type: 'text' }} />)
    await user.type(screen.getByLabelText('Field'), 'abc')
    expect(screen.getByLabelText('Field')).toHaveValue('abc')
  })

  it('without a token keeps the browser out: off, or a new password for a secret; password managers skip a sealed field', () => {
    const attrs = (type: string) => {
      const { unmount } = render(<Input field={{ type }} />)
      const el = screen.getByLabelText('Field')
      const out = { auto: el.getAttribute('autocomplete'), ignore: el.hasAttribute('data-1p-ignore'), lp: el.getAttribute('data-lpignore'), bw: el.hasAttribute('data-bwignore') }
      unmount()
      return out
    }
    expect(attrs('text')).toEqual({ auto: 'off', ignore: false, lp: null, bw: false })
    expect(attrs('datetime')).toEqual({ auto: 'off', ignore: false, lp: null, bw: false })
    expect(attrs('secret')).toEqual({ auto: 'new-password', ignore: false, lp: null, bw: false })
    expect(attrs('sealed')).toEqual({ auto: 'off', ignore: true, lp: 'true', bw: true })
  })

  it('puts every token of docs/snippets/autocomplete.json on the input as it is', () => {
    const tokens = Object.keys(autocomplete.tokens)
    expect(tokens.length).toBeGreaterThan(10)
    for (const token of tokens) {
      const type = token.endsWith('password') ? 'sealed' : 'text'
      const { unmount } = render(<Input field={{ type, autocomplete: token }} />)
      expect(screen.getByLabelText('Field'), token).toHaveAttribute('autocomplete', token)
      unmount()
    }
  })

  it('a sealed field that names a token lets the password manager help: its opt-outs are gone', () => {
    render(<Input field={{ type: 'sealed', autocomplete: 'current-password' }} />)
    const el = screen.getByLabelText('Field')
    expect(el).toHaveAttribute('autocomplete', 'current-password')
    expect(el).not.toHaveAttribute('data-1p-ignore')
    expect(el).not.toHaveAttribute('data-lpignore')
    expect(el).not.toHaveAttribute('data-bwignore')
  })
})

describe('UpdateNeeded', () => {
  it('asks for a reload', () => {
    render(<UpdateNeeded />)
    expect(screen.getByRole('alert')).toHaveTextContent('Update needed: reload the page')
  })
})

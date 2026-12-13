import { configure, i18n } from '@devxpro/mcp-gatekeeper-ui'
import { render, screen } from '@testing-library/react'
import { HouseHeart } from 'lucide-react'
import { beforeAll, describe, expect, it } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { PeopleBlock, PeopleChips, PersonToggle } from './people'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})

// A name a module sends with nothing visible in it (zero-width characters) is drawn as "Unnamed", never as an empty
// chip; a name with something visible is drawn as it is.

const blank = { id: 'p_blank', name: '​⁠' }
const bob = { id: 'p_bob', name: 'Bob' }

describe('people with a name that shows nothing', () => {
  it('the chips of a row say "Unnamed"', () => {
    render(<PeopleChips people={[bob, blank]} />)
    expect(screen.getByTestId('people-chips')).toHaveTextContent('Bob')
    expect(screen.getByTestId('people-chips')).toHaveTextContent('Unnamed')
  })

  it('the stacked chips name "Unnamed" in their title', () => {
    render(<PeopleChips people={[bob, blank, { id: 'p_dana', name: 'Dana' }]} />)
    expect(screen.getByTestId('people-chips')).toHaveAttribute('title', 'Bob, Unnamed, Dana')
  })

  it('the people block of a page says "Unnamed"', () => {
    render(<PeopleBlock people={[blank]} />)
    expect(screen.getByText('Unnamed')).toBeInTheDocument()
  })

  it('a person of a form field says "Unnamed"', () => {
    render(<PersonToggle person={blank} selected={false} onToggle={() => undefined} />)
    expect(screen.getByRole('button', { name: 'Unnamed' })).toBeInTheDocument()
  })
})

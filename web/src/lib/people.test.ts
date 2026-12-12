import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { fnv1a32, initialOf, orderedPeople, PEOPLE_PALETTE, personColorIndex } from './people'

describe('the people palette', () => {
  it('has the contract palette in its order', () => {
    expect(PEOPLE_PALETTE.map((c) => `${c.light}/${c.dark}`)).toEqual([
      '#007AFF/#0A84FF',
      '#AF52DE/#BF5AF2',
      '#FF9500/#FF9F0A',
      '#FF2D55/#FF375F',
      '#30B0C7/#40C8E0',
      '#34C759/#30D158',
      '#5856D6/#5E5CE6',
      '#A2845E/#AC8E68',
    ])
  })

  it.each([
    ['alice', 0x872213e7, 7],
    ['bella', 0xac4d2e1b, 3],
    ['carlos', 0x34c306e1, 1],
    ['dana', 0xdca902eb, 3],
    ['p_01HZX3', 0x909ced88, 0],
    ['Олег', 0x33118b34, 4],
  ])('%s hashes to %i and takes colour %i', (id, hash, index) => {
    expect(fnv1a32(id)).toBe(hash)
    expect(personColorIndex(id)).toBe(index)
  })
})

describe('initials and order', () => {
  it('takes the own initial, else the first grapheme of the name, upper-cased', () => {
    expect(initialOf({ name: 'alice' })).toBe('A')
    expect(initialOf({ name: 'Олег' })).toBe('О')
    expect(initialOf({ name: 'Alice', initial: 'x' })).toBe('X')
    expect(initialOf({ name: '👨‍👩‍👧 Family' })).toBe('👨‍👩‍👧')
  })

  it('puts the viewer first and keeps the rest in order', () => {
    expect(orderedPeople([{ id: 'a' }, { id: 'b', me: true }, { id: 'c' }]).map((p) => p.id)).toEqual(['b', 'a', 'c'])
  })
})

describe('the palette snippet', () => {
  // docs/snippets/people-palette.json is written from contract.PeoplePalette: the same colours and vectors.
  const file = JSON.parse(readFileSync(resolve(process.cwd(), '../docs/snippets/people-palette.json'), 'utf8')) as {
    palette: { light: string; dark: string }[]
    vectors: { id: string; fnv1a32: string; index: number }[]
  }

  it('has the contract palette', () => {
    expect(PEOPLE_PALETTE.map((c) => `${c.light}/${c.dark}`.toUpperCase())).toEqual(
      file.palette.map((c) => `${c.light}/${c.dark}`.toUpperCase()),
    )
  })

  it.each(file.vectors.map((v) => [v.id, Number(v.fnv1a32), v.index] as const))('%s matches the snippet', (id, hash, index) => {
    expect(fnv1a32(id)).toBe(hash)
    expect(personColorIndex(id)).toBe(index)
  })
})

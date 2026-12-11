import { describe, expect, it } from 'vitest'
import { connect } from './App'

describe('the hub\'s /connect slots', () => {
  it('folds each card and its connect block, which a returning connect flow opens (?connected#<id>)', () => {
    expect(connect.collapsible).toBe(true)
    expect(connect.collapsibleConnect).toBe(true)
  })
})

import { describe, expect, it } from 'vitest'
import { connect, consent } from './App'
import { bundleResourceName, useBundleDescription, useBundleExtra } from './lib/bundle'

describe('the hub\'s /connect slots', () => {
  it('folds each card and its connect block, which a returning connect flow opens (?connected#<id>)', () => {
    expect(connect.collapsible).toBe(true)
    expect(connect.collapsibleConnect).toBe(true)
  })

  it('has the bundle card from a hook, and names its connections, with no plain `extra`', () => {
    expect(connect.useExtra).toBe(useBundleExtra)
    expect(connect.resourceName).toBe(bundleResourceName)
    expect(connect.extra).toBeUndefined()
  })

  it('words the bundle\'s consent itself', () => {
    expect(consent.Description).toBe(useBundleDescription)
  })
})

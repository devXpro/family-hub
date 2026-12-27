import { describe, expect, it } from 'vitest'
import { readAppLinks } from './applinks'

const page = (head: string) => new DOMParser().parseFromString(`<!doctype html><html><head>${head}</head><body></body></html>`, 'text/html')

describe('readAppLinks', () => {
  it('reads both settings from the meta tags the hub writes', () => {
    const doc = page(
      '<meta name="fh-app-scheme" content="familyhub" /><meta name="fh-app-store-url" content="https://apps.apple.com/us/app/family-hub-ai/id1234567890?l=en&amp;mt=8" /><meta name="apple-itunes-app" content="app-id=1234567890" />',
    )
    expect(readAppLinks(doc)).toEqual({ scheme: 'familyhub', appStoreUrl: 'https://apps.apple.com/us/app/family-hub-ai/id1234567890?l=en&mt=8' })
  })

  it('passes a part alone: a TestFlight-only app has a scheme and no store page', () => {
    expect(readAppLinks(page('<meta name="fh-app-scheme" content="familyhub" />'))).toEqual({ scheme: 'familyhub' })
    expect(readAppLinks(page('<meta name="fh-app-store-url" content="https://apps.apple.com/app/id42" />'))).toEqual({
      appStoreUrl: 'https://apps.apple.com/app/id42',
    })
  })

  it('passes the app name for the hint, and a name alone offers nothing', () => {
    expect(readAppLinks(page('<meta name="fh-app-scheme" content="familyhub" /><meta name="fh-app-name" content="Family Hub AI" />'))).toEqual({
      scheme: 'familyhub',
      name: 'Family Hub AI',
    })
    expect(readAppLinks(page('<meta name="fh-app-name" content="Family Hub AI" />'))).toBeUndefined()
  })

  it('says the app runs on Android too only with the tag and a scheme', () => {
    expect(readAppLinks(page('<meta name="fh-app-scheme" content="familyhub" /><meta name="fh-app-android" content="on" />'))).toEqual({
      scheme: 'familyhub',
      android: true,
    })
    expect(readAppLinks(page('<meta name="fh-app-scheme" content="familyhub" /><meta name="fh-app-android" content="off" />'))).toEqual({
      scheme: 'familyhub',
    })
    expect(
      readAppLinks(page('<meta name="fh-app-store-url" content="https://apps.apple.com/app/id42" /><meta name="fh-app-android" content="on" />')),
    ).toEqual({ appStoreUrl: 'https://apps.apple.com/app/id42' })
    expect(readAppLinks(page('<meta name="fh-app-android" content="on" />'))).toBeUndefined()
  })

  it('passes nothing without a tag or with an empty one (the mock build, a hub without the app)', () => {
    expect(readAppLinks(page(''))).toBeUndefined()
    expect(readAppLinks(page('<meta name="fh-app-scheme" content="  " /><meta name="fh-app-store-url" content="" />'))).toBeUndefined()
  })
})

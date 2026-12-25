import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import * as lucide from 'lucide-react'
import { describe, expect, it } from 'vitest'
import {
  actionKind,
  attentionTone,
  footerOf,
  isStatusRow,
  knownBlocks,
  livePath,
  metaParts,
  opensDirectly,
  searchOf,
  stepsOf,
  TAB_ICONS,
  TAB_TINTS,
} from './tabs'
import { qrPath } from './tabui'

// The contract elements of the UI build (docs/CONTRACT.md "Tabs"; family-hub-browser UI0 §1 and §3).

describe('the new symbols', () => {
  it('draws each with the lucide icon of the contract', () => {
    const expected: Record<string, string> = {
      globe: 'Globe',
      screen: 'Monitor',
      power: 'Power',
      moon: 'Moon',
      download: 'Download',
      share: 'Share',
      copy: 'Copy',
      file: 'File',
      'file-pdf': 'FileText',
      'file-image': 'FileImage',
      'file-archive': 'FileArchive',
      'file-sheet': 'FileSpreadsheet',
      'file-doc': 'FileText',
      'file-text': 'FileText',
      'file-audio': 'FileAudio',
      'file-video': 'FileVideo',
    }
    for (const [name, icon] of Object.entries(expected)) expect(TAB_ICONS[name], name).toBe((lucide as unknown as Record<string, unknown>)[icon])
    expect(TAB_ICONS.window).toBeUndefined()
  })

  it('has the file tints of the contract, and the snippet’s when it has them', () => {
    expect(TAB_TINTS['file-pdf']).toEqual({ light: '#FF3B30', dark: '#FF453A' })
    expect(TAB_TINTS['file-archive']).toEqual({ light: '#A2845E', dark: '#AC8E68' })
    expect(Object.keys(TAB_TINTS).sort()).toEqual(['file', 'file-archive', 'file-audio', 'file-doc', 'file-image', 'file-pdf', 'file-sheet', 'file-text', 'file-video'])
    // docs/snippets/tab-icons.json gains `tint` with the hub's contract change; every tint it names is this app's too.
    const file = JSON.parse(readFileSync(resolve(process.cwd(), '../docs/snippets/tab-icons.json'), 'utf8')) as { icons: Record<string, { tint?: { light: string; dark: string } }> }
    for (const [name, icon] of Object.entries(file.icons)) if (icon.tint) expect(TAB_TINTS[name], name).toEqual(icon.tint)
  })
})

describe('action kinds', () => {
  it('tells copy, url, live, form and a plain post apart', () => {
    expect(actionKind({ id: 'a', title: 'A', copy: 'text' })).toBe('copy')
    expect(actionKind({ id: 'a', title: 'A', url: 'https://example.net/' })).toBe('url')
    expect(actionKind({ id: 'a', title: 'A', live: 'l-0123456789abcdef' })).toBe('live')
    expect(actionKind({ id: 'a', title: 'A', form: 'f' })).toBe('form')
    expect(actionKind({ id: 'a', title: 'A' })).toBe('post')
  })

  it('opens a live session only by the hub’s own route, for an id of the contract’s shape (R12)', () => {
    expect(livePath('browser', 'l-0123456789abcdef')).toBe('/live/browser/l-0123456789abcdef')
    expect(livePath('browser', '../admin')).toBeUndefined()
    expect(livePath('browser', 'l-0123456789ABCDEF')).toBeUndefined()
    expect(livePath('browser', 'https://example.net/l-0123456789abcdef')).toBeUndefined()
    expect(livePath('browser', undefined)).toBeUndefined()
  })
})

describe('R9: links that open without the host sheet', () => {
  const origin = 'https://hub.example.net'
  it('opens the module’s own public files on the hub at once', () => {
    expect(opensDirectly('https://hub.example.net/api/browser/public/f/T0k3n/tickets.pdf', 'browser', origin)).toBe(true)
  })
  it.each([
    ['another module’s public path', 'https://hub.example.net/api/vault/public/f/x'],
    ['the prefix alone', 'https://hub.example.net/api/browser/public/'],
    ['a look-alike prefix', 'https://hub.example.net/api/browser/publicity/x'],
    ['a dot segment out of the prefix', 'https://hub.example.net/api/browser/public/../../admin/x'],
    ['an encoded dot segment', 'https://hub.example.net/api/browser/public/%2e%2e/%2e%2e/admin'],
    ['another origin', 'https://evil.example.net/api/browser/public/f/x'],
    ['another port', 'https://hub.example.net:8443/api/browser/public/f/x'],
    ['http', 'http://hub.example.net/api/browser/public/f/x'],
    ['credentials', 'https://user:pw@hub.example.net/api/browser/public/f/x'],
    ['no URL', 'not a url'],
  ])('asks first for %s', (_, url) => {
    expect(opensDirectly(url, 'browser', origin)).toBe(false)
  })
})

describe('sections, blocks and meta lines', () => {
  it('reads the search as its placeholder, or the hub’s word, or off', () => {
    expect(searchOf({ search: 'Search files' }, 'Search')).toBe('Search files')
    expect(searchOf({ search: true }, 'Search')).toBe('Search')
    expect(searchOf({ search: false }, 'Search')).toBeUndefined()
    expect(searchOf({ search: '' }, 'Search')).toBeUndefined()
    expect(searchOf({}, 'Search')).toBeUndefined()
  })

  it('takes the phone’s footer and steps on a phone only, else the element’s own', () => {
    const s = { footer: 'Scan it.', phone: { footer: 'Copy it.' } }
    expect(footerOf(s, false)).toBe('Scan it.')
    expect(footerOf(s, true)).toBe('Copy it.')
    expect(footerOf({ footer: 'Scan it.', phone: {} }, true)).toBe('Scan it.')
    const b = { steps: ['Open.', 'Scan.'], phone: { steps: ['Copy.'] } }
    expect(stepsOf(b, false)).toEqual(['Open.', 'Scan.'])
    expect(stepsOf(b, true)).toEqual(['Copy.'])
    expect(stepsOf({ steps: ['Open.'], phone: { steps: [] } }, true)).toEqual(['Open.'])
  })

  it('draws qr and steps blocks with their content and skips them without it', () => {
    const blocks = [
      { type: 'qr', text: 'K7QX' },
      { type: 'qr' },
      { type: 'steps', steps: ['One.'] },
      { type: 'steps', steps: [] },
    ]
    expect(knownBlocks(blocks).map((b) => b.type)).toEqual(['qr', 'steps'])
  })

  it('splits a subtitle at « · » only', () => {
    expect(metaParts('Our family · since 12:10 · stays open until 13:00')).toEqual(['Our family', 'since 12:10', 'stays open until 13:00'])
    expect(metaParts('a·b · c')).toEqual(['a·b', 'c'])
    expect(metaParts(undefined)).toEqual([])
  })

  it('knows status and error lines (R5)', () => {
    expect(isStatusRow({ lead: { symbol: 'failed' } })).toBe(true)
    expect(isStatusRow({ lead: { symbol: 'reset', tone: 'danger' } })).toBe(true)
    expect(isStatusRow({ badge: { text: '3 days left', tone: 'warning' } })).toBe(true)
    expect(isStatusRow({ lead: { symbol: 'file-pdf' }, badge: { text: 'shared', tone: 'accent' } })).toBe(false)
    expect(isStatusRow({})).toBe(false)
  })

  it('draws the attention card in warning unless it says danger', () => {
    expect(attentionTone({})).toBe('warning')
    expect(attentionTone({ tone: 'success' })).toBe('warning')
    expect(attentionTone({ tone: 'danger' })).toBe('danger')
  })
})

describe('the QR code', () => {
  it('is drawn on the device with a quiet zone of 4 modules', () => {
    const { d, size } = qrPath('K7QXM2PAR9TDW4HE')
    // Version 1 at error correction M is 21 modules, plus 4 on each side.
    expect(size).toBe(29)
    expect(d.startsWith('M4 4h1v1h-1z')).toBe(true)
    expect(d).not.toMatch(/M[0-3] /)
  })
})

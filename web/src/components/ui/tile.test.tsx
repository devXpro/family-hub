import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { qk } from '@/lib/queries'
import { ModuleTile } from './tile'

const hash = '0123456789abcdef'

/** tile renders a ModuleTile with the icons query answered (icons), or still asked (undefined). */
function tile(icons: Record<string, string> | undefined, props: Parameters<typeof ModuleTile>[0]) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  if (icons) qc.setQueryData(qk.icons, icons)
  const { container } = render(
    <QueryClientProvider client={qc}>
      <ModuleTile {...props} />
    </QueryClientProvider>,
  )
  return container
}

describe('ModuleTile', () => {
  it.each([
    ['sm', ['size-[30px]', 'rounded-sm']],
    ['md', ['size-11', 'rounded-md']],
    ['lg', ['size-16', 'rounded-lg']],
  ] as const)('a module with an icon shows it at the package tile size %s', (size, classes) => {
    const c = tile({ school: hash }, { id: 'school', size, className: 'opacity-50' })
    const img = c.querySelector('img')
    expect(img).not.toBeNull()
    expect(img).toHaveAttribute('src', `/api/account/icons/school?v=${hash}`)
    expect(img).toHaveAttribute('alt', '')
    expect(img).toHaveClass(...classes, 'object-cover', 'outline-1', 'outline-black/10', 'opacity-50')
    expect(c.querySelector('svg')).toBeNull()
  })

  it('a module without an icon shows the hub tile: blocks on its colour, for hello too', () => {
    for (const id of ['photos', 'hello', 'notes']) {
      const c = tile({ school: hash }, { id, size: 'md' })
      expect(c.querySelector('img')).toBeNull()
      const span = c.querySelector('span[aria-hidden]')
      expect(span).toHaveClass('size-11', 'rounded-md')
      expect(span?.className).toMatch(/bg-tile-/)
      expect(c.querySelector('svg')).toHaveClass('lucide-blocks')
    }
  })

  it('while the icons load: a plain tile of the same size, no blocks', () => {
    vi.spyOn(globalThis, 'fetch').mockReturnValue(new Promise(() => undefined))
    const c = tile(undefined, { id: 'school', size: 'lg' })
    const span = c.querySelector('[data-tile="loading"]')
    expect(span).toHaveClass('size-16', 'rounded-lg', 'bg-fill')
    expect(span).toHaveAttribute('aria-hidden')
    expect(c.querySelector('svg')).toBeNull()
    expect(c.querySelector('img')).toBeNull()
  })

  it('an icon that does not load, or a hash that is not one, falls back to the hub tile', () => {
    const c = tile({ school: hash }, { id: 'school', size: 'sm' })
    fireEvent.error(c.querySelector('img') as HTMLImageElement)
    expect(c.querySelector('img')).toBeNull()
    expect(c.querySelector('svg')).toHaveClass('lucide-blocks')

    const odd = tile({ school: '../../admin' }, { id: 'school', size: 'sm' })
    expect(odd.querySelector('img')).toBeNull()
  })

  it('a failed list of icons shows the hub tile', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ error: 'internal', message: 'internal error' }), { status: 500, headers: { 'content-type': 'application/json' } }),
    )
    const c = tile(undefined, { id: 'school', size: 'md' })
    await vi.waitFor(() => expect(c.querySelector('svg')).toHaveClass('lucide-blocks'))
    expect(c.querySelector('img')).toBeNull()
  })
})

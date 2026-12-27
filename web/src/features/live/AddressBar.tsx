import { Button, cn } from '@devxpro/mcp-gatekeeper-ui'
import { CircleX, Lock, RotateCw } from 'lucide-react'
import { useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { addressOf } from '@/lib/live'

/** The state the address pill's dot shows on a phone held upright. */
export type PillStatus = 'live' | 'handoff' | 'waiting'

/** The longest address the field takes. */
const MAX_URL = 2048

/**
 * AddressPill is the address bar of the viewer's top line (LIVE-SPEC, A1): a Safari-like pill with a lock (https) and
 * the page's domain. In control and hand-off (`onEdit`, `onReload`) a tap on it edits the address and ↻ beside it
 * reloads the page; in watch it is the domain alone, read-only, with no ↻. The module's address is drawn as text only.
 * A long host is cut at its START, so its end, the domain that owns it, always shows («…com.evil.example», never
 * «paypal.com.ev…»). On a phone held upright, where the bar's state pill hides with the title, a dot leads the pill
 * (`status`): green live, orange a hand-off, grey waiting.
 */
export function AddressPill({
  url,
  status,
  onEdit,
  onReload,
  className,
}: {
  url: string
  status: PillStatus
  onEdit?: () => void
  onReload?: () => void
  className?: string
}) {
  const { t } = useTranslation()
  const { host, secure } = addressOf(url)
  const dot = (
    <span
      role="img"
      data-status={status}
      aria-label={t(status === 'handoff' ? 'live.handoff' : status === 'waiting' ? 'live.connecting' : 'live.live')}
      className={cn('ms-1.5 size-2 shrink-0 rounded-full sm:hidden', status === 'handoff' ? 'bg-warning' : status === 'waiting' ? 'bg-label-3' : 'bg-success')}
    />
  )
  const content = (
    <>
      {secure && <Lock aria-hidden className="size-3.5 shrink-0 text-label-2" strokeWidth={2.4} />}
      <span className="sr-only">{t('live.address')}: </span>
      {/* Right to left, so an overflow is cut at the start; the host itself reads left to right. */}
      <span dir="rtl" data-host className="min-w-0 truncate text-left type-subheadline text-label">
        <bdi dir="ltr">{host}</bdi>
      </span>
    </>
  )
  const shell = 'flex h-10 min-w-0 items-center rounded-full bg-fill'
  if (!onEdit) {
    return (
      <span data-address="read" className={cn(shell, 'gap-1.5 px-3.5 max-sm:ps-2', className)}>
        {dot}
        {content}
      </span>
    )
  }
  return (
    <span data-address="edit" className={cn(shell, 'ps-1', className)}>
      {dot}
      <button type="button" onClick={onEdit} className="flex h-full min-w-0 flex-1 items-center gap-1.5 rounded-full ps-2.5 pe-1 text-start hover:opacity-80">
        {content}
      </button>
      {onReload && (
        <button
          type="button"
          aria-label={t('live.reload')}
          onClick={onReload}
          className="grid size-10 shrink-0 place-items-center rounded-full text-label hover:opacity-80"
        >
          <RotateCw aria-hidden className="size-[18px]" strokeWidth={2.2} />
        </button>
      )}
    </span>
  )
}

/**
 * AddressEditor is the address bar while the person edits it: the whole line of the top bar, a field with the full
 * address selected and a URL keyboard (Go is «Перейти»), a clear button, and «Отмена». «Перейти» (the keyboard's Go,
 * Enter, or the button on a wider screen) sends the address to the module as it is typed, trimmed (`onGo`); Esc,
 * «Отмена» or a tap outside cancel. The module checks it with its own rules.
 */
export function AddressEditor({ url, onGo, onCancel }: { url: string; onGo: (url: string) => void; onCancel: () => void }) {
  const { t } = useTranslation()
  const [value, setValue] = useState(url)
  const field = useRef<HTMLInputElement>(null)
  const done = useRef(false)
  const form = useRef<HTMLFormElement>(null)
  // A tap anywhere outside the bar cancels, also on the picture, whose touches take no focus (so the field keeps it).
  const cancel = useRef(onCancel)
  useEffect(() => {
    cancel.current = onCancel
  })
  useEffect(() => {
    const outside = (e: PointerEvent) => {
      if (done.current || (e.target instanceof Node && form.current?.contains(e.target))) return
      done.current = true
      cancel.current()
    }
    document.addEventListener('pointerdown', outside, true)
    return () => document.removeEventListener('pointerdown', outside, true)
  }, [])
  const finish = (go: boolean) => {
    if (done.current) return
    const v = value.trim()
    done.current = true
    if (go && v) onGo(v)
    else onCancel()
  }
  const onSubmit = (e: FormEvent) => {
    e.preventDefault()
    finish(true)
  }
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Escape') {
      e.preventDefault()
      finish(false)
    }
  }
  // The bar's own buttons keep the field's focus: only a tap outside the bar blurs it (and cancels).
  const keep = {
    onPointerDown: (e: { preventDefault: () => void }) => e.preventDefault(),
    onMouseDown: (e: { preventDefault: () => void }) => e.preventDefault(),
  }
  return (
    <form ref={form} onSubmit={onSubmit} className="flex min-w-0 flex-1 items-center gap-2">
      <span className="flex h-10 min-w-0 flex-1 items-center rounded-full bg-fill ps-3.5 pe-1 outline-2 outline-accent outline-solid">
        <input
          ref={field}
          // Mounted on the tap itself: a phone raises its keyboard for it.
          autoFocus
          // All of it selected, its start in sight (Safari's own bar).
          onFocus={(e) => {
            const el = e.currentTarget
            el.setSelectionRange(0, el.value.length, 'backward')
            el.scrollLeft = 0
            requestAnimationFrame(() => {
              el.scrollLeft = 0
            })
          }}
          type="text"
          inputMode="url"
          enterKeyHint="go"
          autoComplete="off"
          autoCorrect="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={MAX_URL}
          dir="ltr"
          aria-label={t('live.address')}
          value={value}
          onChange={(e) => setValue(e.target.value)}
          onKeyDown={onKeyDown}
          onBlur={() => finish(false)}
          // 16 px: iOS zooms the page into a smaller field on focus.
          className="min-w-0 flex-1 bg-transparent text-[16px] leading-[22px] text-label outline-none"
        />
        {value && (
          <button
            type="button"
            {...keep}
            aria-label={t('live.address.clear')}
            onClick={() => {
              setValue('')
              field.current?.focus()
            }}
            className="grid size-8 shrink-0 place-items-center rounded-full text-label-2 hover:opacity-80"
          >
            <CircleX aria-hidden className="size-[18px]" strokeWidth={2.2} />
          </button>
        )}
      </span>
      {/* A wider screen gets «Перейти» as a button; a phone has it on its keyboard (Go). */}
      <Button type="submit" variant="filled" size="sm" {...keep} className="min-h-10 shrink-0 px-4 max-sm:hidden">
        {t('live.address.go')}
      </Button>
      <button type="button" {...keep} onClick={() => finish(false)} className="min-h-11 shrink-0 px-2 type-body text-accent-text hover:opacity-80">
        {t('common.cancel')}
      </button>
    </form>
  )
}

import { cn } from '@devxpro/mcp-gatekeeper-ui'
import { ArrowRightToLine, ChevronDown, ClipboardPaste } from 'lucide-react'
import { useRef, type FormEvent, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { focusTraits, modsOf, SENTINEL, textPieces, typedDiff, type LiveOutgoing } from '@/lib/live'
import { keyPress, type PhoneKeyboard } from './usePhoneKeyboard'

/** Keys of a keyboard that go to the page as `key` (a hardware keyboard's too); a Backspace goes by the field's diff. */
const KEYS = new Set(['Enter', 'Tab', 'Escape', 'ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Delete', 'Home', 'End', 'PageUp', 'PageDown'])

/**
 * HiddenField is the native field behind the phone's keyboard: invisible, its traits the page field's (focusTraits),
 * autocorrect, capitals and spellcheck off so letters go one by one. It holds only the sentinel: each change is sent
 * live (typedDiff: characters as `text`, deletions as Backspace keys) and the field is emptied again, so nothing the
 * person types stays here. Enter, Tab and a hardware keyboard's arrows go as keys.
 */
export function HiddenField({ input, focus, setUp, send }: Pick<PhoneKeyboard, 'input' | 'focus' | 'setUp'> & { send: (m: LiveOutgoing) => void }) {
  const { t } = useTranslation()
  const traits = focusTraits(focus)
  const prev = useRef(SENTINEL)
  const composing = useRef(false)

  const reset = (el: HTMLInputElement) => {
    el.value = SENTINEL
    prev.current = SENTINEL
    try {
      el.setSelectionRange(SENTINEL.length, SENTINEL.length)
    } catch {
      // a field type with no selection: the caret stays where it is
    }
  }
  const sync = (el: HTMLInputElement) => {
    const d = typedDiff(prev.current, el.value)
    prev.current = el.value
    for (let i = 0; i < d.back; i++) keyPress(send, 'Backspace', 'Backspace')
    for (const piece of textPieces(d.text)) send({ t: 'text', text: piece })
  }
  const onInput = (e: FormEvent<HTMLInputElement>) => {
    sync(e.currentTarget)
    // An IME's word in progress stays until it is committed (compositionend).
    if (!composing.current) reset(e.currentTarget)
  }
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.nativeEvent.isComposing || e.keyCode === 229 || !KEYS.has(e.key)) return
    e.preventDefault()
    keyPress(send, e.key, e.code || e.key, modsOf(e))
  }
  return (
    <input
      ref={input}
      type={traits.type}
      inputMode={traits.inputMode}
      autoComplete={traits.autoComplete}
      enterKeyHint={traits.enterKeyHint}
      autoCorrect="off"
      autoCapitalize="none"
      spellCheck={false}
      defaultValue={SENTINEL}
      tabIndex={-1}
      aria-label={t('live.kbd.field')}
      data-testid="live-keyboard-field"
      // 16 px: iOS zooms the page into a smaller field on focus.
      className="pointer-events-none fixed top-0 left-0 size-px text-[16px] opacity-0"
      onFocus={(e) => {
        reset(e.currentTarget)
        setUp(true)
      }}
      onBlur={() => setUp(false)}
      onInput={onInput}
      onKeyDown={onKeyDown}
      onCompositionStart={() => {
        composing.current = true
      }}
      onCompositionEnd={(e) => {
        composing.current = false
        sync(e.currentTarget)
        reset(e.currentTarget)
      }}
    />
  )
}

/**
 * KeyRow sits on the phone's keyboard while it is up: «⇥ Tab» (the page's next field), «Вставить» (the phone's
 * clipboard into the page's field, at once) and «Скрыть». Its buttons never take the focus, so the keyboard stays.
 */
export function KeyRow({ onHide, onPaste, send, className }: { onHide: () => void; onPaste?: () => void; send: (m: LiveOutgoing) => void; className?: string }) {
  const { t } = useTranslation()
  const keep = { onPointerDown: (e: { preventDefault: () => void }) => e.preventDefault(), onMouseDown: (e: { preventDefault: () => void }) => e.preventDefault() }
  const pill = 'inline-flex h-9 shrink-0 items-center gap-1.5 rounded-full bg-fill px-3.5 type-subheadline font-semibold text-label'
  return (
    <div className={cn('flex shrink-0 items-center gap-2 material hairline-t px-2 py-1.5 ps-[max(8px,env(safe-area-inset-left))] pe-[max(8px,env(safe-area-inset-right))]', className)}>
      <button type="button" {...keep} onClick={() => keyPress(send, 'Tab', 'Tab')} className={pill}>
        <ArrowRightToLine aria-hidden className="size-[18px]" strokeWidth={2.2} />
        {t('live.kbd.tab')}
      </button>
      <span className="flex min-w-0 flex-1 justify-center">
        {onPaste && (
          <button type="button" {...keep} onClick={onPaste} className={cn(pill, 'min-w-0 shrink bg-accent-tint text-accent-text')}>
            <ClipboardPaste aria-hidden className="size-[18px] shrink-0" strokeWidth={2.2} />
            <span className="truncate">{t('live.paste')}</span>
          </button>
        )}
      </span>
      <button type="button" {...keep} onClick={onHide} className={pill}>
        {t('live.kbd.hide')}
        <ChevronDown aria-hidden className="size-[18px]" strokeWidth={2.4} />
      </button>
    </div>
  )
}

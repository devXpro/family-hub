import { useEffect, useRef, useState, useSyncExternalStore, type CSSProperties, type RefObject } from 'react'
import { focusTraits, type LiveFocus, type LiveMod, type LiveOutgoing, type Point } from '@/lib/live'

/**
 * After a tap on the picture outside the field the keyboard waits this long for the module's next focus report before
 * it goes down (a tap into another field must not flicker it): the single tap's own wait (LiveFrame's double tap,
 * 280 ms) and 400 ms for the report.
 */
const KEEP_MS = 680

/** isIOSWeb: Safari (or any browser) on an iPhone or iPad, whose keyboard rises only from a focus() inside a tap. */
export function isIOSWeb(): boolean {
  if (typeof navigator === 'undefined') return false
  return /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)
}

const coarse = () => typeof window.matchMedia === 'function' && window.matchMedia('(pointer: coarse)').matches
const onCoarse = (cb: () => void) => {
  if (typeof window.matchMedia !== 'function') return () => undefined
  const q = window.matchMedia('(pointer: coarse)')
  q.addEventListener?.('change', cb)
  return () => q.removeEventListener?.('change', cb)
}

/** useTouch says whether the device's main pointer is a finger: the stick, ⌨ and the keyboard flow are a phone's. */
export function useTouch(): boolean {
  return useSyncExternalStore(onCoarse, coarse)
}

const vvKey = () => {
  const v = window.visualViewport
  return v ? `${Math.round(v.height)}:${Math.round(v.offsetTop)}` : ''
}
const onVV = (cb: () => void) => {
  const v = window.visualViewport
  v?.addEventListener('resize', cb)
  v?.addEventListener('scroll', cb)
  return () => {
    v?.removeEventListener('resize', cb)
    v?.removeEventListener('scroll', cb)
  }
}

/**
 * useKeyboardRoom is the viewer's place while the phone's keyboard is up: the visual viewport (the part of the page
 * above the keyboard), so the frame re-fits above it and the key row sits on it. A phone's keyboard shrinks the visual
 * viewport, not the layout one. Nothing while the keyboard is down.
 */
export function useKeyboardRoom(up: boolean): CSSProperties | undefined {
  const key = useSyncExternalStore(onVV, vvKey)
  if (!up || !key) return undefined
  const [height, top] = key.split(':').map(Number)
  return { position: 'fixed', insetInline: 0, top, height }
}

/** keyPress sends a key to the page as a hand presses it: down, then up. */
export const keyPress = (send: (m: LiveOutgoing) => void, key: string, code: string, mods: LiveMod[] = []) => {
  send({ t: 'key', phase: 'down', key, code, mods })
  send({ t: 'key', phase: 'up', key, code, mods })
}

export interface PhoneKeyboard {
  /** the hidden field has the focus: the phone's keyboard is up */
  up: boolean
  /** iOS Safari: a field is focused on the page and its keyboard needs one tap on «Печатать» */
  chip: boolean
  /** raises the keyboard (⌨, «Печатать», a tap into the field): call it inside the tap */
  raise: () => void
  /** «Скрыть»: the keyboard goes down; the page's field keeps its focus */
  hide: () => void
  /** a tap on the picture at the page's point p: into the field raises the keyboard, elsewhere it goes down soon */
  tap: (p: Point) => void
  input: RefObject<HTMLInputElement | null>
  /** the page's focused field while the person controls the screen on a phone */
  focus?: LiveFocus
  /** the hidden field's own focus and blur (HiddenField) */
  setUp: (up: boolean) => void
}

/**
 * usePhoneKeyboard is the keyboard flow of a phone (JOY part 2): the module's `focus` raises the phone's keyboard by
 * focusing a hidden field with the page field's traits (on iOS Safari after a tap on «Печатать», its gesture rule);
 * the module's blur, a tap outside the field, «Скрыть», watch, a card or «Готово» take it down. `enabled` is a
 * touch device; `on` the person's control.
 */
export function usePhoneKeyboard({ enabled, on, focus }: { enabled: boolean; on: boolean; focus?: LiveFocus }): PhoneKeyboard {
  const input = useRef<HTMLInputElement>(null)
  const [up, setUp] = useState(false)
  // The field the person answered already (raised or hid its keyboard): no chip for it again.
  const [handled, setHandled] = useState<LiveFocus | undefined>(undefined)
  const [ios] = useState(isIOSWeb)
  const keep = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const field = enabled && on ? focus : undefined
  const focusRef = useRef(field)
  useEffect(() => {
    focusRef.current = field
  })

  const raise = () => {
    if (!enabled || !on) return
    clearTimeout(keep.current)
    setHandled(field)
    input.current?.focus({ preventScroll: true })
  }
  const hide = () => {
    clearTimeout(keep.current)
    setHandled(field)
    input.current?.blur()
  }

  // A new field: the keyboard rises with its traits (iOS Safari: the chip waits for a tap; an open keyboard stays and
  // takes the new traits). A field that wants no keyboard (inputmode none) raises none. No field, or the end of the
  // control, takes it down.
  const traitsKey = JSON.stringify(focusTraits(field))
  const shown = useRef('')
  useEffect(() => {
    clearTimeout(keep.current)
    const el = input.current
    if (!el) return
    const focused = document.activeElement === el
    if (!field) {
      if (focused) el.blur()
      return
    }
    if (field.mode === 'none' || ios) return
    // Android and the rest: a new keyboard needs a new focus to take new traits.
    if (focused && shown.current !== traitsKey) el.blur()
    if (!focused || shown.current !== traitsKey) el.focus({ preventScroll: true })
    shown.current = traitsKey
  }, [field, traitsKey, ios])
  useEffect(() => () => clearTimeout(keep.current), [])

  const tap = (p: Point) => {
    if (!field && !up) return
    const r = field?.rect
    const inside = !!r && p.x >= r.x && p.x <= r.x + r.w && p.y >= r.y && p.y <= r.y + r.h
    if (inside) {
      if (!up) raise()
      return
    }
    if (!up) return
    clearTimeout(keep.current)
    const was = field
    keep.current = setTimeout(() => {
      // Still the same field after the module had its time: the tap went elsewhere.
      if (was === focusRef.current) input.current?.blur()
    }, KEEP_MS)
  }

  return {
    up: up && enabled && on,
    chip: ios && !!field && field.mode !== 'none' && !up && handled !== field,
    raise,
    hide,
    tap,
    input,
    focus: field,
    setUp,
  }
}

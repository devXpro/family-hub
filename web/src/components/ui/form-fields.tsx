import { cn, SegmentedControl } from '@devxpro/mcp-gatekeeper-ui'
import { Pencil } from 'lucide-react'
import { useId, useLayoutEffect, useRef, type ReactNode } from 'react'
import { lastEmoji, toggledIds, idsOf, type ChoiceOption } from '@/lib/forms'
import { PersonToggle } from './people'

// The module form fields of the redesign (docs/CONTRACT.md "Forms"): `textarea`, `emoji`, `choice` and `people`. They
// look like the text field of the gatekeeper's UI (same label, hint and error chrome) and hand back plain strings.

interface Chrome {
  label: string
  /** a visually hidden label (the field is drawn without one, e.g. beside an emoji tile) */
  hideLabel?: boolean
  badge?: ReactNode
  hint?: ReactNode
  error?: ReactNode
}

function Frame({ id, label, hideLabel, badge, hint, error, group, children }: Chrome & { id: string; group?: boolean; children: ReactNode }) {
  return (
    <div className="flex flex-col">
      <div className={cn('flex items-baseline gap-2 px-1 pb-1.5', hideLabel && 'sr-only')}>
        {group ? (
          <span id={`${id}-label`} className="type-footnote text-label-2">
            {label}
          </span>
        ) : (
          <label htmlFor={id} className="type-footnote text-label-2">
            {label}
          </label>
        )}
        {badge}
      </div>
      {children}
      {error ? (
        <p id={`${id}-error`} className="px-1 pt-1.5 type-footnote text-danger-text" role="alert">
          {error}
        </p>
      ) : (
        hint && (
          <p id={`${id}-hint`} className="px-1 pt-1.5 type-footnote text-label-2">
            {hint}
          </p>
        )
      )}
    </div>
  )
}

const fieldClass =
  'w-full rounded-md bg-fill px-3.5 text-label placeholder:text-label-3 outline-none focus-visible:outline-2 focus-visible:outline-offset-0 focus-visible:outline-accent aria-invalid:outline-2 aria-invalid:outline-offset-0 aria-invalid:outline-danger disabled:opacity-50'

/** The textarea grows to about 8 lines, then scrolls. */
const MAX_TEXTAREA_PX = 8 * 22 + 24

export function TextareaField({ value, onChange, autoFocusOnOpen, ...c }: Chrome & { value: string; onChange: (v: string) => void; autoFocusOnOpen?: boolean }) {
  const id = useId()
  const ref = useRef<HTMLTextAreaElement>(null)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, MAX_TEXTAREA_PX)}px`
  }, [value])
  return (
    <Frame id={id} {...c}>
      <textarea
        ref={ref}
        id={id}
        rows={3}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={c.error ? true : undefined}
        aria-describedby={c.error ? `${id}-error` : c.hint ? `${id}-hint` : undefined}
        data-autofocus={autoFocusOnOpen || undefined}
        className={cn(fieldClass, 'type-body max-h-[200px] min-h-[92px] resize-none overflow-y-auto py-3 leading-[22px]')}
      />
    </Frame>
  )
}

/** EmojiField is the 60 px tile of one emoji: typing or pasting anything keeps its last emoji, and letters never stay. */
export function EmojiField({ value, onChange, label, error, autoFocusOnOpen, badge, hint, hideLabel }: Chrome & { value: string; onChange: (v: string) => void; autoFocusOnOpen?: boolean }) {
  const id = useId()
  const tile = (
    <span className="relative inline-block shrink-0">
      <input
        id={id}
        value={value}
        onChange={(e) => {
          const typed = e.target.value
          // Nothing typed is cleared; a typed non-emoji keeps what was there.
          onChange(typed === '' ? '' : lastEmoji(typed) || value)
        }}
        onFocus={(e) => e.currentTarget.select()}
        aria-label={hideLabel ? label : undefined}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? `${id}-error` : undefined}
        data-autofocus={autoFocusOnOpen || undefined}
        autoComplete="off"
        autoCorrect="off"
        spellCheck={false}
        className="size-[60px] cursor-pointer rounded-2xl bg-fill text-center text-[30px] leading-none caret-transparent outline-none focus-visible:outline-2 focus-visible:outline-accent"
      />
      <span aria-hidden className="pointer-events-none absolute -end-1 -bottom-1 grid size-[22px] place-items-center rounded-full bg-accent-fill text-white ring-[3px] ring-sheet">
        <Pencil className="size-3" strokeWidth={3} />
      </span>
    </span>
  )
  if (hideLabel) return tile
  return (
    <Frame id={id} label={label} badge={badge} hint={hint} error={error}>
      <div>{tile}</div>
    </Frame>
  )
}

/** ChoiceField is one option: a segmented control for up to 3 options, a list (the browser's select) for more. */
export function ChoiceField({ value, onChange, options, ...c }: Chrome & { value: string; onChange: (v: string) => void; options: ChoiceOption[] }) {
  const id = useId()
  const named = (o: ChoiceOption) => (o.emoji ? `${o.emoji} ${o.label}` : o.label)
  if (options.length <= 3) {
    return (
      <Frame id={id} group {...c}>
        <SegmentedControl value={value} onChange={onChange} label={c.label} options={options.map((o) => ({ value: o.id, label: named(o) }))} className="!h-[38px]" />
      </Frame>
    )
  }
  return (
    <Frame id={id} {...c}>
      <select
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={c.error ? true : undefined}
        aria-describedby={c.error ? `${id}-error` : c.hint ? `${id}-hint` : undefined}
        className={cn(fieldClass, 'type-body h-11')}
      >
        {!options.some((o) => o.id === value) && <option value="">—</option>}
        {options.map((o) => (
          <option key={o.id} value={o.id}>
            {named(o)}
          </option>
        ))}
      </select>
    </Frame>
  )
}

/** PeopleField is several of the options as chips with a colour circle; a selected one is tinted and checked. */
export function PeopleField({ value, onChange, options, ...c }: Chrome & { value: string; onChange: (v: string) => void; options: ChoiceOption[] }) {
  const id = useId()
  const on = new Set(idsOf(value))
  return (
    <Frame id={id} group {...c}>
      <div role="group" aria-labelledby={`${id}-label`} className="flex flex-wrap gap-2 rounded-lg bg-sheet-card p-3">
        {options.map((o) => (
          <PersonToggle key={o.id} person={{ id: o.id, name: o.label, initial: o.initial }} selected={on.has(o.id)} onToggle={() => onChange(toggledIds(value, options, o.id))} />
        ))}
      </div>
    </Frame>
  )
}

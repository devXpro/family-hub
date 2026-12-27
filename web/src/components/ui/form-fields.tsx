import { cn, SegmentedControl } from '@devxpro/mcp-gatekeeper-ui'
import { ChevronsUpDown, CircleAlert, Eye, EyeOff, Pencil } from 'lucide-react'
import { useId, useLayoutEffect, useRef, useState, type ChangeEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { inputAttrs, lastEmoji, toggledIds, idsOf, type ChoiceOption } from '@/lib/forms'
import { PersonToggle } from './people'

// The module form fields (docs/CONTRACT.md "Forms", DESIGN.md §8.9), drawn as the rows of one card in the sheet, like the
// iPhone app's: the label (15, secondary), 2 px, then the input (17, label colour, no box of its own); a row is at least
// 64 px tall; the card's separators are the list's. A date-time and a choice of more than 3 are Settings-style rows (the
// label left, the value right), a choice of 3 or fewer a segmented control in the row. A field's `help` is one quiet line
// under its input and its description (aria-describedby); an error replaces it, with its own icon, and is announced.
// Everything hands back plain strings.

/** FormCard is the card of a form's rows: they are its children, one `FieldRow` each. */
export function FormCard({ children }: { children: ReactNode }) {
  return <div className="overflow-hidden rounded-lg bg-sheet-card [--row-pressed:var(--sheet-pressed)]">{children}</div>
}

interface Chrome {
  label: string
  /** a visually hidden label (the field is drawn without one, e.g. beside an emoji tile) */
  hideLabel?: boolean
  /** the field's `help`: one line of plain text under the input */
  help?: ReactNode
  /** another quiet line under it (what the web adds on its own, e.g. that a value is sealed here) */
  hint?: ReactNode
  error?: ReactNode
}

/** describedBy is the ids of the lines under a field: its error, else its help and hint. */
const describedBy = (id: string, c: Pick<Chrome, 'help' | 'hint' | 'error'>): string | undefined =>
  c.error ? `${id}-error` : [c.help && `${id}-help`, c.hint && `${id}-hint`].filter(Boolean).join(' ') || undefined

/** The lines under the input: help and hint in the quiet colour (13), the error in the danger colour with its icon. */
function Notes({ id, help, hint, error }: { id: string } & Pick<Chrome, 'help' | 'hint' | 'error'>) {
  return (
    <>
      {error ? (
        <p id={`${id}-error`} role="alert" className="mt-1 flex items-start gap-1.5 text-[13px] leading-[18px] text-danger-text">
          <CircleAlert aria-hidden className="mt-px size-4 shrink-0" />
          <span>{error}</span>
        </p>
      ) : (
        <>
          {help && (
            <p id={`${id}-help`} className="mt-1 text-[13px] leading-[18px] text-label-2">
              {help}
            </p>
          )}
          {hint && (
            <p id={`${id}-hint`} className="mt-1 text-[13px] leading-[18px] text-label-2">
              {hint}
            </p>
          )}
        </>
      )}
    </>
  )
}

/** The focus ring of a row: the inputs have none of their own (the row is the box), so the row shows where the keyboard is. */
const ROW = 'fh-row relative px-5 py-2.5 has-[:focus-visible]:outline-2 has-[:focus-visible]:-outline-offset-2 has-[:focus-visible]:outline-accent'

/**
 * FieldRow is one stacked row of the card: the label, 2 px, the input, the lines under it. `name` is the field's key
 * (data-field), so a refusal at that field can focus it.
 */
export function FieldRow({
  id,
  name,
  label,
  hideLabel,
  group,
  trailing,
  children,
  ...notes
}: Chrome & { id: string; name?: string; group?: boolean; trailing?: ReactNode; children: ReactNode }) {
  return (
    <div data-field={name} className={cn(ROW, 'min-h-16')}>
      <div className={cn('text-[15px] leading-5 text-label-2', hideLabel && 'sr-only')}>
        {group ? (
          <span id={`${id}-label`}>{label}</span>
        ) : (
          <label htmlFor={id} className="block">
            {label}
          </label>
        )}
      </div>
      <div className="mt-0.5">{children}</div>
      <Notes id={id} {...notes} />
      {trailing}
    </div>
  )
}

/** HeaderRow is the card's first row when the form starts with an emoji and a title: the tile and the title side by side. */
export function HeaderRow({ children }: { children: ReactNode }) {
  return <div className={cn(ROW, 'flex items-center gap-3.5 py-3')}>{children}</div>
}

/** SettingsRow is a row with the label on the left and its control on the right (a date-time, a choice of more than 3). */
function SettingsRow({ id, name, label, children, ...notes }: Chrome & { id: string; name?: string; children: ReactNode }) {
  return (
    <div data-field={name} className={cn(ROW, 'min-h-[52px] py-2')}>
      <div className="flex min-h-9 items-center justify-between gap-4">
        <label htmlFor={id} className="type-body">
          {label}
        </label>
        {children}
      </div>
      <Notes id={id} {...notes} />
    </div>
  )
}

const bare = 'block w-full bg-transparent p-0 type-body text-label placeholder:text-label-3 outline-none disabled:opacity-50'

/** The placeholder of a field with no better one: «Required», or «Optional», quietly. */
function usePlaceholder(required: boolean | undefined): string {
  const { t } = useTranslation()
  return required ? t('form.placeholder.required') : t('form.placeholder.optional')
}

export interface TextRowProps extends Chrome {
  /** the field's wire type and its autocomplete token (docs/snippets/autocomplete.json) */
  field: { key: string; type: string; autocomplete?: string; required?: boolean }
  value: string
  onChange: (v: string) => void
  autoFocusOnOpen?: boolean
  /** a text of the field's own (the label of a field drawn without one); default: «Required» or «Optional» */
  placeholder?: string
  className?: string
  /** just the input and its lines, no row of its own: the title beside an emoji tile (`HeaderRow`); its label is the input's aria-label */
  inline?: boolean
}

/**
 * TextRow is the row of a `text`, `secret`, `sealed` or `datetime` field. A secret hides what is typed, with an eye
 * that shows it; a date-time is the browser's own picker in a Settings-style row.
 */
export function TextRow({ field, value, onChange, autoFocusOnOpen, placeholder, className, inline, ...c }: TextRowProps) {
  const { t } = useTranslation()
  const id = useId()
  const [shown, setShown] = useState(false)
  const { secret, type, ...attrs } = inputAttrs(field)
  const fallback = usePlaceholder(field.required)
  // A "url" field shows what one looks like.
  const hint = placeholder ?? (field.autocomplete === 'url' ? 'example.com' : fallback)
  const input = (
    <input
      id={id}
      type={secret ? (shown ? 'text' : 'password') : (type ?? 'text')}
      value={value}
      onChange={(e: ChangeEvent<HTMLInputElement>) => onChange(e.target.value)}
      placeholder={type === 'datetime-local' ? undefined : hint}
      aria-invalid={c.error ? true : undefined}
      aria-describedby={describedBy(id, c)}
      aria-required={field.required || undefined}
      aria-label={inline ? c.label : undefined}
      data-autofocus={autoFocusOnOpen || undefined}
      {...attrs}
      className={cn(bare, 'h-[22px]', secret && 'pe-10', type === 'datetime-local' && 'text-end text-label-2', className)}
    />
  )
  if (inline) {
    return (
      <div data-field={field.key}>
        {input}
        <Notes id={id} help={c.help} hint={c.hint} error={c.error} />
      </div>
    )
  }
  if (type === 'datetime-local') {
    return (
      <SettingsRow id={id} name={field.key} {...c}>
        {input}
      </SettingsRow>
    )
  }
  return (
    <FieldRow
      id={id}
      name={field.key}
      {...c}
      trailing={
        secret && (
          <button
            type="button"
            onClick={() => setShown((x) => !x)}
            aria-label={shown ? t('common.hide') : t('common.show')}
            aria-pressed={shown}
            className="absolute end-1.5 top-1/2 inline-flex size-11 -translate-y-1/2 items-center justify-center text-label-2 hover:text-label"
          >
            {shown ? <EyeOff aria-hidden className="size-5" /> : <Eye aria-hidden className="size-5" />}
          </button>
        )
      }
    >
      {input}
    </FieldRow>
  )
}

/** The textarea grows to about 8 lines, then scrolls. */
const MAX_TEXTAREA_PX = 8 * 22

export function TextareaField({
  fieldKey,
  required,
  value,
  onChange,
  autoFocusOnOpen,
  ...c
}: Chrome & { fieldKey: string; required?: boolean; value: string; onChange: (v: string) => void; autoFocusOnOpen?: boolean }) {
  const id = useId()
  const ref = useRef<HTMLTextAreaElement>(null)
  const placeholder = usePlaceholder(required)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, MAX_TEXTAREA_PX)}px`
  }, [value])
  return (
    <FieldRow id={id} name={fieldKey} {...c}>
      <textarea
        ref={ref}
        id={id}
        rows={3}
        value={value}
        placeholder={placeholder}
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={c.error ? true : undefined}
        aria-describedby={describedBy(id, c)}
        aria-required={required || undefined}
        data-autofocus={autoFocusOnOpen || undefined}
        className={cn(bare, 'max-h-[176px] min-h-[66px] resize-none overflow-y-auto leading-[22px]')}
      />
    </FieldRow>
  )
}

/** EmojiField is the 60 px tile of one emoji: typing or pasting anything keeps its last emoji, and letters never stay. */
export function EmojiField({
  fieldKey,
  value,
  onChange,
  label,
  error,
  autoFocusOnOpen,
  help,
  hint,
  hideLabel,
}: Chrome & { fieldKey: string; value: string; onChange: (v: string) => void; autoFocusOnOpen?: boolean }) {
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
        aria-describedby={describedBy(id, { help, hint, error })}
        data-autofocus={autoFocusOnOpen || undefined}
        autoComplete="off"
        autoCorrect="off"
        spellCheck={false}
        className="size-[60px] cursor-pointer rounded-2xl bg-fill text-center text-[30px] leading-none caret-transparent outline-none focus-visible:outline-2 focus-visible:outline-accent"
      />
      <span aria-hidden className="pointer-events-none absolute -end-1 -bottom-1 grid size-[22px] place-items-center rounded-full bg-accent-fill text-white ring-[3px] ring-sheet-card">
        <Pencil className="size-3" strokeWidth={3} />
      </span>
    </span>
  )
  if (hideLabel) return tile
  return (
    <FieldRow id={id} name={fieldKey} label={label} help={help} hint={hint} error={error}>
      <div className="pt-1 pb-1">{tile}</div>
    </FieldRow>
  )
}

/**
 * ChoiceField is one option: a segmented control in the row for up to 3 options, a Settings-style row (the label left,
 * the chosen option right, the browser's list behind it) for more.
 */
export function ChoiceField({ fieldKey, value, onChange, options, ...c }: Chrome & { fieldKey: string; value: string; onChange: (v: string) => void; options: ChoiceOption[] }) {
  const id = useId()
  const named = (o: ChoiceOption) => (o.emoji ? `${o.emoji} ${o.label}` : o.label)
  if (options.length <= 3) {
    return (
      <FieldRow id={id} name={fieldKey} group {...c}>
        <div className="pt-1 pb-0.5">
          <SegmentedControl value={value} onChange={onChange} label={c.label} options={options.map((o) => ({ value: o.id, label: named(o) }))} className="!h-9" />
        </div>
      </FieldRow>
    )
  }
  return (
    <SettingsRow id={id} name={fieldKey} {...c}>
      <span className="relative inline-flex min-w-0 items-center">
        <select
          id={id}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          aria-invalid={c.error ? true : undefined}
          aria-describedby={describedBy(id, c)}
          className="h-9 max-w-[60vw] min-w-0 appearance-none truncate bg-transparent pe-6 text-end type-body text-label-2 outline-none"
        >
          {!options.some((o) => o.id === value) && <option value="">—</option>}
          {options.map((o) => (
            <option key={o.id} value={o.id}>
              {named(o)}
            </option>
          ))}
        </select>
        <ChevronsUpDown aria-hidden className="pointer-events-none absolute end-0 size-4 text-label-3" />
      </span>
    </SettingsRow>
  )
}

/** PeopleField is several of the options as chips with a colour circle; a selected one is tinted and checked. */
export function PeopleField({ fieldKey, value, onChange, options, ...c }: Chrome & { fieldKey: string; value: string; onChange: (v: string) => void; options: ChoiceOption[] }) {
  const id = useId()
  const on = new Set(idsOf(value))
  return (
    <FieldRow id={id} name={fieldKey} group {...c}>
      <div role="group" aria-labelledby={`${id}-label`} aria-describedby={describedBy(id, c)} className="flex flex-wrap gap-2 pt-1.5 pb-1">
        {options.map((o) => (
          <PersonToggle
            key={o.id}
            person={{ id: o.id, name: o.label, initial: o.initial, color: o.color }}
            selected={on.has(o.id)}
            onToggle={() => onChange(toggledIds(value, options, o.id))}
          />
        ))}
      </div>
    </FieldRow>
  )
}

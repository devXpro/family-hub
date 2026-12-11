import { TextField } from '@devxpro/mcp-gatekeeper-ui'
import { CircleAlert } from 'lucide-react'
import type { ChangeEvent, ComponentProps } from 'react'
import { useTranslation } from 'react-i18next'

// The input of one module field, for the setup sheet and for a module's forms alike: `text`, `secret` and `sealed`
// (which hide what is typed) and `datetime` (the browser's date-time picker, in the person's time zone). The field's
// `autocomplete` token goes on the input as it is, so a password manager or the browser can fill it in.

export interface FieldInputProps extends Omit<ComponentProps<typeof TextField>, 'secret' | 'type' | 'autoComplete' | 'onChange' | 'value'> {
  /** the field's wire type and its autocomplete token (docs/snippets/autocomplete.json), if it has one */
  field: { type: string; autocomplete?: string }
  value: string
  onChange: (value: string) => void
}

export function FieldInput({ field, value, onChange, ...props }: FieldInputProps) {
  const sealed = field.type === 'sealed'
  const token = field.autocomplete
  return (
    <TextField
      {...props}
      type={field.type === 'datetime' ? 'datetime-local' : undefined}
      secret={field.type === 'secret' || sealed}
      value={value}
      onChange={(e: ChangeEvent<HTMLInputElement>) => onChange(e.target.value)}
      // Without a token the browser is told to keep out; a secret asks for a new password, never the hub's own.
      autoComplete={token ?? (field.type === 'secret' ? 'new-password' : 'off')}
      // Password managers keep away from a sealed field that names no token: they would fill in the hub's own sign-in,
      // or save the value under the hub's address. A module that names one asked for the help.
      data-1p-ignore={(sealed && !token) || undefined}
      data-lpignore={sealed && !token ? 'true' : undefined}
      data-bwignore={(sealed && !token) || undefined}
      autoCapitalize="none"
      autoCorrect="off"
      spellCheck={false}
    />
  )
}

/** UpdateNeeded takes the place of a form or setup step this app cannot draw (a field of a newer contract). */
export function UpdateNeeded() {
  const { t } = useTranslation()
  return <Notice text={t('form.update_needed')} />
}

/** DeviceOnly takes the place of a form with a field sealed to the person's own iPhone, which only the app can fill. */
export function DeviceOnly() {
  const { t } = useTranslation()
  return <Notice text={t('form.device_only')} />
}

function Notice({ text }: { text: string }) {
  return (
    <div role="alert" className="flex gap-3 rounded-lg bg-fill p-3.5">
      <CircleAlert aria-hidden className="mt-0.5 size-5 shrink-0 text-warning" />
      <p className="type-subheadline">{text}</p>
    </div>
  )
}

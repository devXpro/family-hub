import { Button, copyText } from '@devxpro/mcp-gatekeeper-ui'
import { Check, Copy } from 'lucide-react'
import { useEffect, useId, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

// A short code the person reads and types somewhere else (a setup field of type `code`, CONTRACT.md "Setup codes"):
// its label, the code large and monospaced, read-only (never an input, never sent), «Copy» that turns into «Copied»
// for a moment, and the field's help under it. The code itself cannot be selected: «Copy» is the one way to copy it.
// A screen reader hears the code spelled out, and a new one as it comes.
// Without a value yet (the module has not made one) it says so and «Copy» is off.

export interface CodeFieldProps {
  label: ReactNode
  /** the code, as the module gave it; absent while it has none */
  value?: string
  hint?: ReactNode
  /** «Copy» takes the focus as the field appears (a step that slid in) */
  autoFocus?: boolean
}

export function CodeField({ label, value, hint, autoFocus }: CodeFieldProps) {
  const { t } = useTranslation()
  const id = useId()
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), 1500)
    return () => clearTimeout(timer)
  }, [copied])
  return (
    <div role="group" aria-labelledby={`${id}-label`} aria-describedby={hint ? `${id}-hint` : undefined} className="flex flex-col">
      <p id={`${id}-label`} className="px-1 pb-1.5 type-footnote text-label-2">
        {label}
      </p>
      <div className="flex flex-col items-center gap-3 rounded-md bg-fill px-4 pt-5 pb-4">
        <div aria-live="polite" className="flex justify-center">
          {value ? (
            <>
              <code aria-hidden dir="ltr" className="text-center font-mono text-[28px] leading-9 font-semibold tracking-[0.12em] [overflow-wrap:anywhere] text-label select-none">
                {value}
              </code>
              <span className="sr-only">{[...value].join(' ')}</span>
            </>
          ) : (
            <p className="py-1.5 text-center type-subheadline text-label-2">{t('setup.code.pending')}</p>
          )}
        </div>
        <Button
          variant="tinted"
          size="md"
          className="min-h-11"
          disabled={!value}
          autoFocus={autoFocus}
          icon={copied ? <Check aria-hidden className="size-[18px]" strokeWidth={2.5} /> : <Copy aria-hidden className="size-[18px]" />}
          onClick={async () => {
            if (value && (await copyText(value))) setCopied(true)
          }}
        >
          <span aria-live="polite">{copied ? t('common.copied') : t('common.copy')}</span>
        </Button>
      </div>
      {hint && (
        <p id={`${id}-hint`} className="px-1 pt-1.5 type-footnote text-label-2">
          {hint}
        </p>
      )}
    </div>
  )
}

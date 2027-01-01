import { useLang, useOpening } from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import type { FormOpener } from '@/lib/forms'
import { openForm } from '@/lib/screen'
import type { OpenForm } from './FormSheet'

/** useFormOpening opens the forms of a module's screen: a form's sheet comes once its fields are there, whole (useOpening). */
export function useFormOpening(module: string) {
  const qc = useQueryClient()
  const lang = useLang()
  const [form, setForm] = useState<OpenForm>()
  const { waiting, open } = useOpening<FormOpener>()
  const start = (id: string, title: string, opener: FormOpener) =>
    open(opener, openForm(qc, module, id, opener, lang), (early) => setForm({ module, form: id, title, opener, early }))
  return { form, waiting, open: start, close: () => setForm(undefined) }
}

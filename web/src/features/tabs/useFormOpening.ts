import { SKELETON_DELAY_MS, useLang } from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import type { FormOpener } from '@/lib/forms'
import { openForm } from '@/lib/screen'
import type { OpenForm } from './FormSheet'

/**
 * useFormOpening opens the forms of a module's screen: a form's sheet comes once its fields are there, whole. Until then
 * the screen stays as it is, and after 150 ms the pressed control spins (`waiting`: the opener of the form on its way).
 * Another press takes over, and a screen that is left opens nothing later.
 */
export function useFormOpening(module: string) {
  const qc = useQueryClient()
  const lang = useLang()
  const [form, setForm] = useState<OpenForm>()
  const [waiting, setWaiting] = useState<FormOpener>()
  const turn = useRef(0)
  useEffect(
    () => () => {
      turn.current++
    },
    [],
  )
  const start = async (id: string, title: string, opener: FormOpener) => {
    const mine = ++turn.current
    setWaiting(undefined)
    const spin = setTimeout(() => {
      if (turn.current === mine) setWaiting(opener)
    }, SKELETON_DELAY_MS)
    const early = await openForm(qc, module, id, opener, lang)
    clearTimeout(spin)
    if (turn.current !== mine) return
    setWaiting(undefined)
    setForm({ module, form: id, title, opener, early })
  }
  return { form, waiting, open: start, close: () => setForm(undefined) }
}

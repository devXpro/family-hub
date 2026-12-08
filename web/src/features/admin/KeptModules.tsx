import {
  api,
  Button,
  ButtonLink,
  count,
  errorText,
  quote,
  Row,
  Section,
  seg,
  Sheet,
  SheetFooter,
  StatusDot,
  TextField,
  toast,
  useLang,
  useStepUp,
  useSticky,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ModuleTile } from '@/components/ui/tile'
import { qk } from '@/lib/queries'
import type { Job } from '@/lib/types'
import { JobView } from './JobView'

// Modules that are not deployed but whose data was kept (GET /api/admin/modules/kept). Their families
// cannot delete everything until the superadmin erases that data or installs the module again. Only ids and counts:
// the superadmin never learns which families.

export interface KeptModule {
  id: string
  /** how many families still have the module's data */
  kept_in: number
}

// Under qk.adminModules, so whatever refreshes the modules refreshes this list too.
const keptKey = [...qk.adminModules, 'kept'] as const

function useKeptModules() {
  return useQuery({
    queryKey: keptKey,
    queryFn: async () => (await api.get<KeptModule[] | null>('/admin/modules/kept')) ?? [],
    // An optional section: a hub without the route shows nothing rather than an error.
    retry: false,
  })
}

/** KeptModules is the "not deployed, data kept" section of /admin; nothing at all while the list is empty. */
export function KeptModules() {
  const { t } = useTranslation()
  const kept = useKeptModules()
  const [open, setOpen] = useState<string | null>(null)
  const list = kept.data ?? []
  if (list.length === 0) return null
  return (
    <>
      <Section header={t('admin.kept')} id="admin-kept" footer={t('admin.kept.footer')}>
        {list.map((k) => (
          <Row
            key={k.id}
            onClick={() => setOpen(k.id)}
            className="min-h-[68px] [--row-inset:72px]"
            leading={<ModuleTile id={k.id} size="md" />}
            title={<span dir="ltr" className="font-mono">{k.id}</span>}
            subtitle={
              <span className="inline-flex items-center gap-1.5">
                <StatusDot tone="warning" />
                <span>{t('admin.kept.row', { count: count(k.kept_in) })}</span>
              </span>
            }
            subtitleLines={1}
            chevron
          />
        ))}
      </Section>
      <WipeSheet id={open} onClose={() => setOpen(null)} />
    </>
  )
}

function WipeSheet({ id, onClose }: { id: string | null; onClose: () => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const shown = useSticky(id)
  return (
    <Sheet open={!!id} onClose={onClose} title={shown ? t('admin.kept.wipe.title', { module: quote(shown, lang) }) : ''}>
      {shown && <WipeBody key={shown} id={shown} onDone={onClose} />}
    </Sheet>
  )
}

function WipeBody({ id, onDone }: { id: string; onDone: () => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const [job, setJob] = useState<string>()
  const [ok, setOk] = useState(false)
  const name = quote(id, lang)

  const wiped = () => {
    void qc.invalidateQueries({ queryKey: qk.adminModules })
    toast(t('admin.kept.wiped', { module: name }))
  }
  const wipe = async () => {
    setBusy(true)
    setError(undefined)
    try {
      // Wrapped, so a 204 (nothing was kept: the families are free at once) is not taken for a cancelled step-up.
      const res = await withStepUp(
        async () => ({ job: await api.del<Job | undefined>(`/admin/modules/${seg(id)}`, { confirm: typed.trim() }, { query: { data: 'wipe' } }) }),
        t('stepup.action.wipe', { module: name }),
      )
      if (!res) return
      if (res.job?.id) {
        qc.setQueryData(qk.job(res.job.id), res.job)
        setJob(res.job.id)
        return
      }
      wiped()
      onDone()
    } catch (err) {
      setError(errorText(err, t))
    } finally {
      setBusy(false)
    }
  }

  if (job) {
    return (
      <>
        <JobView
          jobId={job}
          doneText={t('job.done.wipe', { module: name })}
          onEnd={(j) => {
            void qc.invalidateQueries({ queryKey: qk.adminModules })
            if (j.state === 'succeeded') {
              setOk(true)
              wiped()
            }
          }}
        />
        {/* Closing never stops the job; Done after it worked. */}
        {ok && (
          <SheetFooter>
            <Button variant="filled" size="lg" onClick={onDone}>
              {t('common.done')}
            </Button>
          </SheetFooter>
        )}
      </>
    )
  }

  return (
    <div>
      <p className="prose-ru mb-5 px-1 type-subheadline text-label-2">{t('admin.kept.wipe.text', { module: name })}</p>
      <TextField
        label={t('admin.kept.wipe.type', { id })}
        value={typed}
        onChange={(e) => setTyped(e.target.value)}
        placeholder={id}
        mono
        autoComplete="off"
        autoCapitalize="none"
        autoCorrect="off"
        spellCheck={false}
      />
      {error && (
        <p role="alert" className="mt-3 px-1 type-footnote text-danger-text">
          {error}
        </p>
      )}
      <SheetFooter>
        <Button variant="destructive-filled" size="lg" disabled={typed.trim() !== id} loading={busy} onClick={() => void wipe()}>
          {t('admin.kept.wipe.button')}
        </Button>
        <ButtonLink to={`/admin/deploy?module=${encodeURIComponent(id)}`} variant="plain" size="lg">
          {t('admin.kept.install')}
        </ButtonLink>
      </SheetFooter>
    </div>
  )
}

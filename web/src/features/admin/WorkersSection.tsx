import {
  ActionSheet,
  api,
  Button,
  CheckList,
  cn,
  errorText,
  fmtTime,
  isApiError,
  Row,
  RowValue,
  Section,
  seg,
  Sheet,
  SheetFooter,
  toast,
  useLang,
  useNow,
  useStepUp,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { CircleStop } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { MetaLine } from '@/components/ui/meta-line'
import { PersonCircle } from '@/components/ui/people'
import { dialogsClosed } from '@/lib/dialogs'
import type { AdminWorker, AdminWorkers } from '@/lib/types'

// The sessions of a module that declares workers, for the superadmin on the module's page (/admin/modules/:id,
// FORKS.md Part W, the picks WA2 and WB1): how many may run at once (a value row that opens a picker sheet, then
// step-up), and the ones that run, each a row of the card grid: the person's circle in their family's colour, the
// name, the meta line «family · since 12:10 · stays open until 13:00» (it breaks between its parts and never starts a
// line with «·»), and a stop glyph button that opens the stop confirmation, then step-up. A module without workers
// (404) shows nothing.

const workersKey = (id: string) => ['admin', 'modules', id, 'workers'] as const

/** useWorkers is the module's workers; null for a module that declares none (404). */
function useWorkers(id: string) {
  return useQuery({
    queryKey: workersKey(id),
    queryFn: async () => {
      try {
        return await api.get<AdminWorkers>(`/admin/modules/${seg(id)}/workers`)
      } catch (err) {
        if (isApiError(err) && err.status === 404) return null
        throw err
      }
    },
  })
}

/** isHeld: the module holds the worker open into the future (`hold_until`, display only). */
const isHeld = (w: Pick<AdminWorker, 'hold_until'>, now: number): boolean => !!w.hold_until && Date.parse(w.hold_until) > now

export function WorkersSection({ moduleId }: { moduleId: string }) {
  const { t } = useTranslation()
  const lang = useLang()
  const now = useNow()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const q = useWorkers(moduleId)
  const [stopping, setStopping] = useState<AdminWorker>()
  const [picker, setPicker] = useState(false)
  const [busy, setBusy] = useState(false)
  const w = q.data
  if (!w) return null
  const list = w.workers ?? []
  // «Sessions · N running» counts the running ones only: a session that starts or stops is not running.
  const running = list.filter((x) => x.state === 'running').length
  // The card has a leading column while sessions are in it, so «Sessions at once» stands at the text column too (P6).
  const column = list.length > 0

  const setLimit = async (limit: number) => {
    setBusy(true)
    try {
      // The picker closes first: the step-up sheet must not cross-fade over it.
      await dialogsClosed()
      const next = await withStepUp(() => api.put<AdminWorkers>(`/admin/modules/${seg(moduleId)}/workers`, { limit }), t('stepup.action.workers_limit'))
      if (next) qc.setQueryData(workersKey(moduleId), next)
    } catch (err) {
      toast(errorText(err, t), 'warning')
    } finally {
      setBusy(false)
    }
  }
  const stop = async (x: AdminWorker) => {
    setStopping(undefined)
    try {
      // The confirmation closes first: the step-up sheet must not cross-fade over it.
      await dialogsClosed()
      const done = await withStepUp(() => api.post(`/admin/modules/${seg(moduleId)}/workers/${seg(x.id)}/stop`, {}), t('stepup.action.worker_stop', { name: x.person }))
      if (done === undefined) return
      qc.setQueryData<AdminWorkers | null>(workersKey(moduleId), (old) => old && { ...old, workers: (old.workers ?? []).map((y) => (y.id === x.id ? { ...y, state: 'stopping' } : y)) })
      toast(t('workers.stopped'))
    } catch (err) {
      toast(errorText(err, t), 'warning')
      if (isApiError(err) && err.status === 404) void qc.invalidateQueries({ queryKey: workersKey(moduleId) })
    }
  }

  const meta = (x: AdminWorker) => [
    x.family,
    t('workers.since', { time: fmtTime(x.since, lang) }),
    x.state === 'stopping'
      ? t('workers.stopping')
      : x.state === 'starting'
        ? t('workers.starting')
        : isHeld(x, now) && x.hold_until && t('workers.held', { time: fmtTime(x.hold_until, lang) }),
  ]

  return (
    <>
      <Section id="workers" header={running > 0 ? t('workers.header.running', { n: running }) : t('workers.header')} footer={t('workers.footer', { max: w.max })} className="mt-8">
        <Row
          iconInset={column}
          leading={column ? <span aria-hidden className="w-[30px]" /> : undefined}
          title={t('workers.limit')}
          trailing={<RowValue className="tabular-nums">{t('workers.limit.value', { n: w.limit })}</RowValue>}
          onClick={() => setPicker(true)}
          disabled={busy}
          chevron
        />
        {list.length === 0 ? (
          <Row title={<span className="text-label-2">{t('workers.empty')}</span>} />
        ) : (
          list.map((x) => {
            const stoppable = x.state !== 'stopping'
            const name = x.person || t('workers.gone')
            return (
              // A tap on the row opens the stop confirmation too; the stop glyph is the same for the keyboard and screen readers.
              <div
                key={x.id}
                data-worker={x.id}
                onClick={stoppable ? () => setStopping(x) : undefined}
                className={cn(
                  'fh-row flex min-h-[60px] w-full items-center gap-3 py-2.5 ps-4 [--row-inset:60px]',
                  stoppable ? 'cursor-pointer pe-[5px] transition-colors duration-75 hover:bg-[color-mix(in_srgb,var(--row-pressed)_45%,transparent)] active:bg-[var(--row-pressed)]' : 'pe-4',
                )}
              >
                <PersonCircle person={{ id: x.id, name, color: x.color ?? undefined }} size={30} />
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="type-body [overflow-wrap:anywhere]">{name}</span>
                  <MetaLine parts={meta(x)} className="type-subheadline text-label-2" />
                </span>
                {stoppable && (
                  <button
                    type="button"
                    aria-label={t('workers.stop.aria', { name })}
                    onClick={(e) => {
                      e.stopPropagation()
                      setStopping(x)
                    }}
                    className="inline-grid size-11 shrink-0 place-items-center rounded-full text-label-2 hover:text-label"
                  >
                    <CircleStop aria-hidden className="size-[22px]" strokeWidth={1.9} />
                  </button>
                )}
              </div>
            )
          })
        )}
      </Section>
      <ActionSheet
        open={!!stopping}
        title={stopping ? t('workers.stop.title', { name: stopping.person || t('workers.gone') }) : ''}
        text={t('workers.stop.text')}
        action={t('workers.stop')}
        onConfirm={() => stopping && void stop(stopping)}
        onCancel={() => setStopping(undefined)}
      />
      <LimitSheet
        key={`${picker}-${w.limit}`}
        open={picker}
        value={w.limit}
        max={w.max}
        onClose={() => setPicker(false)}
        onSave={(n) => {
          setPicker(false)
          void setLimit(n)
        }}
      />
    </>
  )
}

/** LimitSheet is the picker of WA2: «1 session … N sessions», a checkmark list, and «Save». */
function LimitSheet({ open, value, max, onClose, onSave }: { open: boolean; value: number; max: number; onClose: () => void; onSave: (n: number) => void }) {
  const { t } = useTranslation()
  const [pick, setPick] = useState(String(value))
  return (
    <Sheet open={open} onClose={onClose} title={t('workers.limit.title')}>
      <Section footer={t('workers.limit.footer', { max })}>
        <CheckList<string>
          label={t('workers.limit.title')}
          options={Array.from({ length: Math.max(0, max) }, (_, i) => ({ value: String(i + 1), label: t('workers.limit.option', { count: i + 1 }) }))}
          selected={[pick]}
          onToggle={setPick}
        />
      </Section>
      <SheetFooter>
        <Button variant="filled" size="lg" disabled={pick === String(value)} onClick={() => onSave(Number(pick))}>
          {t('workers.limit.save')}
        </Button>
      </SheetFooter>
    </Sheet>
  )
}

import {
  api,
  Button,
  cn,
  ErrorState,
  errorText,
  extra,
  fmtRelative,
  IconTile,
  PasskeyGlyph,
  ResourceTile,
  Section,
  Sheet,
  settle,
  SheetFooter,
  spring,
  Spinner,
  toast,
  useLang,
  useNow,
  useStepUp,
  useRefresh,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { AnimatePresence, motion } from 'motion/react'
import { ChevronDown, CircleCheck, CircleDashed, ShieldCheck, Sparkles, Users } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ModuleTile } from '@/components/ui/tile'
import { jobQuery, qk, type useDisk } from '@/lib/queries'
import { approxGB, fmtBytes, FREE_COLOR, KIND_COLOR, kindOfItem, KINDS, OTHER_COLOR, RESERVE_FILL, type Disk, type ModuleDisk, type Part } from '@/lib/resources'
import { JobView } from './JobView'
import { Bar, Swatch } from './ResourcesParts'
import type { Look } from './ResourcesPage'

// «Диск» and «Семьи» of «Ресурсы», concept A: the server's disk as one stacked bar by kind (iPhone Settings → Storage),
// what can be freed without touching a rollback and «Освободить место» (step-up, then the deployer's job), the hub on
// disk by kind, the modules on disk (image, database, files), the hub's core on disk; and the families, from the
// modules' own reports (CONTRACT.md "Usage"), naming the modules that do not report.

const GIB = 1024 ** 3

type DiskQuery = ReturnType<typeof useDisk>

/** DiskState is the body of a section, or why there is no answer about the disk. */
function DiskState({ q, children }: { q: DiskQuery; children: (d: Disk) => ReactNode }) {
  const { t } = useTranslation()
  const lang = useLang()
  const now = useNow(30_000)
  const refresh = useRefresh()
  return (
    <div>
      {q.data && <p className="mb-3 px-4 type-subheadline text-label-2">{t('res.disk_updated', { ago: fmtRelative(q.data.measured_at, lang, now) })}</p>}
      {!q.data ? (
        q.error && (
          <Section>
            <ErrorState compact text={errorText(q.error, t)} onRetry={() => refresh(qk.disk)} />
          </Section>
        )
      ) : (
        children(q.data)
      )}
    </div>
  )
}

export function DiskSection({ q, look }: { q: DiskQuery; look: Look }) {
  return <DiskState q={q}>{(d) => <DiskBody d={d} look={look} />}</DiskState>
}

export function FamiliesSection({ q, look }: { q: DiskQuery; look: Look }) {
  return <DiskState q={q}>{(d) => <Families d={d} look={look} />}</DiskState>
}

const sumOf = <T,>(xs: T[], f: (x: T) => number) => xs.reduce((s, x) => s + f(x), 0)
const itemBytes = (items: Disk['core'], item: string) => sumOf(items.filter((x) => x.item === item), (x) => x.bytes)

function DiskBody({ d, look }: { d: Disk; look: Look }) {
  const { t } = useTranslation()
  const lang = useLang()
  const [sheet, setSheet] = useState<'confirm' | { job: string }>()
  const qc = useQueryClient()
  /** toJob shows a job once its steps are known; the question, or the page, stays until then. */
  const toJob = async (job: string) => {
    await settle(qc, () => [extra(jobQuery(job))])
    setSheet({ job })
  }
  const mem = (n: number) => fmtBytes(n, lang)
  const kindName = (k: (typeof KINDS)[number]) => t(`res.kind.${k}`)
  const parts: Part[] = [
    ...KINDS.map((k) => ({ key: k, name: kindName(k), color: KIND_COLOR[k], value: d.hub[k] })),
    { key: 'other', name: t('res.chip.other'), color: OTHER_COLOR, value: d.other },
    { key: 'reserve', name: t('res.reserve'), color: RESERVE_FILL, value: d.disk.reserved },
    { key: 'free', name: t('res.chip.free'), color: FREE_COLOR, value: d.disk.free },
  ]
  const modules = [...d.modules].sort((a, b) => b.total - a.total)
  const maxModule = Math.max(1, ...modules.map((m) => m.total))
  const join = (xs: (string | false)[]) => xs.filter(Boolean).join(' · ')
  const dangling = itemBytes(d.core, 'images_dangling')
  const subs: Record<(typeof KINDS)[number], string> = {
    build_cache: join([
      itemBytes(d.core, 'build_cache') > 0 && t('res.sub.build_cache', { value: mem(itemBytes(d.core, 'build_cache')) }),
      itemBytes(d.core, 'builder_cache') > 0 && t('res.sub.builder_cache', { value: mem(itemBytes(d.core, 'builder_cache')) }),
    ]),
    images: dangling > 0 ? `${t('res.sub.images')}; ${t('res.sub.images_dangling', { value: mem(dangling) })}` : t('res.sub.images'),
    data: join([
      sumOf(d.modules, (m) => m.db) > 0 && t('res.sub.data_db', { value: mem(sumOf(d.modules, (m) => m.db)) }),
      itemBytes(d.core, 'data_hub') > 0 && t('res.sub.data_hub', { value: mem(itemBytes(d.core, 'data_hub')) }),
      sumOf(d.modules, (m) => m.files) > 0 && t('res.sub.data_files', { value: mem(sumOf(d.modules, (m) => m.files)) }),
    ]),
    files: t('res.sub.files'),
  }
  const coreTotal = sumOf(d.core, (x) => x.bytes)
  const reclaimOf = (item: string) => itemBytes(d.reclaimable.items, item)

  return (
    <>
      {/* The server's disk, by kind. */}
      <Section label={t('res.disk')} cardClassName="px-4 pt-3.5 pb-3.5">
        <div className="flex items-baseline gap-2">
          <h3 className="type-headline">{t('res.used')}</h3>
          <span className="ms-auto type-subheadline text-label-2 tabular-nums">{t('res.free', { value: mem(d.disk.free) })}</span>
        </div>
        <p className="flex flex-wrap items-baseline gap-x-2">
          <span className="text-[34px] leading-[41px] font-bold tracking-tight tabular-nums">{mem(d.disk.used)}</span>
          <span className="type-callout text-label-2">{t('res.of', { total: mem(d.disk.total) })}</span>
        </p>
        <Bar label={t('res.disk')} parts={parts} shown={mem} />
      </Section>

      <CleanCard d={d} onClean={() => setSheet('confirm')} onShow={toJob} />
      <CleanSheet d={d} open={sheet} onJob={toJob} onClose={() => setSheet(undefined)} />

      {/* The hub on disk by kind, the rest of the server, the reserve, free. */}
      <Section label={t('res.hub_total')} className="mt-6" cardClassName="px-4 py-2">
        <Line strong name={t('res.hub_total')} value={mem(d.hub.total)} />
        {KINDS.filter((k) => d.hub[k] > 0).map((k) => (
          <Line key={k} indent color={KIND_COLOR[k]} name={kindName(k)} value={mem(d.hub[k])} sub={subs[k] || undefined} />
        ))}
        <Line color={OTHER_COLOR} name={t('res.other_server')} value={mem(d.other)} />
        <Line color={RESERVE_FILL} name={t('res.reserve')} value={mem(d.disk.reserved)} />
        <Line color={FREE_COLOR} hollow name={t('res.chip.free')} value={mem(d.disk.free)} />
      </Section>

      {/* The modules on disk. */}
      {modules.length > 0 && (
        <Section header={t('res.disk_modules')} footer={t('res.disk_modules.footer')}>
          {modules.map((m) => (
            <DiskModule key={m.id} m={m} name={look.name(m.id)} share={m.total / maxModule} />
          ))}
        </Section>
      )}

      {/* The hub's core on disk. */}
      {d.core.length > 0 && (
        <Section header={<span className="tabular-nums">{t('res.disk_core', { value: mem(coreTotal) })}</span>}>
          {[...d.core]
            .sort((a, b) => b.bytes - a.bytes)
            .map((c) => (
              <div key={c.item} className="fh-row flex min-h-11 items-center gap-3 px-4 py-2 [--row-inset:44px]">
                <Swatch color={KIND_COLOR[kindOfItem(c.item)]} />
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="type-body">{t(`res.item.${c.item}`, { defaultValue: c.item })}</span>
                  <ItemNote item={c.item} />
                  {reclaimOf(c.item) > 0 && <span className="type-footnote text-label-2 tabular-nums">{t('res.reclaimable_part', { value: mem(reclaimOf(c.item)) })}</span>}
                </span>
                <span className="shrink-0 type-body font-semibold tabular-nums">{mem(c.bytes)}</span>
              </div>
            ))}
        </Section>
      )}
    </>
  )
}

/** ItemNote is an item's footnote, when it has one: the server's Docker build cache says it is shared by the whole server. */
function ItemNote({ item }: { item: string }) {
  const { t } = useTranslation()
  const note = t(`res.item.${item}.note`, { defaultValue: '' })
  return note ? <span className="type-footnote text-label-2">{note}</span> : null
}

/**
 * CleanCard is what can go without touching a rollback, with «Освободить место»; while the job runs, its progress; and
 * right after a clean that left little behind, what it freed.
 */
function CleanCard({ d, onClean, onShow }: { d: Disk; onClean: () => void; onShow: (job: string) => Promise<void> }) {
  const { t } = useTranslation()
  const lang = useLang()
  const now = useNow(30_000)
  if (d.clean.running) {
    return (
      <Section className="mt-4">
        <div className="flex items-center gap-3 px-4 py-3.5">
          <span className="inline-flex size-[30px] shrink-0 items-center justify-center">
            <Spinner size="sm" />
          </span>
          <div className="min-w-0 flex-1 type-headline">{t('res.cleaning')}</div>
          {d.clean.job && (
            <Button variant="tinted" size="sm" onClick={() => void onShow(d.clean.job ?? '')}>
              {t('res.cleaning.show')}
            </Button>
          )}
        </div>
      </Section>
    )
  }
  if (d.clean.last && d.reclaimable.total < GIB) {
    return (
      <Section className="mt-4">
        <div className="flex items-center gap-3 px-4 py-3.5">
          <IconTile icon={CircleCheck} color="green" />
          <div className="min-w-0 flex-1">
            <div className="type-headline tabular-nums">{t('res.cleaned', { value: fmtBytes(d.clean.last.freed, lang) })}</div>
            <div className="type-subheadline text-label-2">{t('res.cleaned.text', { ago: fmtRelative(d.clean.last.at, lang, now) })}</div>
          </div>
        </div>
      </Section>
    )
  }
  return (
    <Section className="mt-4">
      <div className="flex items-center gap-3 px-4 pt-3.5 pb-2">
        <IconTile icon={Sparkles} color="blue" />
        <div className="min-w-0 flex-1">
          <div className="type-headline tabular-nums">{t('res.reclaim', { value: approxGB(d.reclaimable.total, lang) })}</div>
          <div className="type-subheadline text-label-2">{t('res.reclaim.text')}</div>
        </div>
      </div>
      <div className="px-4 pb-4 ps-[58px]">
        <Button variant="tinted" size="sm" disabled={d.reclaimable.total <= 0} onClick={onClean}>
          {t('res.reclaim.button')}
        </Button>
      </div>
    </Section>
  )
}

/**
 * CleanSheet confirms «free up space» (what goes, with sizes, and what stays), takes the passkey (step-up), starts the
 * deployer's job and follows it with the job view. Closing never stops the job.
 */
function CleanSheet({ d, open, onJob, onClose }: { d: Disk; open?: 'confirm' | { job: string }; onJob: (job: string) => Promise<void>; onClose: () => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const refresh = useRefresh()
  const { withStepUp } = useStepUp()
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState<string>()
  const value = approxGB(d.reclaimable.total, lang)
  const job = typeof open === 'object' ? open.job : undefined

  const run = async () => {
    setBusy(true)
    try {
      const res = await withStepUp(() => api.post<{ job: string }>('/admin/resources/disk/clean', {}), t('res.clean.stepup', { value }))
      if (!res) return
      await Promise.all([refresh(qk.disk), onJob(res.job)])
    } catch (err) {
      toast(errorText(err, t), 'warning')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Sheet open={!!open} onClose={onClose} title={job ? t('res.clean.job') : t('res.clean.title', { value })} dismissible={!busy}>
      {job ? (
        <>
          <JobView
            key={job}
            jobId={job}
            doneText={t('res.clean.done')}
            onEnd={async (j) => {
              await refresh(qk.disk)
              if (j.state === 'succeeded') setDone(j.id)
            }}
          />
          {done === job && (
            <SheetFooter>
              <Button variant="filled" size="lg" onClick={onClose}>
                {t('common.done')}
              </Button>
            </SheetFooter>
          )}
        </>
      ) : (
        <>
          <p className="px-1 type-body text-label-2">{t('res.clean.text')}</p>
          <Section className="mt-3">
            {d.reclaimable.items.map((it) => (
              <div key={it.item} className="fh-row flex min-h-11 items-center gap-3 px-4 py-2.5">
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="type-body">{t(`res.clean.item.${it.item}`, { defaultValue: t(`res.item.${it.item}`, { defaultValue: it.item }) })}</span>
                  <ItemNote item={it.item} />
                </span>
                <span className="shrink-0 type-body font-semibold tabular-nums">{fmtBytes(it.bytes, lang)}</span>
              </div>
            ))}
            <div className="flex min-h-11 items-center gap-3 border-t border-separator px-4 py-2.5">
              <span className="min-w-0 flex-1 type-headline">{t('res.clean.total')}</span>
              <span className="shrink-0 type-headline tabular-nums">{fmtBytes(d.reclaimable.total, lang)}</span>
            </div>
          </Section>
          <p className="mt-4 flex gap-2.5 px-1 type-subheadline text-label-2">
            <ShieldCheck aria-hidden className="mt-px size-5 shrink-0 text-success" strokeWidth={2} />
            <span>{t('res.clean.keeps')}</span>
          </p>
          <SheetFooter>
            <div className="flex flex-col gap-2">
              <Button variant="filled" size="lg" loading={busy} icon={<PasskeyGlyph className="size-5" />} onClick={() => void run()}>
                {t('res.clean.button')}
              </Button>
              <Button variant="plain" size="lg" disabled={busy} onClick={onClose}>
                {t('common.cancel')}
              </Button>
            </div>
          </SheetFooter>
        </>
      )}
    </Sheet>
  )
}

/** Line is one number line of the disk card: the hub (strong), its kinds (indented), the rest, the reserve, free. */
function Line({ name, value, sub, color, hollow, strong, indent }: { name: string; value: string; sub?: string; color?: string; hollow?: boolean; strong?: boolean; indent?: boolean }) {
  return (
    <div className={cn('flex gap-2.5 py-1.5 tabular-nums', strong && 'items-center', indent && 'ps-3')}>
      {color && <Swatch color={color} hollow={hollow} className="mt-[5px]" />}
      <span className="flex min-w-0 flex-1 flex-col">
        <span className={strong ? 'type-headline' : 'type-body'}>{name}</span>
        {sub && <span className="type-footnote text-label-2">{sub}</span>}
      </span>
      <span className={cn('shrink-0 text-end', strong ? 'text-[22px] leading-7 font-bold' : 'type-body font-semibold')}>{value}</span>
    </div>
  )
}

/** DiskModule is a module on disk: its total and a small bar of its image and its data, opening into the parts. */
function DiskModule({ m, name, share }: { m: ModuleDisk; name: string; share: number }) {
  const { t } = useTranslation()
  const lang = useLang()
  const [open, setOpen] = useState(false)
  const mem = (n: number) => fmtBytes(n, lang)
  const id = `disk-${m.id}`
  const data = m.db + m.files
  const summary = [t('res.part.image', { value: mem(m.image) }), m.db > 0 && t('res.part.db', { value: mem(m.db) }), m.files > 0 && t('res.part.files', { value: mem(m.files) })]
    .filter(Boolean)
    .join(' · ')
  return (
    <div className="fh-row [--row-inset:60px]">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen((o) => !o)}
        aria-label={t('res.disk_module', { name, value: mem(m.total) })}
        className="flex min-h-[64px] w-full items-center gap-3 px-4 py-2.5 text-start outline-offset-[-2px] transition-colors duration-75 hover:bg-[color-mix(in_srgb,var(--row-pressed)_45%,transparent)] active:bg-[var(--row-pressed)]"
      >
        <ModuleTile id={m.id} size="sm" />
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate type-body">{name}</span>
          <span className="type-subheadline text-label-2 tabular-nums">{summary}</span>
          <span aria-hidden className="mt-1.5 flex h-1.5 gap-[2px]" style={{ width: `${Math.max(3, share * 100)}%` }}>
            <span className="h-full min-w-[3px] rounded-full" style={{ flexGrow: m.image, flexBasis: 0, background: KIND_COLOR.images }} />
            {data > 0 && <span className="h-full min-w-[3px] rounded-full" style={{ flexGrow: data, flexBasis: 0, background: KIND_COLOR.data }} />}
          </span>
        </span>
        <span className="shrink-0 type-body font-semibold tabular-nums">{mem(m.total)}</span>
        <motion.span animate={{ rotate: open ? 180 : 0 }} transition={spring.snappy} className="inline-flex text-label-3">
          <ChevronDown aria-hidden className="size-5" strokeWidth={2.5} />
        </motion.span>
      </button>
      <AnimatePresence initial={false}>
        {open && (
          <motion.div id={id} initial={{ height: 0, opacity: 0 }} animate={{ height: 'auto', opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={spring.smooth} className="overflow-hidden">
            <div className="bg-[color-mix(in_srgb,var(--fill)_40%,transparent)] ps-[60px] pe-4 pb-2">
              <ModulePart color={KIND_COLOR.images} name={t('res.image')} value={mem(m.image)} sub={t('res.image.versions', { count: m.image_versions })} />
              {m.db > 0 && <ModulePart color={KIND_COLOR.data} name={t('res.db')} value={mem(m.db)} />}
              {m.files > 0 && <ModulePart color={KIND_COLOR.data} name={t('res.files')} value={mem(m.files)} />}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  )
}

function ModulePart({ color, name, value, sub }: { color: string; name: string; value: string; sub?: string }) {
  return (
    <div className="flex gap-2.5 border-t border-separator py-2.5 first:border-t-0">
      <Swatch color={color} className="mt-[5px]" />
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="type-body">{name}</span>
        {sub && <span className="type-footnote text-label-2">{sub}</span>}
      </span>
      <span className="shrink-0 type-body font-semibold tabular-nums">{value}</span>
    </div>
  )
}

// ---------------------------------------------------------------- Семьи

/** Families are the families on disk: each module that declares `usage` reports its own bytes per family. */
function Families({ d, look }: { d: Disk; look: Look }) {
  const { t } = useTranslation()
  const lang = useLang()
  const mem = (n: number) => fmtBytes(n, lang)
  const families = [...d.families.items].sort((a, b) => b.bytes - a.bytes)
  const maxFamily = Math.max(1, ...families.map((f) => f.bytes))
  const silent = d.families.not_reporting.map((id) => look.name(id))
  return (
    <Section id="res-families" header={t('res.families')} footer={t('res.families.footer')}>
      {families.length === 0 && (
        <div className="fh-row flex gap-3 px-4 py-3 [--row-inset:60px]">
          <IconTile icon={Users} color="gray" />
          <div className="min-w-0 flex-1">
            <div className="type-body">{t('res.families.empty')}</div>
            <div className="type-subheadline text-label-2">{t('res.families.empty.text')}</div>
          </div>
        </div>
      )}
      {families.map((f) => {
        const top = [...f.modules].sort((a, b) => b.bytes - a.bytes)
        const shown = top.slice(0, 3).map((x) => `${look.name(x.id)} ${mem(x.bytes)}`)
        return (
          <div key={f.family_id} className="fh-row flex gap-3 px-4 py-3 [--row-inset:60px]">
            <ResourceTile id={f.family_id} icon={Users} size="sm" />
            <div className="min-w-0 flex-1">
              <div className="flex items-baseline gap-3">
                <span className="min-w-0 flex-1 truncate type-body">{f.name}</span>
                <span className="shrink-0 type-body font-semibold tabular-nums">{mem(f.bytes)}</span>
              </div>
              {f.bytes > 0 && (
                <div aria-hidden className="mt-1.5 flex h-1.5 gap-[2px]" style={{ width: `${Math.max(4, (f.bytes / maxFamily) * 100)}%` }}>
                  {top
                    .filter((x) => x.bytes > 0)
                    .map((x) => (
                      <span key={x.id} className="h-full min-w-[2px] rounded-full" style={{ flexGrow: x.bytes, flexBasis: 0, background: look.color(x.id) }} />
                    ))}
                </div>
              )}
              {shown.length > 0 && (
                <div className="mt-1 type-subheadline text-label-2 tabular-nums">
                  {shown.join(' · ')}
                  {top.length > 3 && ` · ${t('res.families.more', { count: top.length - 3 })}`}
                </div>
              )}
            </div>
          </div>
        )
      })}
      <div className="fh-row flex gap-3 px-4 py-3 [--row-inset:60px]">
        <span aria-hidden className="inline-flex size-[30px] shrink-0 items-center justify-center rounded-sm bg-fill">
          <Swatch color={OTHER_COLOR} />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex items-baseline gap-3">
            <span className="min-w-0 flex-1 type-body">{t('res.families.shared')}</span>
            <span className="shrink-0 type-body font-semibold tabular-nums">{mem(d.families.shared)}</span>
          </div>
          <div className="type-subheadline text-label-2">{t('res.families.shared.text')}</div>
        </div>
      </div>
      {silent.length > 0 && (
        <div className="fh-row flex gap-3 px-4 py-3 [--row-inset:60px]">
          <IconTile icon={CircleDashed} color="gray" />
          <div className="min-w-0 flex-1">
            <div className="type-body">{t('res.families.silent')}</div>
            <div className="type-subheadline text-label-2">{silent.join(', ')}</div>
          </div>
        </div>
      )}
    </Section>
  )
}

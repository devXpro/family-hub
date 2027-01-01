import { cn, ErrorState, errorText, languageInfo, Page, Section, SegmentedControl, spring, useIsDesktop, useLang, useNow, PageBars, useRefresh, Skeleton } from '@devxpro/mcp-gatekeeper-ui'
import { AnimatePresence, motion } from 'motion/react'
import { Boxes, ChevronDown, Gauge, HardDrive, Users, type LucideIcon } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router'
import { ModuleTile } from '@/components/ui/tile'
import { qk, useAdminModules, useDisk, useResourceHistory, useResources } from '@/lib/queries'
import {
  colorMap,
  CORE_COLOR,
  coreGroup,
  cpuSplit,
  fmtBytes,
  fmtCpu,
  FREE_COLOR,
  gradientOf,
  moduleGroups,
  OTHER_COLOR,
  RESERVE_FILL,
  worstLevel,
  type Disk,
  type Part,
  type ResContainer,
  type ResGroup,
  type Resources,
} from '@/lib/resources'
import { adminName } from '@/lib/tabs'
import { DiskSection, FamiliesSection } from './ResourcesDisk'
import { Bar, Chips, ContainerItem, LevelWords, Swatch } from './ResourcesParts'

// «Ресурсы» (/admin/resources, DESIGN.md §8.7), concept A «Хранилище» in four sections (N1a): «Обзор» (the server's
// memory, CPU and disk as thick stacked bars split by module, iPhone Settings → Storage, and the whole hub), «Модули»
// (each module opening in place into its containers against their own limits, then the hub's own core), «Диск» and
// «Семьи» (ResourcesDisk.tsx). On a phone the sections are a sub-tab bar right above the app's tab bar; from 1024 px a
// segmented control under the title. `?tab=` keeps the section. Memory and CPU are polled every 2 s while «Обзор» or
// «Модули» is on screen; the disk is read on open and every 60 s.

export type ResTab = 'overview' | 'modules' | 'disk' | 'families'

const TABS: { id: ResTab; icon: LucideIcon }[] = [
  { id: 'overview', icon: Gauge },
  { id: 'modules', icon: Boxes },
  { id: 'disk', icon: HardDrive },
  { id: 'families', icon: Users },
]

const asTab = (v: string | null): ResTab => (TABS.some((x) => x.id === v) ? (v as ResTab) : 'overview')

/** Look is what every section needs to draw a module: its name and its colour on the bars. */
export interface Look {
  name: (id: string) => string
  color: (id: string) => string
}

export function ResourcesPage() {
  const { t } = useTranslation()
  const lang = useLang()
  const desktop = useIsDesktop()
  const [params, setParams] = useSearchParams()
  const tab = asTab(params.get('tab'))
  const live = tab === 'overview' || tab === 'modules'
  const res = useResources(live)
  const disk = useDisk()
  const modules = useAdminModules()
  const colors = useStableColors(res.data ? moduleGroups(res.data).map((g) => g.id) : (disk.data?.modules ?? []).map((m) => m.id))
  const look: Look = {
    name: (id) => {
      const m = modules.data?.find((x) => x.id === id)
      return m ? adminName(m, lang) : id
    },
    color: (id) => colors[id] ?? CORE_COLOR,
  }
  const pick = (next: ResTab) => {
    const p = new URLSearchParams(params)
    if (next === 'overview') p.delete('tab')
    else p.set('tab', next)
    setParams(p, { replace: true })
    window.scrollTo(0, 0)
  }

  return (
    <>
      <Page title={t('res.title')} back={{ to: '/admin', label: t('tab.admin') }}>
        {desktop && (
          <SegmentedControl<ResTab>
            label={t('res.sections')}
            value={tab}
            onChange={pick}
            options={TABS.map((x) => ({ value: x.id, label: t(`res.tab.${x.id}`) }))}
            className="mb-6 max-w-[520px]"
          />
        )}
        {tab === 'disk' ? (
          <DiskSection q={disk} look={look} />
        ) : tab === 'families' ? (
          <FamiliesSection q={disk} look={look} />
        ) : (
          <Live q={res} render={(r) => (tab === 'overview' ? <Overview r={r} d={disk.data} look={look} /> : <ModulesPart r={r} look={look} />)} />
        )}
        {/* room for the sub-tabs over the tab bar */}
        {!desktop && <div aria-hidden className="h-16" />}
      </Page>
      {/* Beside the page, not in it: what slides in would carry the bar along. */}
      {!desktop && <SubTabs tab={tab} onChange={pick} />}
    </>
  )
}

/**
 * useStableColors gives each module its colour by its place in the sorted ids (as on the iPhone), kept while the set of modules stays the same, so
 * two modules that swap places in a live sample do not swap colours.
 */
function useStableColors(ids: string[]): Record<string, string> {
  const key = [...ids].sort().join('\n')
  const [kept, setKept] = useState({ key, map: colorMap(ids) })
  if (kept.key !== key) setKept({ key, map: colorMap(ids) })
  return kept.key === key ? kept.map : colorMap(ids)
}

/** ResourcesBars is the page on its way: the sections' switch and a tall card. */
export function ResourcesBars() {
  const { t } = useTranslation()
  const desktop = useIsDesktop()
  return (
    <>
      <PageBars title={t('res.title')} back={{ to: '/admin', label: t('tab.admin') }} sections={[]}>
        {desktop && <Skeleton className="mb-6 h-9 w-full max-w-[520px] rounded-md" />}
        <Skeleton className="mb-3 ms-4 h-3 w-52" />
        <div className="flex flex-col gap-5 rounded-lg bg-surface-1 px-4 py-5">
          {[0, 1, 2].map((i) => (
            <div key={i} className="flex flex-col gap-3">
              <Skeleton className="h-3.5 w-24" />
              <Skeleton className="h-7 w-40" />
              <Skeleton className="h-5 w-full" />
            </div>
          ))}
        </div>
      </PageBars>
      {/* the sub-tabs over the tab bar */}
      {!desktop && (
        <div className="fixed inset-x-0 bottom-[var(--tab-bar-clear,0px)] z-30 flex h-[46px] items-center justify-around material hairline-t border-b border-separator">
          {TABS.map((x) => (
            <Skeleton key={x.id} className="h-3 w-16" />
          ))}
        </div>
      )}
    </>
  )
}

/** Live is the section, or why there is no live answer (the deployer is down: 503). */
function Live({ q, render }: { q: ReturnType<typeof useResources>; render: (r: Resources) => ReactNode }) {
  const { t } = useTranslation()
  const refresh = useRefresh()
  if (!q.data) {
    return (
      q.error && (
        <Section>
          <ErrorState compact text={errorText(q.error, t)} onRetry={() => refresh(qk.resources)} />
        </Section>
      )
    )
  }
  return <>{render(q.data)}</>
}

/** LiveLine is the live dot and the time of the last sample. */
function LiveLine({ at }: { at: string }) {
  const { t } = useTranslation()
  const lang = useLang()
  const time = new Intl.DateTimeFormat(languageInfo(lang).locale, { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' }).format(new Date(at))
  return (
    <p className="mb-3 flex items-center gap-2 px-4 type-subheadline text-label-2">
      <span aria-hidden className="relative inline-flex size-2.5 shrink-0">
        <span className="absolute inset-0 animate-ping rounded-full bg-success opacity-60 motion-reduce:hidden" />
        <span className="relative inline-flex size-2.5 rounded-full bg-success" />
      </span>
      <span className="tabular-nums">{t('res.live', { time, seconds: 2 })}</span>
    </p>
  )
}

// ---------------------------------------------------------------- Обзор

function Overview({ r, d, look }: { r: Resources; d?: Disk; look: Look }) {
  const { t } = useTranslation()
  const lang = useLang()
  const mods = moduleGroups(r)
  const core = coreGroup(r)
  const cpuFree = Math.max(0, 100 - r.host.cpu)
  const mem = (n: number) => fmtBytes(n, lang)
  const cpu = (n: number) => fmtCpu(n, lang)

  const corePart = (value: number): Part[] => (core ? [{ key: 'core', name: t('res.core'), color: CORE_COLOR, value }] : [])
  const other: Part = { key: 'other', name: t('res.chip.other'), color: OTHER_COLOR, value: 0 }
  const free: Part = { key: 'free', name: t('res.chip.free'), color: FREE_COLOR, value: 0 }
  const modPart = (g: ResGroup & { id: string }, value: number): Part => ({ key: g.id, name: look.name(g.id), color: look.color(g.id), value })
  const memParts: Part[] = [...mods.map((g) => modPart(g, g.mem)), ...corePart(core?.mem ?? 0), { ...other, value: r.other.mem }, { ...free, value: r.host.mem_free }]
  const { big, small } = cpuSplit(mods)
  const rest: Part | undefined = small.length
    ? { key: 'rest', name: t('res.chip.rest'), color: gradientOf(small.map((g) => look.color(g.id))), value: small.reduce((s, g) => s + g.cpu, 0) }
    : undefined
  const cpuParts: Part[] = [...big.map((g) => modPart(g, g.cpu)), ...(rest ? [rest] : []), ...corePart(core?.cpu ?? 0), { ...other, value: r.other.cpu }, { ...free, value: cpuFree }]
  const chips: Part[] = [...mods.map((g) => modPart(g, 0)), ...corePart(0), ...(rest ? [rest] : []), other, free]

  return (
    <>
      <LiveLine at={r.sampled_at} />
      <Section label={t('res.server')} cardClassName="px-4 pt-3.5 pb-3">
        <div className="flex items-baseline justify-between gap-3">
          <h2 className="type-title-3 font-semibold">{t('res.server')}</h2>
          <span className="type-subheadline text-label-2 tabular-nums">
            {t('res.cores', { count: r.host.cpus })} · {mem(r.host.mem_total)}
          </span>
        </div>
        <Meter
          title={t('res.memory')}
          big={mem(r.host.mem_used)}
          of={t('res.of', { total: mem(r.host.mem_total) })}
          free={t('res.free', { value: mem(r.host.mem_free) })}
          parts={memParts}
          shown={mem}
        />
        <Meter
          title={t('res.cpu')}
          big={cpu(r.host.cpu)}
          of={t('res.of_cores', { count: r.host.cpus })}
          free={t('res.free', { value: cpu(cpuFree) })}
          parts={cpuParts}
          shown={cpu}
        />
        {d && <DiskMini d={d} />}
        <Chips parts={chips} className="mt-3.5" />
        <div className="mt-3 flex items-center gap-3 border-t border-separator pt-3">
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="type-headline">{t('res.hub_total')}</span>
            <span className="type-footnote text-label-2">{t('res.containers', { count: r.hub.containers })}</span>
          </span>
          <span className="text-end tabular-nums">
            <span className="block text-[20px] leading-7 font-bold">
              {mem(r.hub.mem)} · {cpu(r.hub.cpu)}
            </span>
            {d && <span className="block type-subheadline text-label-2">{t('res.on_disk', { value: mem(d.hub.total) })}</span>}
          </span>
        </div>
      </Section>
    </>
  )
}

/** Meter is one resource of the server: the headline, what is free, and the thick stacked bar. */
function Meter({ title, big, of, free, parts, shown }: { title: string; big: string; of: string; free: string; parts: Part[]; shown: (n: number) => string }) {
  return (
    <div className="mt-4">
      <div className="flex items-baseline gap-2">
        <h3 className="type-headline">{title}</h3>
        <span className="ms-auto type-subheadline text-label-2 tabular-nums">{free}</span>
      </div>
      <p className="flex flex-wrap items-baseline gap-x-2">
        <span className="text-[34px] leading-[41px] font-bold tracking-tight tabular-nums">{big}</span>
        <span className="type-callout text-label-2">{of}</span>
      </p>
      <Bar label={title} parts={parts} shown={shown} />
    </div>
  )
}

/** DiskMini is the overview's thin disk bar: the hub, the rest of the server, the reserve (hatched), free. */
function DiskMini({ d }: { d: Disk }) {
  const { t } = useTranslation()
  const lang = useLang()
  const mem = (n: number) => fmtBytes(n, lang)
  const parts: Part[] = [
    { key: 'hub', name: t('res.hub'), color: 'var(--label-2)', value: d.hub.total },
    { key: 'other', name: t('res.chip.other'), color: OTHER_COLOR, value: d.other },
    { key: 'reserve', name: t('res.reserve'), color: RESERVE_FILL, value: d.disk.reserved },
    { key: 'free', name: t('res.chip.free'), color: FREE_COLOR, value: d.disk.free },
  ]
  return (
    <div className="mt-4">
      <div className="flex flex-wrap items-baseline gap-x-2 tabular-nums">
        <h3 className="type-headline">{t('res.disk')}</h3>
        <span className="type-body font-semibold">{mem(d.disk.used)}</span>
        <span className="type-subheadline text-label-2">{t('res.of', { total: mem(d.disk.total) })}</span>
        <span className="ms-auto type-subheadline text-label-2">{t('res.free', { value: mem(d.disk.free) })}</span>
      </div>
      <Bar thin label={t('res.disk')} parts={parts} shown={mem} />
    </div>
  )
}

// ---------------------------------------------------------------- Модули

function ModulesPart({ r, look }: { r: Resources; look: Look }) {
  const { t } = useTranslation()
  const lang = useLang()
  const now = useNow(60_000)
  const history = useResourceHistory()
  const mods = moduleGroups(r)
  const core = coreGroup(r)
  const maxModule = Math.max(1, ...mods.map((g) => g.mem))
  const historyOf = (name: string) => history.data?.groups.flatMap((g) => g.containers).find((c) => c.name === name)?.history

  return (
    <>
      <LiveLine at={r.sampled_at} />
      <Section header={t('res.modules.header')} footer={t('res.modules.footer')}>
        {mods.length === 0 ? (
          <p className="px-4 py-3 type-body text-label-2">{t('admin.modules.empty.title')}</p>
        ) : (
          mods.map((g) => <ModuleItem key={g.id} g={g} look={look} share={g.mem / maxModule} now={now} historyOf={historyOf} />)
        )}
      </Section>
      {core && (
        <Section
          header={
            <span className="inline-flex items-center gap-2">
              <Swatch color={CORE_COLOR} />
              <span className="tabular-nums">{t('res.core.header', { mem: fmtBytes(core.mem, lang), cpu: fmtCpu(core.cpu, lang) })}</span>
            </span>
          }
        >
          {core.containers.map((c) => (
            <ContainerItem key={c.name} c={c} now={now} history={historyOf(c.name)} />
          ))}
        </Section>
      )}
    </>
  )
}

function ModuleItem({
  g,
  look,
  share,
  now,
  historyOf,
}: {
  g: ResGroup & { id: string }
  look: Look
  share: number
  now: number
  historyOf: (name: string) => ResContainer['history']
}) {
  const { t } = useTranslation()
  const lang = useLang()
  const [open, setOpen] = useState(false)
  const level = worstLevel(g.containers)
  const id = `res-${g.id}`
  return (
    <div className="fh-row [--row-inset:60px]">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen((o) => !o)}
        className="flex min-h-[64px] w-full items-center gap-3 px-4 py-2.5 text-start outline-offset-[-2px] transition-colors duration-75 hover:bg-[color-mix(in_srgb,var(--row-pressed)_45%,transparent)] active:bg-[var(--row-pressed)]"
      >
        <ModuleTile id={g.id} size="sm" />
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate type-body">{look.name(g.id)}</span>
          {level !== 'ok' ? <LevelWords level={level} /> : <span className="type-subheadline text-label-2">{t('res.containers', { count: g.containers.length })}</span>}
          <span aria-hidden className="mt-1.5 block h-1.5 rounded-full" style={{ width: `${Math.max(2, share * 100)}%`, background: look.color(g.id) }} />
        </span>
        <span className="flex shrink-0 flex-col items-end">
          <span className="type-body font-semibold tabular-nums">{fmtBytes(g.mem, lang)}</span>
          <span className="type-subheadline text-label-2 tabular-nums">{t('res.cpu_short', { value: fmtCpu(g.cpu, lang) })}</span>
        </span>
        <motion.span animate={{ rotate: open ? 180 : 0 }} transition={spring.snappy} className="inline-flex text-label-3">
          <ChevronDown aria-hidden className="size-5" strokeWidth={2.5} />
        </motion.span>
      </button>
      <AnimatePresence initial={false}>
        {open && (
          <motion.div id={id} initial={{ height: 0, opacity: 0 }} animate={{ height: 'auto', opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={spring.smooth} className="overflow-hidden">
            <div className="bg-[color-mix(in_srgb,var(--fill)_40%,transparent)]">
              {g.containers.map((c) => (
                <ContainerItem key={c.name} c={c} now={now} history={historyOf(c.name)} />
              ))}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  )
}

// ---------------------------------------------------------------- the sub-tabs (N1a)

/** SubTabs are the page's sections on a phone: a second, smaller tab bar on the material right above the app's own. */
function SubTabs({ tab, onChange }: { tab: ResTab; onChange: (t: ResTab) => void }) {
  const { t } = useTranslation()
  return (
    <div className="fixed inset-x-0 bottom-[var(--tab-bar-clear,0px)] z-30">
      <nav aria-label={t('res.sections')} className="material hairline-t border-b border-separator">
        <ul className="mx-auto flex h-[46px] max-w-[600px] items-stretch px-2">
          {TABS.map((x) => {
            const on = x.id === tab
            return (
              <li key={x.id} className="flex min-w-0 flex-1">
                <button
                  type="button"
                  aria-current={on ? 'page' : undefined}
                  onClick={() => onChange(x.id)}
                  className={cn('relative flex min-w-0 flex-1 items-center justify-center gap-1.5 text-[14px] leading-5 font-semibold', on ? 'text-accent-text' : 'text-label-2')}
                >
                  <x.icon aria-hidden className="size-[18px] shrink-0" strokeWidth={2.25} />
                  <span className="truncate">{t(`res.tab.${x.id}`)}</span>
                  {on && <span aria-hidden className="absolute inset-x-3 top-0 h-[3px] rounded-b-full bg-accent" />}
                </button>
              </li>
            )
          })}
        </ul>
      </nav>
    </div>
  )
}

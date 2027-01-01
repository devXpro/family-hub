import { cn, IconTile, useLang } from '@devxpro/mcp-gatekeeper-ui'
import { Box, Cloud, Cog, Database, Hammer, Network, PackagePlus, Server, TriangleAlert, type LucideIcon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { PersonCircle } from '@/components/ui/people'
import { changes, containerLabel, drawnParts, fmtBytes, fmtCpu, fmtShare, levelOf, uptime, type Level, type Part, type ResContainer } from '@/lib/resources'

// The pieces of «Ресурсы» (concept A «Хранилище»): the swatch, the thick stacked bar and its chips, the words of a
// level, one container against its own limit, and the sparkline of its last hour.

const MIB = 1024 * 1024

/** Swatch is a part's colour; `color` takes a gradient too (the merged small modules, the hatched reserve). */
export function Swatch({ color, hollow, className }: { color: string; hollow?: boolean; className?: string }) {
  return <span aria-hidden className={cn('inline-block size-3 shrink-0 rounded-[3px]', hollow && 'ring-1 ring-label-3 ring-inset', className)} style={{ background: color }} />
}

/** Bar is the thick stacked bar: 28 px (14 px `thin`), 4 px corners, 2 px gaps; a part under 0.6 % draws nothing. */
export function Bar({ label, parts, shown, thin }: { label: string; parts: Part[]; shown: (n: number) => string; thin?: boolean }) {
  return (
    <div role="img" aria-label={`${label}: ${parts.map((p) => `${p.name} ${shown(p.value)}`).join(', ')}`} className={cn('flex w-full gap-[2px]', thin ? 'mt-1.5 h-3.5' : 'mt-2 h-7')}>
      {drawnParts(parts).map((p) => (
        <span key={p.key} className={cn('h-full min-w-0', thin ? 'rounded-[3px]' : 'rounded-[4px]')} style={{ flexGrow: p.value, flexBasis: 0, background: p.color }} />
      ))}
    </div>
  )
}

/** Chips name the bars' parts: a colour and a name, wrapping; the numbers are in the lines and the lists. */
export function Chips({ parts, className }: { parts: Part[]; className?: string }) {
  return (
    <ul className={cn('flex flex-wrap gap-x-3.5 gap-y-1.5', className)}>
      {parts.map((p) => (
        <li key={p.key} className="flex items-center gap-1.5 type-subheadline">
          <Swatch color={p.color} hollow={p.key === 'free'} />
          {p.name}
        </li>
      ))}
    </ul>
  )
}

/** LevelWords says how near its limit a container is: never by colour alone. */
export function LevelWords({ level, className }: { level: Exclude<Level, 'ok'>; className?: string }) {
  const { t } = useTranslation()
  return (
    <span className={cn('inline-flex items-center gap-1.5 type-subheadline font-semibold', level === 'critical' ? 'text-danger-text' : 'text-warning-text', className)}>
      <TriangleAlert aria-hidden className="size-4 shrink-0" strokeWidth={2.5} />
      {t(level === 'critical' ? 'res.level.critical' : 'res.level.near')}
    </span>
  )
}

/** SERVICE_ICON is the icon of a compose service of the hub's own stack; any other service is a box. */
const SERVICE_ICON: Record<string, LucideIcon> = { hub: Server, mongo: Database, deployer: PackagePlus, cloudflared: Cloud }
const ROLE_ICON: Record<string, LucideIcon> = { main: Box, process: Cog, db: Database, tunnel: Network, builder: Hammer }

function Lead({ c }: { c: ResContainer }) {
  if (c.role === 'worker' && c.person) {
    return <PersonCircle person={{ id: c.worker ?? c.name, name: c.person.name, color: c.person.color ?? undefined }} size={30} />
  }
  const icon = c.role === 'service' ? (SERVICE_ICON[c.service ?? ''] ?? Box) : (ROLE_ICON[c.role] ?? Box)
  if (c.role === 'service' || c.role === 'builder' || c.role === 'tunnel') return <IconTile icon={icon} color="gray" />
  const Icon = icon
  return (
    <span aria-hidden className="inline-flex size-[30px] shrink-0 items-center justify-center rounded-sm bg-fill text-label-2">
      <Icon className="size-[18px]" strokeWidth={2} />
    </span>
  )
}

/** ContainerItem is one container: its human label, its technical name, memory against its own limit, CPU, uptime. */
export function ContainerItem({ c, now, history }: { c: ResContainer; now: number; history?: ResContainer['history'] }) {
  const { t } = useTranslation()
  const lang = useLang()
  const label = containerLabel(c, t)
  const share = c.mem_limit ? c.mem / c.mem_limit : 0
  const level = levelOf(c.mem, c.mem_limit)
  const fill = level === 'critical' ? 'var(--danger)' : level === 'near' ? 'var(--warning)' : 'var(--accent)'
  const up = uptime(c.started_at, now)
  // Both lines stay once they are there, whatever the next sample says: the rows below must not move with the numbers.
  const peak = c.peak_mem_1h && Math.max(c.peak_mem_1h, c.mem)
  const big = c.mem_cache >= 64 * MIB
  const [cache, setCache] = useState(big)
  if (big && !cache) setCache(true)
  const cpu = `${t('res.cpu_short', { value: fmtCpu(c.cpu, lang) })}${up ? ` · ${t(`res.up_${up.unit}`, { count: up.count })}` : ''}`
  return (
    <div className="fh-row flex gap-3 px-4 py-3 [--row-inset:60px]" data-container={c.name}>
      <span className="pt-0.5">
        <Lead c={c} />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline gap-3">
          <span className="min-w-0 flex-1 type-body">{label}</span>
          <span className="shrink-0 type-body font-semibold tabular-nums">{fmtBytes(c.mem, lang)}</span>
        </div>
        <div dir="ltr" className="truncate text-start font-mono text-[13px] leading-[18px] text-label-2">
          {c.name}
        </div>
        {c.mem_limit > 0 && (
          <div
            role="meter"
            aria-label={`${label}: ${t('res.limit', { share: fmtShare(share * 100, lang), limit: fmtBytes(c.mem_limit, lang) })}`}
            aria-valuemin={0}
            aria-valuemax={Math.round(c.mem_limit / MIB)}
            aria-valuenow={Math.round(c.mem / MIB)}
            className="mt-2 h-2 w-full overflow-hidden rounded-full bg-fill"
          >
            <div className="h-full rounded-full" style={{ width: `${Math.max(1.5, Math.min(100, share * 100))}%`, background: fill }} />
          </div>
        )}
        <div className={cn('mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-0.5 type-footnote tabular-nums', level === 'ok' ? 'justify-between' : 'flex-col items-start')}>
          <span className={level === 'ok' ? 'text-label-2' : level === 'near' ? 'font-semibold text-warning-text' : 'font-semibold text-danger-text'}>
            {c.mem_limit > 0 ? t('res.limit', { share: fmtShare(share * 100, lang), limit: fmtBytes(c.mem_limit, lang) }) : t('res.no_limit')}
          </span>
          <span className="text-label-2">{cpu}</span>
        </div>
        {level !== 'ok' && <LevelWords level={level} className="mt-1" />}
        {history && changes(history.mem) && <Sparkline points={history.mem} limit={c.mem_limit} label={t('res.history')} />}
        {!!peak && <div className="mt-0.5 type-footnote text-label-2 tabular-nums">{t('res.peak', { value: fmtBytes(peak, lang) })}</div>}
        {cache && <div className="mt-1 type-footnote text-label-2">{t('res.cache', { value: fmtBytes(c.mem_cache, lang) })}</div>}
      </div>
    </div>
  )
}

/** Sparkline is a container's memory over the last hour, against the top of its range (an area, 28 px). */
export function Sparkline({ points, limit, label }: { points: number[]; limit: number; label: string }) {
  const max = Math.max(...points, 1)
  const top = limit > 0 ? Math.min(limit, max * 1.15) : max * 1.15
  const w = 100
  const h = 28
  const step = points.length > 1 ? w / (points.length - 1) : w
  const ys = points.map((p) => h - Math.max(0, Math.min(1, p / top)) * (h - 2))
  const line = ys.map((y, i) => `${i === 0 ? 'M' : 'L'}${(i * step).toFixed(2)},${y.toFixed(2)}`).join(' ')
  return (
    <svg role="img" aria-label={label} viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" className="mt-2 block h-7 w-full text-accent">
      <path d={`${line} L${w},${h} L0,${h} Z`} className="fill-current opacity-20" />
      <path d={line} className="fill-none stroke-current" strokeWidth={1.5} vectorEffect="non-scaling-stroke" />
    </svg>
  )
}

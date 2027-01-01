import { Row, Section, useLang, useNow, useSticky } from '@devxpro/mcp-gatekeeper-ui'
import { Gauge } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useModuleResources } from '@/lib/queries'
import { fmtBytes, fmtCpu } from '@/lib/resources'
import { ContainerItem } from './ResourcesParts'

// «Ресурсы» on a module's admin page (/admin/modules/:id): its memory against its limits, CPU and disk, its containers,
// and the way to the whole page. Nothing shows while the deployer cannot tell (503) or the hub knows no such module.

export function ModuleResources({ id }: { id: string }) {
  const { t } = useTranslation()
  const lang = useLang()
  const now = useNow(60_000)
  // Live numbers never take the block away: whether there is one is the page's to say, when it opens.
  const r = useSticky(useModuleResources(id).data)
  if (!r?.disk) return null
  const mem = (n: number) => fmtBytes(n, lang)
  const disk = [t('res.part.image', { value: mem(r.disk.image) }), r.disk.db > 0 && t('res.part.db', { value: mem(r.disk.db) }), r.disk.files > 0 && t('res.part.files', { value: mem(r.disk.files) })]
    .filter(Boolean)
    .join(' · ')
  return (
    <Section header={t('module.resources')} id="module-resources" className="mt-8">
      <dl className="grid grid-cols-3 gap-3 px-4 py-3">
        <Stat label={t('res.memory')} value={mem(r.mem)} sub={r.mem_limit > 0 ? t('res.of', { total: mem(r.mem_limit) }) : undefined} />
        <Stat label={t('res.cpu')} value={fmtCpu(r.cpu, lang)} />
        <Stat label={t('res.disk')} value={mem(r.disk.total)} sub={disk} />
      </dl>
      {r.containers.map((c) => (
        <ContainerItem key={c.name} c={c} now={now} />
      ))}
      <Row to="/admin/resources?tab=modules" iconInset leading={<Gauge aria-hidden className="size-[22px] text-accent" />} title={t('module.resources.all')} accent chevron />
    </Section>
  )
}

function Stat({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="flex min-w-0 flex-col">
      <dt className="type-footnote text-label-2">{label}</dt>
      <dd className="type-title-3 font-semibold tabular-nums">{value}</dd>
      {sub && <dd className="type-footnote text-label-2 tabular-nums">{sub}</dd>}
    </div>
  )
}

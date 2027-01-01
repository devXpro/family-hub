// The skeletons of the module screens (the owner's pick, 31.12: variant A, still bars, as in the web mock-ups 05,
// 06, 07). Each one has the exact shape of the screen it stands in for: the real cards, capsules and rows, with bars in
// place of the words. The gatekeeper's gate shows one while an answer is missing (docs/DESIGN.md §4.1).

import { cn, Page, Skeleton } from '@devxpro/mcp-gatekeeper-ui'
import { useTranslation } from 'react-i18next'
import { FormCard } from './form-fields'

/** Bar is one line of words as a bar, centred in a line box of the text's own height. */
function Bar({ className }: { className?: string }) {
  return <Skeleton className={cn('h-3 shrink-0', className)} />
}

/** SkeletonCardRows: rows of a grouped list (a 30 px tile, the title and the subtitle as bars), with their separators. */
function SkeletonCardRows({ rows, more }: { rows: number; more?: boolean }) {
  return (
    <div aria-hidden className="overflow-hidden rounded-lg bg-surface-1">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="fh-row flex min-h-[60px] items-center gap-3 px-5 py-2.5 [--row-inset:62px]">
          <Skeleton className="size-[30px] rounded-[7.5px]" />
          <span className="flex min-w-0 flex-1 flex-col gap-[9px]">
            <Bar className="w-[min(280px,70%)]" />
            {i % 3 !== 2 && <Bar className="w-[min(280px,70%)]" />}
          </span>
        </div>
      ))}
      {more && (
        <div className="fh-row flex min-h-[52px] items-center ps-[62px] pe-5 [--row-inset:62px]">
          <Bar className="w-[124px]" />
        </div>
      )}
    </div>
  )
}

/** TabSkeleton stands in for a module's list: two sections, each its header as a bar over a card of rows. */
function TabSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-8">
      <section>
        <Bar className="mb-[13px] ms-5 h-2.5 w-28" />
        <SkeletonCardRows rows={2} />
      </section>
      <section>
        <Bar className="mb-[13px] ms-5 h-2.5 w-[74px]" />
        <SkeletonCardRows rows={4} more />
      </section>
    </div>
  )
}

/** TabBars is a module's screen on its way; its title is the document's own, so it is a bar. `screen`: under "Services". */
export function TabBars({ screen }: { screen?: boolean }) {
  const { t } = useTranslation()
  return (
    <Page title="" back={screen ? { to: '/connect', label: t('tab.connect') } : undefined} largeTitle={false} busy>
      <div className="pt-1 pb-5 type-large-title lg:pt-5">
        <Skeleton className="inline-block h-7 w-40 align-middle" />
      </div>
      <TabSkeleton />
    </Page>
  )
}

/** ScreenBars is TabBars under "Services". */
export const ScreenBars = () => <TabBars screen />

/** SectionBars is a section's own page on its way: the search field over the rows. */
export function SectionBars() {
  return (
    <Page title="" back={{ to: '/connect', label: '' }} largeTitle={false} busy>
      <Skeleton className="mb-8 h-10 w-full rounded-md" />
      <SkeletonCardRows rows={6} />
    </Page>
  )
}

/** PageHeaderSkeleton is a row page's header without a row to seed it: the 64 px tile, the title and the subtitle. */
export function PageHeaderSkeleton() {
  return (
    <div aria-hidden className="flex items-center gap-4 pt-1 pb-6">
      <Skeleton className="size-16 rounded-2xl" />
      <span className="flex flex-1 flex-col gap-2.5">
        <Bar className="h-5 w-56" />
        <Bar className="w-32" />
      </span>
    </div>
  )
}

/** Capsule is a page button's 50 px capsule with its label as a bar. */
function Capsule({ label }: { label: string }) {
  return (
    <div className="flex h-[50px] w-full items-center justify-center rounded-full bg-surface-1">
      <Bar className={label} />
    </div>
  )
}

/** PageBodySkeleton is a row page's body: two buttons, a card of two facts and the red row's card. */
export function PageBodySkeleton() {
  return (
    <div aria-hidden>
      <div className="flex flex-col gap-3">
        <Capsule label="w-32" />
        <Capsule label="w-[84px]" />
      </div>
      <div className="mt-6 overflow-hidden rounded-lg bg-surface-1">
        <div className="fh-row flex min-h-[52px] items-center justify-between gap-4 px-5 [--row-inset:20px]">
          <Bar className="w-[88px]" />
          <Bar className="w-[140px]" />
        </div>
        <div className="fh-row flex min-h-[52px] items-center justify-between gap-4 px-5 [--row-inset:20px]">
          <Bar className="w-[156px]" />
          <Bar className="w-[30px]" />
        </div>
      </div>
      <div className="mt-8 flex h-[52px] items-center justify-center rounded-lg bg-surface-1">
        <Bar className="w-24" />
      </div>
    </div>
  )
}

/** FormSkeleton is a form's card while its fields are on the way: field-shaped rows (a label bar over a value bar). */
export function FormSkeleton() {
  return (
    <div aria-busy="true">
      <FormCard>
        {[['w-[42px]', 'w-[124px]'], ['w-16', 'w-[190px]'], ['w-[112px]', 'w-full']].map(([label, value], i) => (
          <div key={i} className="fh-row flex min-h-[68px] flex-col justify-center gap-3 px-5 py-3 [--row-inset:20px]">
            <Bar className={cn('h-2.5', label)} />
            <Bar className={cn(value, i === 2 && 'h-9 rounded-md')} />
          </div>
        ))}
      </FormCard>
    </div>
  )
}

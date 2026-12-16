import { Check } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn, shownName } from '@devxpro/mcp-gatekeeper-ui'
import { initialOf, orderedPeople, personColorVars } from '@/lib/people'
import type { TabPerson } from '@/lib/tabs'

// People of a row, a page or a form (docs/CONTRACT.md "Tabs"): a circle in the person's colour with their initial,
// chips of a circle and a name, and the stacked circles with a count for three and more. Every name is a React text
// node, drawn as "Unnamed" when it has nothing visible (shownName); a person's colour is the hub's `color` (else it
// comes from the id, lib/people.ts), so it is the same everywhere. The circle is the palette's `light` colour in light
// mode and the muted `dark_solid` in dark mode, with a white initial.

/** The fill of a pill on a card: #2C2C2E in dark mode, the grouped-list fill (tertiarySystemGroupedBackground) in light mode. */
const PILL = 'bg-[#f2f2f7] dark:bg-[#2c2c2e]'

/** PersonCircle is the person's colour circle with the white initial; `size` is its diameter in px. */
export function PersonCircle({ person, size = 20, dimmed, ring, className }: { person: Pick<TabPerson, 'id' | 'name' | 'initial' | 'color'>; size?: number; dimmed?: boolean; ring?: boolean; className?: string }) {
  return (
    <span
      aria-hidden
      data-person-circle={person.id}
      style={{ ...personColorVars(person), width: size, height: size, fontSize: Math.round(size * 0.55) }}
      className={cn(
        'inline-grid shrink-0 place-items-center rounded-full bg-[var(--person-light)] leading-none font-bold text-white dark:bg-[var(--person-dark-solid)]',
        dimmed && 'opacity-45',
        ring && 'ring-2 ring-[#f2f2f7] dark:ring-[#2c2c2e]',
        className,
      )}
    >
      {initialOf(person)}
    </span>
  )
}

/** PeopleChips is the trailing people of a list row: 1 or 2 named chips, 3 and more stacked circles and a count. */
export function PeopleChips({ people }: { people: readonly TabPerson[] }) {
  const { t } = useTranslation()
  const list = orderedPeople(people)
  if (list.length === 0) return null
  if (list.length <= 2) {
    return (
      <span className="inline-flex shrink-0 items-center gap-1.5" data-testid="people-chips">
        {list.map((p) => (
          <span key={p.id} className={cn('inline-flex h-6 items-center gap-[5px] rounded-xl py-0.5 ps-0.5 pe-2 text-[13px] leading-[18px] font-medium whitespace-nowrap text-label', PILL)}>
            <PersonCircle person={p} />
            {shownName(p.name, t)}
          </span>
        ))}
      </span>
    )
  }
  return (
    <span
      className={cn('inline-flex h-6 shrink-0 items-center gap-[5px] rounded-xl py-0.5 ps-0.5 pe-2 text-[13px] leading-[18px] font-medium whitespace-nowrap text-label', PILL)}
      data-testid="people-chips"
      title={list.map((p) => shownName(p.name, t)).join(', ')}
    >
      <span className="inline-flex">
        {list.slice(0, 4).map((p, i) => (
          <PersonCircle key={p.id} person={p} ring className={i > 0 ? '-ms-[5px]' : undefined} />
        ))}
      </span>
      {t('tabpage.people_count', { count: list.length })}
    </span>
  )
}

/** PeopleBlock is a page's "people" card: larger chips (28 px circles). */
export function PeopleBlock({ people }: { people: readonly TabPerson[] }) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-wrap gap-2 p-3 px-4">
      {orderedPeople(people).map((p) => (
        <span key={p.id} className="inline-flex items-center gap-2 rounded-full bg-surface-2 py-1 ps-1 pe-3 text-[15px] leading-5 font-medium text-label ring-1 ring-separator">
          <PersonCircle person={p} size={28} />
          {shownName(p.name, t)}
        </span>
      ))}
    </div>
  )
}

/** PersonToggle is a person of a form's `people` field: a chip that is tinted and checked while selected. */
export function PersonToggle({
  person,
  selected,
  onToggle,
}: {
  person: Pick<TabPerson, 'id' | 'name' | 'initial' | 'color'>
  selected: boolean
  onToggle: () => void
}) {
  const { t } = useTranslation()
  return (
    <button
      type="button"
      aria-pressed={selected}
      onClick={onToggle}
      className={cn(
        'inline-flex min-h-[34px] items-center gap-[7px] rounded-full border-[1.5px] py-1 ps-1 pe-3 text-[15px] leading-5 font-medium outline-offset-2',
        selected ? 'border-transparent bg-accent-tint text-label' : 'border-surface-3 text-label-2',
      )}
    >
      <PersonCircle person={person} size={26} dimmed={!selected} />
      {shownName(person.name, t)}
      {selected && <Check aria-hidden className="-ms-0.5 size-3.5 text-accent-text" strokeWidth={3.5} />}
    </button>
  )
}

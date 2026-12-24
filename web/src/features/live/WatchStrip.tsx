import { Button, cn } from '@devxpro/mcp-gatekeeper-ui'
import { Eye, Info, MessageSquareText } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

// The hub's own lines of the watch mode (docs/CONTRACT.md "Live", W0), in the words card's slot (a watch screen has no
// words): the strip of a screen in watch with «Взять управление», and the line of a screen in control that came from
// watch. Hub text only: nothing of the module's.
// Both are small on purpose: the owner picks their final look from the mock-ups.

/**
 * HubLines holds the strip and both control lines in one cell of a grid, only `show` seen: the others, hidden and
 * inert, keep the slot as tall as the tallest of them in any language and width, so the frame box does not move when
 * the person takes control or gives it back.
 */
export function HubLines({
  show,
  onTake,
  disabled,
  busy,
  className,
}: {
  show: 'watch' | 'taken' | 'handoff'
  onTake: () => void
  disabled: boolean
  busy: boolean
  className?: string
}) {
  const cell = (key: typeof show, node: ReactNode) => (
    <div
      key={key}
      className="col-start-1 row-start-1 grid"
      aria-hidden={key !== show || undefined}
      inert={key !== show || undefined}
      style={key !== show ? { visibility: 'hidden' } : undefined}
    >
      {node}
    </div>
  )
  return (
    <div className={cn('grid', className)}>
      {cell('watch', <WatchStrip onTake={onTake} disabled={disabled || show !== 'watch'} busy={busy} />)}
      {cell('taken', <ControlLine handoff={false} />)}
      {cell('handoff', <ControlLine handoff />)}
    </div>
  )
}

/**
 * WatchStrip is «Ассистент работает — вы смотрите» with a primary «Взять управление» at its trailing end; on a phone
 * the button goes on its own line under the text (beside it on a phone on its side, slimmer). `busy`: `take` went, the
 * module has not handed the page over yet.
 */
export function WatchStrip({ onTake, disabled, busy, className }: { onTake: () => void; disabled: boolean; busy: boolean; className?: string }) {
  const { t } = useTranslation()
  return (
    <div className={cn('flex flex-col gap-3 rounded-lg bg-surface-1 px-4 py-3 sm:flex-row sm:items-center short:gap-2 short:py-1.5', className)}>
      <p className="flex min-w-0 flex-1 items-start gap-3 type-subheadline text-label">
        <Eye aria-hidden className="mt-0.5 size-5 shrink-0 text-accent" />
        <span className="min-w-0 break-words">{t('live.watch.title')}</span>
      </p>
      <Button variant="filled" size="sm" disabled={disabled} loading={busy} onClick={onTake} className="min-h-11 shrink-0 px-4 max-sm:w-full short:min-h-9">
        {t('live.watch.take')}
      </Button>
    </div>
  )
}

/**
 * ControlLine is the line of a screen in control that came from watch: «Ассистент просит вас вмешаться» with the
 * assistant's speech glyph after the module's hand-off (the assistant asked), or «Вы управляете: …» with the info glyph
 * after «Взять управление».
 */
export function ControlLine({ handoff, className }: { handoff: boolean; className?: string }) {
  const { t } = useTranslation()
  const Icon = handoff ? MessageSquareText : Info
  return (
    <div role="status" className={cn('flex items-center gap-3 rounded-lg bg-surface-1 px-4 py-3 short:py-1.5', className)}>
      <Icon aria-hidden className={cn('size-5 shrink-0', handoff ? 'text-warning' : 'text-accent')} />
      <p className="min-w-0 type-subheadline break-words text-label">{t(handoff ? 'live.handoff' : 'live.taken')}</p>
    </div>
  )
}

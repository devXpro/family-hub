import { Button, ButtonLink, cn, errorText, ErrorState, isApiError, Spinner, SuccessCheck, useAccount, useLang, useMe } from '@devxpro/mcp-gatekeeper-ui'
import { CircleStop, Clock, CloudOff, Keyboard, Lock, MessageSquareText, MonitorSmartphone, SendHorizontal, TimerOff, X } from 'lucide-react'
import { useMemo, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, Navigate, useLocation, useParams } from 'react-router'
import { ModuleTile } from '@/components/ui/tile'
import { DEFAULT_FRAME, isLiveSession, isOver, splitURL, textFits, viewOf, type LiveMeta, type LivePhase } from '@/lib/live'
import { moduleScreenPath, tabLabel } from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'
import { LiveFrame } from './LiveFrame'
import { useLiveSession } from './useLiveSession'

// The screen viewer of a module's live session, /live/:module/:session (FORKS.md Part L, LA1): outside the tab shell, a
// focused full-screen task. The top bar (✕, the module's tile, the page's title and address, the state), the
// assistant's words, the frame, and the field with the hint at the bottom. The module's words (`meta`, the reason) are
// drawn strictly as text. Over, or open on another device, the controls hide but keep their place, and one solid card
// sits centred on the frame.

export function LivePage() {
  const { module = '', session = '' } = useParams()
  // A new address is a new viewer: nothing of the old one leaks.
  return <Viewer key={`${module}/${session}`} module={module} session={session} />
}

function Viewer({ module, session }: { module: string; session: string }) {
  const { t } = useTranslation()
  const lang = useLang()
  const location = useLocation()
  const me = useMe()
  const account = useAccount<FHAccount>()
  const mod = account.data?.modules?.find((m) => m.id === module)
  const name = (mod?.tab ? tabLabel(mod.tab, lang) : mod?.name) || module
  const backTo = moduleScreenPath(mod ?? { id: module })
  const canvas = useRef<HTMLCanvasElement>(null)
  const [text, setText] = useState('')
  const valid = isLiveSession(session) && module.length > 0
  const live = useLiveSession({
    module,
    session,
    valid,
    enabled: !!me.data,
    canvas,
    // A lost connection may be a sign-in that ended: ask again (a refused handshake has no code of its own).
    onDrop: () => void me.refetch(),
  })
  const { send, move, wheel } = live
  const input = useMemo(() => ({ send, move, wheel }), [send, move, wheel])

  if (isApiError(me.error, 'no_session')) {
    return <Navigate to={`/login?next=${encodeURIComponent(location.pathname + location.search)}`} replace />
  }
  if (me.error && !me.data) {
    return (
      <main className="flex min-h-dvh items-center justify-center bg-canvas px-6">
        <ErrorState text={errorText(me.error, t)} onRetry={() => void me.refetch()} />
      </main>
    )
  }

  const { model } = live
  const phase = model.phase
  const view = viewOf(phase, text)
  const on = phase === 'live'
  const over = isOver(phase)
  const meta = model.meta
  const frame = meta && meta.w > 0 ? { w: meta.w, h: meta.h } : DEFAULT_FRAME

  return (
    <div data-live-state={view} className="flex h-dvh flex-col overflow-hidden bg-canvas">
      <header className="z-10 shrink-0 material hairline-b pt-[env(safe-area-inset-top)]">
        <div className="mx-auto flex h-[60px] max-w-[1180px] items-center gap-2.5 ps-1.5 pe-2 sm:ps-3 sm:pe-4">
          {/* 44 pt targets: the ✕ around its 36 pt circle, and «Готово». */}
          <Link to={backTo} aria-label={t('live.close')} className="grid size-11 shrink-0 place-items-center rounded-full">
            <span className="grid size-9 place-items-center rounded-full bg-fill text-label hover:opacity-80">
              <X aria-hidden className="size-[18px]" strokeWidth={2.4} />
            </span>
          </Link>
          <ModuleTile id={module} size="sm" />
          <BarText phase={phase} meta={meta} name={name} />
          <span className={cn('ms-auto shrink-0', over && 'invisible')}>
            <Button variant="filled" size="sm" disabled={!on} onClick={live.done} className="min-h-11 px-4">
              {t('live.done')}
            </Button>
          </span>
        </div>
      </header>
      <main className="mx-auto flex min-h-0 w-full max-w-[1180px] flex-1 flex-col gap-3 px-3 py-3 sm:px-5 sm:py-4">
        {model.reason && <Says words={model.reason} className={cn('shrink-0', over && 'invisible')} />}
        <LiveFrame
          canvas={canvas}
          frame={frame}
          interactive={on}
          dim={over}
          connecting={phase === 'connecting' && !model.framed}
          label={t('live.frame', { module: name })}
          live={input}
        >
          {over && <StateCard phase={phase} idle={model.idle} name={name} backTo={backTo} onReconnect={live.reconnect} />}
        </LiveFrame>
      </main>
      <footer className={cn('shrink-0 material hairline-t pb-[max(10px,env(safe-area-inset-bottom))]', over && 'invisible')}>
        <div className="mx-auto flex max-w-[1180px] flex-col gap-1.5 px-3 pt-2.5 sm:px-5">
          <TypeField
            text={text}
            setText={setText}
            disabled={!on}
            onSend={() => {
              if (!textFits(text)) return
              live.send({ t: 'text', text })
              setText('')
            }}
          />
          {/* On a phone the hint names the zoom (agreed with the iPhone app); a computer keeps the short one. */}
          <p className="px-1 type-footnote text-label-2">
            <span className="sm:hidden">{t('live.done.hint.touch')}</span>
            <span className="max-sm:hidden">{t('live.done.hint')}</span>
          </p>
        </div>
      </footer>
    </div>
  )
}

/** StatePill: «На связи» with a green dot while the screen is live, «Подключение…» with a spinner before. */
function StatePill({ phase }: { phase: LivePhase }) {
  const { t } = useTranslation()
  if (phase !== 'live' && phase !== 'connecting') return null
  return (
    <span className="inline-flex shrink-0 items-center gap-1.5 rounded-full bg-fill px-2 py-0.5 text-[12px] leading-4 font-semibold text-label">
      {phase === 'connecting' ? <Spinner size="sm" className="size-3" /> : <span aria-hidden className="size-2 rounded-full bg-success" />}
      {t(phase === 'connecting' ? 'live.connecting' : 'live.live')}
    </span>
  )
}

/**
 * BarText is the bar's text: the page's title as the main line (the tile carries the module), then its address in
 * mono, left to right, the host in the label colour and the rest in the secondary one. Before the module's first
 * `meta` it is the module's name and «Подключение…», never a guessed title or address. Text only.
 */
function BarText({ phase, meta, name }: { phase: LivePhase; meta?: LiveMeta; name: string }) {
  const { t } = useTranslation()
  if (!meta) {
    return (
      <span className="flex min-w-0 flex-col">
        <span className="truncate type-headline">{name}</span>
        {!isOver(phase) && (
          <span role="status" className="flex min-w-0 items-center gap-1.5 text-[12px] leading-[17px] text-label-2">
            <Spinner size="sm" className="size-3" />
            {t('live.connecting')}
          </span>
        )}
      </span>
    )
  }
  const url = splitURL(meta.url)
  return (
    <span className="flex min-w-0 flex-col">
      <span className="flex min-w-0 items-center gap-2">
        <span className="truncate type-headline">{meta.title || name}</span>
        <span role="status" className="max-sm:hidden">
          <StatePill phase={phase} />
        </span>
      </span>
      <span className="flex min-w-0 items-center gap-1.5">
        {/* On a phone the state is a dot (or the spinner) before the address: the title keeps the bar's width. */}
        {!isOver(phase) && (
          <span className="sm:hidden">{phase === 'live' ? <span aria-hidden className="block size-2 rounded-full bg-success" /> : <Spinner size="sm" className="size-3" />}</span>
        )}
        {meta.url && (
          <span dir="ltr" className="truncate text-start font-mono text-[12px] leading-[17px]">
            {url.scheme && <span className="text-label-2">{url.scheme}</span>}
            <span className="text-label">{url.host}</span>
            <span className="text-label-2">{url.rest}</span>
          </span>
        )}
      </span>
    </span>
  )
}

/** Says is the assistant's words, marked as theirs: «Ваш ассистент говорит: «…»». */
function Says({ words, className }: { words: string; className?: string }) {
  const { t } = useTranslation()
  return (
    <div className={cn('flex items-start gap-3 rounded-lg bg-surface-1 px-4 py-3', className)}>
      <MessageSquareText aria-hidden className="mt-0.5 size-5 shrink-0 text-warning" />
      <p className="min-w-0 type-subheadline break-words">
        <span className="text-label-2">{t('live.says')} </span>
        <span className="text-label">{t('live.says.words', { words })}</span>
      </p>
    </div>
  )
}

/**
 * StateCard is the card of a phase that is over, centred on the frame: one solid surface over the dimmed picture
 * (FORKS.md iD2). The primary action is filled («Открыть здесь», «Открыть снова», «Попробовать снова»); the way back to
 * the module is tinted.
 */
function StateCard({ phase, idle, name, backTo, onReconnect }: { phase: LivePhase; idle: boolean; name: string; backTo: string; onReconnect: () => void }) {
  const { t } = useTranslation()
  const back = (
    <ButtonLink to={backTo} variant="tinted" size="md" className="w-full">
      {t('live.back', { module: name })}
    </ButtonLink>
  )
  const again = (label: string) => (
    <Button variant="filled" size="md" className="w-full" onClick={onReconnect}>
      {label}
    </Button>
  )
  const glyph = (Icon: typeof Clock, accent = false) => <Icon aria-hidden className={cn('size-9', accent ? 'text-accent' : 'text-label-2')} strokeWidth={1.8} />
  const look: Partial<Record<LivePhase, { icon: ReactNode; title: string; text?: string; action: ReactNode }>> = {
    replaced: { icon: glyph(MonitorSmartphone, true), title: t('live.replaced.title'), text: t('live.replaced.text'), action: again(t('live.replaced.open')) },
    done: { icon: <SuccessCheck size={52} />, title: t('live.donepage.title'), text: t('live.donepage.text'), action: back },
    ended: { icon: glyph(CircleStop), title: t('live.ended.title'), text: t('live.ended.text'), action: back },
    expired: { icon: glyph(Clock), title: t('live.expired.title'), text: t('live.expired.text'), action: back },
    idle: { icon: glyph(TimerOff), title: t(idle ? 'live.idle.title' : 'live.ended.title'), action: again(t('live.idle.open')) },
    noaccess: { icon: glyph(Lock), title: t('live.noaccess.title'), action: back },
    unavailable: { icon: glyph(CloudOff), title: t('live.unavailable.title', { module: name }), action: again(t('live.retry')) },
  }
  const l = look[phase]
  if (!l) return null
  return (
    <div role="status" className="flex w-full max-w-[340px] flex-col items-center rounded-2xl bg-surface-2 px-6 pt-6 pb-5 text-center shadow-[0_10px_40px_rgba(0,0,0,0.25)]">
      {l.icon}
      <h1 className="mt-3 type-title-3 text-balance">{l.title}</h1>
      {l.text && <p className="mt-1 type-subheadline text-balance text-label-2">{l.text}</p>}
      <div className="mt-5 w-full">{l.action}</div>
    </div>
  )
}

/** TypeField is «Текст для страницы…» and «Ввести»: the text goes to the page as typed (the module types it). */
function TypeField({ text, setText, disabled, onSend }: { text: string; setText: (v: string) => void; disabled: boolean; onSend: () => void }) {
  const { t } = useTranslation()
  return (
    <form
      className="flex min-w-0 flex-1 items-center gap-2"
      onSubmit={(e) => {
        e.preventDefault()
        onSend()
      }}
    >
      <span className="relative min-w-0 flex-1">
        <Keyboard aria-hidden className="pointer-events-none absolute start-3.5 top-1/2 size-[18px] -translate-y-1/2 text-label-2" />
        <input
          value={text}
          onChange={(e) => setText(e.target.value)}
          disabled={disabled}
          aria-label={t('live.field')}
          placeholder={t('live.field')}
          autoComplete="off"
          autoCorrect="off"
          autoCapitalize="off"
          spellCheck={false}
          enterKeyHint="send"
          className={cn(
            'h-11 w-full rounded-full bg-fill ps-10 pe-4 type-body text-label caret-accent outline-none placeholder:text-label-2 disabled:opacity-40',
            'focus-visible:outline-2 focus-visible:outline-accent focus-visible:outline-solid',
            text && 'outline-2 outline-accent outline-solid',
          )}
        />
      </span>
      {/* «Ввести» is a word on a phone; from 640 px the send glyph goes before it. */}
      <Button
        type="submit"
        variant="tinted"
        size="md"
        disabled={disabled || !textFits(text)}
        className="rounded-full px-3.5"
        icon={<SendHorizontal aria-hidden className="size-5 max-sm:hidden" />}
      >
        {t('live.type')}
      </Button>
    </form>
  )
}

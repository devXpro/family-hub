import { Button, ButtonLink, cn, errorText, ErrorState, isApiError, Spinner, SuccessCheck, useAccount, useLang, useMe } from '@devxpro/mcp-gatekeeper-ui'
import { CirclePause, CircleStop, Clock, Keyboard, Lock, MessageSquareText, Monitor, MonitorSmartphone, Moon, RotateCcw, SendHorizontal, TriangleAlert, X } from 'lucide-react'
import { useMemo, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, Navigate, useLocation, useParams } from 'react-router'
import { ModuleTile } from '@/components/ui/tile'
import { DEFAULT_FRAME, isLiveSession, isOver, MODULE_ID, splitURL, textFits, viewOf, type LiveEndReason, type LiveMeta, type LivePhase, type LiveRestart } from '@/lib/live'
import { moduleScreenPath, tabLabel } from '@/lib/tabs'
import { splitWords } from '@/lib/words'
import type { FHAccount } from '@/lib/types'
import { LiveFrame } from './LiveFrame'
import { useDarkScreen } from './useDarkScreen'
import { useLiveSession } from './useLiveSession'
import { HubLines } from './WatchStrip'

// The screen viewer of a module's live session, /live/:module/:session (FORKS.md Part L, LA1): outside the tab shell, a
// focused full-screen task. The top bar (✕, the module's tile, the page's title and address, the state, the moon of
// «Тёмный экран»), the session's words (the title the hub sends first, attributed by the module itself), the frame, and
// the field with the hint at the bottom. In watch (the module's `watching`) the words' slot holds the hub's strip with «Взять управление»,
// and the field and «Готово» hide: nothing of the person's goes to the page. The field's bar leaves the layout, so the
// frame gets its height. In control reached from watch the slot holds the hub's line instead (the hand-off's, or
// «Вы управляете: …»), as tall as its text. After the program behind the screen restarted (the module's restart reason)
// the hub's own line says so above that slot, until the module's next state or the person's take or «Готово». Each
// mode uses all its space: on take, «Готово» and a hand-off the frame re-fits once (LiveFrame). The module's texts (the words, `meta`) are drawn strictly as text. Over, or open on another
// device, the controls hide but keep their place, and one solid card sits centred on the frame.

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
  // The address is anyone's text (SR3 L2): only a module id of the right form that is one of the account's modules is
  // connected to or named. Anything else is «Нет доступа» under a generic name, with the way back to the services.
  const mod = MODULE_ID.test(module) ? account.data?.modules?.find((m) => m.id === module) : undefined
  const checked = account.data !== undefined
  const known = !!mod
  const name = mod ? (mod.tab ? tabLabel(mod.tab, lang) : mod.name) || mod.id : t('live.generic')
  const backTo = mod ? moduleScreenPath(mod) : '/connect'
  const backName = mod ? name : t('tab.connect')
  const canvas = useRef<HTMLCanvasElement>(null)
  const [text, setText] = useState('')
  // Until the account is read nothing is decided, and nothing connects.
  const valid = !checked || (known && isLiveSession(session))
  const live = useLiveSession({
    module,
    session,
    valid,
    enabled: !!me.data && checked && valid,
    canvas,
    // A lost connection may be a sign-in that ended: ask again (a refused handshake has no code of its own).
    onDrop: () => void me.refetch(),
  })
  const { send, move, wheel } = live
  const input = useMemo(() => ({ send, move, wheel }), [send, move, wheel])
  const [dark, toggleDark] = useDarkScreen()

  if (isApiError(me.error, 'no_session')) {
    return <Navigate to={`/login?next=${encodeURIComponent(location.pathname + location.search)}`} replace />
  }
  const failed = (me.error && !me.data && me) || (account.error && !account.data && account)
  if (failed) {
    return (
      <main className="flex min-h-dvh items-center justify-center bg-canvas px-6">
        <ErrorState text={errorText(failed.error, t)} onRetry={() => void failed.refetch()} />
      </main>
    )
  }

  const { model } = live
  const phase = model.phase
  const view = viewOf(phase, text)
  // In control, unless «Готово» went and the module is giving the page back to the assistant.
  const on = phase === 'live' && !model.pending
  const over = isOver(phase)
  // The module's last state is `watching`: the strip shows from the first «Подключение…» on, its button live with a frame.
  const watch = model.watch && !over
  // Until a first picture, the bar says the module's name and «Подключение…» (L01), whatever `meta` came already; the
  // box takes its ratio from the frames themselves, never from the remote window's size.
  const meta = model.frame ? model.meta : undefined
  const frame = model.frame ?? DEFAULT_FRAME

  return (
    // In watch, with the field's bar out of the layout, the page itself keeps clear of the home indicator.
    <div data-live-state={view} className={cn('flex h-dvh flex-col overflow-hidden bg-canvas', watch && 'pb-[env(safe-area-inset-bottom)]')}>
      <header className="z-10 shrink-0 material hairline-b pt-[env(safe-area-inset-top)]">
        {/* A phone on its side: a slimmer bar, clear of the notch. */}
        <div className="mx-auto flex h-[60px] max-w-[1180px] items-center gap-2.5 ps-1.5 pe-2 sm:ps-3 sm:pe-4 short:h-12 short:ps-[max(6px,env(safe-area-inset-left))] short:pe-[max(8px,env(safe-area-inset-right))]">
          {/* 44 pt targets: the ✕ around its 36 pt circle, and «Готово». */}
          <Link to={backTo} aria-label={t('live.close')} className="grid size-11 shrink-0 place-items-center rounded-full">
            <span className="grid size-9 place-items-center rounded-full bg-fill text-label hover:opacity-80">
              <X aria-hidden className="size-[18px]" strokeWidth={2.4} />
            </span>
          </Link>
          {/* An unknown module gets a neutral tile with the screen glyph, never a blank one that reads as a broken icon. */}
          {mod ? (
            <ModuleTile id={mod.id} size="sm" />
          ) : (
            <span aria-hidden className="grid size-[30px] shrink-0 place-items-center rounded-sm bg-fill text-label-2">
              <Monitor className="size-[18px]" strokeWidth={2} />
            </span>
          )}
          <BarText phase={phase} meta={meta} name={name} />
          <span className={cn('ms-auto shrink-0', (over || watch) && 'invisible')}>
            <Button variant="filled" size="sm" disabled={!on} onClick={live.done} className="min-h-11 px-4">
              {t('live.done')}
            </Button>
          </span>
          {/* Last in the bar, so in watch the hidden «Готово» leaves no gap after it. */}
          <DarkSwitch on={dark} onToggle={toggleDark} />
        </div>
      </header>
      <main className="mx-auto flex min-h-0 w-full max-w-[1180px] flex-1 flex-col gap-3 px-3 py-3 sm:px-5 sm:py-4 short:gap-1.5 short:ps-[max(12px,env(safe-area-inset-left))] short:pe-[max(12px,env(safe-area-inset-right))] short:py-1.5">
        {model.restart && !over && <RestartLine reason={model.restart} className="shrink-0" />}
        {/* With no words (a refused or unknown session) an empty card keeps their place: the frame box stays where L01 puts it. */}
        {watch || ((model.handoff || model.fromWatch) && !over) ? (
          <HubLines
            show={watch ? 'watch' : model.handoff ? 'handoff' : 'taken'}
            onTake={live.take}
            disabled={phase !== 'watching'}
            busy={model.pending === 'take'}
            className="shrink-0"
          />
        ) : (
          <Words text={model.words} className={cn('shrink-0', (over || !model.words) && 'invisible')} />
        )}
        <LiveFrame
          canvas={canvas}
          frame={frame}
          interactive={on}
          dim={over}
          dark={dark}
          placeholder={phase === 'connecting' && !model.framed ? 'connecting' : !model.frame ? 'empty' : undefined}
          label={t('live.frame', { module: name })}
          zoomable={phase === 'live' || phase === 'watching'}
          live={input}
        >
          {over && <StateCard phase={phase} idle={model.idle} endReason={model.endReason} name={name} backTo={backTo} backName={backName} onReconnect={live.reconnect} />}
        </LiveFrame>
      </main>
      <footer className={cn('shrink-0 material hairline-t pb-[max(10px,env(safe-area-inset-bottom))] short:pb-[max(6px,env(safe-area-inset-bottom))]', watch ? 'hidden' : over && 'invisible')}>
        <div className="mx-auto flex max-w-[1180px] flex-col gap-1.5 px-3 pt-2.5 sm:px-5 short:ps-[max(12px,env(safe-area-inset-left))] short:pe-[max(12px,env(safe-area-inset-right))] short:pt-1.5">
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
          {/* On a phone on its side the hint goes: the frame gets the height. */}
          <p className="px-1 type-footnote text-label-2 short:hidden">
            <span className="sm:hidden">{t('live.done.hint.touch')}</span>
            <span className="max-sm:hidden">{t('live.done.hint')}</span>
          </p>
        </div>
      </footer>
    </div>
  )
}

/**
 * DarkSwitch is «Тёмный экран», the moon in the bar: a switch that says whether it is on. The ✕'s 36 pt circle in a
 * 44 pt target; on, the circle is tinted and the moon filled.
 */
function DarkSwitch({ on, onToggle }: { on: boolean; onToggle: () => void }) {
  const { t } = useTranslation()
  return (
    <button type="button" role="switch" aria-checked={on} aria-label={t('live.dark')} onClick={onToggle} className="grid size-11 shrink-0 place-items-center rounded-full">
      <span className={cn('grid size-9 place-items-center rounded-full hover:opacity-80', on ? 'bg-accent-tint text-accent-text' : 'bg-fill text-label')}>
        <Moon aria-hidden className="size-[18px]" strokeWidth={2.2} fill={on ? 'currentColor' : 'none'} />
      </span>
    </button>
  )
}

/** StatePill: «На связи» with a green dot while the screen is live (in control or in watch), «Подключение…» with a spinner before. */
function StatePill({ phase }: { phase: LivePhase }) {
  const { t } = useTranslation()
  if (isOver(phase)) return null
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
          <span className="sm:hidden">{phase !== 'connecting' ? <span aria-hidden className="block size-2 rounded-full bg-success" /> : <Spinner size="sm" className="size-3" />}</span>
        )}
        {meta.url && (
          <span dir="ltr" className="truncate text-start font-mono text-[12px] leading-[17px]">
            <span className="text-label">{url.host}</span>
            <span className="text-label-2">{url.rest}</span>
          </span>
        )}
      </span>
    </span>
  )
}

/**
 * Words is the card of the session's words: its title, plain text with no prefix of the hub's. The module attributes
 * them itself («Ваш ассистент говорит: «…»» for a hand-off; UI0 §7.7); that lead is drawn in the secondary colour.
 * Empty, it is an invisible one-line card that holds the place.
 */
function Words({ text, className }: { text: string; className?: string }) {
  // The module's attribution («Ваш ассистент говорит:») is secondary; the words themselves are primary.
  const { lead, words } = splitWords(text)
  return (
    <div aria-hidden={!text || undefined} className={cn('flex items-start gap-3 rounded-lg bg-surface-1 px-4 py-3', className)}>
      <MessageSquareText aria-hidden className="mt-0.5 size-5 shrink-0 text-warning" />
      <p className="min-w-0 type-subheadline break-words text-label">
        {lead && <span className="text-label-2">{lead} </span>}
        {words || '\u00a0'}
      </p>
    </div>
  )
}

/**
 * RestartLine is the hub's line of a screen whose program restarted (the module's `memory` or `crash` reason): a page
 * used too much memory, or it crashed, and the screen goes on. ControlLine's look. Hub text only: nothing of the module's.
 */
function RestartLine({ reason, className }: { reason: LiveRestart; className?: string }) {
  const { t } = useTranslation()
  return (
    <div role="status" className={cn('flex items-center gap-3 rounded-lg bg-surface-1 px-4 py-3 short:py-1.5', className)}>
      <RotateCcw aria-hidden className="size-5 shrink-0 text-warning" />
      <p className="min-w-0 type-subheadline break-words text-label">{t(reason === 'memory' ? 'live.restart.memory' : 'live.restart.crash')}</p>
    </div>
  )
}

/**
 * StateCard is the card of a phase that is over, centred on the frame: one solid surface over the dimmed picture
 * (FORKS.md iD2), a glyph, a title, a line under it, and one action. «Открыть здесь» (L04) is filled; every other
 * action is tinted (FIXES-built-round1 D-B4).
 */
function StateCard({
  phase,
  idle,
  endReason,
  name,
  backTo,
  backName,
  onReconnect,
}: {
  phase: LivePhase
  idle: boolean
  endReason?: LiveEndReason
  name: string
  backTo: string
  backName: string
  onReconnect: () => void
}) {
  const { t } = useTranslation()
  const back = (
    <ButtonLink to={backTo} variant="tinted" size="md" className="w-full">
      {t('live.back', { module: backName })}
    </ButtonLink>
  )
  const again = (label: string, filled = false) => (
    <Button variant={filled ? 'filled' : 'tinted'} size="md" className="w-full" onClick={onReconnect}>
      {label}
    </Button>
  )
  const glyph = (Icon: typeof Clock, tone = 'text-label-2') => <Icon aria-hidden className={cn('size-9', tone)} strokeWidth={1.8} />
  const look: Partial<Record<LivePhase, { icon: ReactNode; title: string; text?: string; action: ReactNode }>> = {
    replaced: { icon: glyph(MonitorSmartphone, 'text-accent'), title: t('live.replaced.title'), text: t('live.replaced.text'), action: again(t('live.replaced.open'), true) },
    done: { icon: <SuccessCheck size={52} />, title: t('live.donepage.title'), text: t('live.donepage.text'), action: back },
    // The module's `ended` reason picks the line only when the viewer knows it; the module's string never shows. Its
    // `idle` has the hub's idle glyph (R7), and the ended card's action.
    // The hub's 4004 (`gone`): the person's own screen that had already closed, never someone else's.
    ended: {
      icon: glyph(endReason === 'idle' ? CirclePause : CircleStop),
      title: t('live.ended.title'),
      text: endReason === 'idle' ? t('live.ended.idle') : endReason === 'gone' ? t('live.ended.gone') : t('live.ended.text'),
      action: back,
    },
    expired: { icon: glyph(Clock), title: t('live.expired.title'), text: t('live.expired.text'), action: back },
    // 4008 is idle almost always; another broken limit gets the same title without the two minutes.
    idle: { icon: glyph(CirclePause), title: t('live.ended.title'), text: idle ? t('live.idle.text') : undefined, action: again(t('live.idle.open')) },
    noaccess: { icon: glyph(Lock), title: t('live.noaccess.title'), text: t('live.noaccess.text'), action: back },
    unavailable: { icon: glyph(TriangleAlert, 'text-warning'), title: t('live.unavailable.title', { module: name }), text: t('live.unavailable.text'), action: again(t('live.retry')) },
  }
  const l = look[phase]
  if (!l) return null
  return (
    // A text column wide enough for «Экран открыт на другом устройстве» to keep «на другом» on its first line (#26).
    <div role="status" className="flex w-full max-w-[360px] flex-col items-center rounded-2xl bg-surface-2 px-5 pt-6 pb-5 text-center shadow-[0_10px_40px_rgba(0,0,0,0.25)]">
      {l.icon}
      <h1 className="mt-3 type-title-3">{l.title}</h1>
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
            'h-11 w-full rounded-full bg-fill short:h-9 ps-10 pe-4 type-body text-label caret-accent outline-none placeholder:text-label-2 disabled:opacity-40',
            'focus-visible:outline-2 focus-visible:outline-accent focus-visible:outline-solid',
          )}
        />
      </span>
      {/* «Ввести» is a word on a phone; from 640 px the send glyph goes before it. */}
      <Button
        type="submit"
        variant="tinted"
        size="md"
        disabled={disabled || !textFits(text)}
        className="rounded-full px-3.5 short:h-9"
        icon={<SendHorizontal aria-hidden className="size-5 max-sm:hidden" />}
      >
        {t('live.type')}
      </Button>
    </form>
  )
}

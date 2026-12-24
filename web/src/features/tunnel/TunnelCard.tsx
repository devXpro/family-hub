import {
  ActionSheet,
  api,
  Button,
  cn,
  errorText,
  ErrorState,
  fmtTime,
  isApiError,
  quote,
  Row,
  RowValue,
  Section,
  seg,
  Sheet,
  shownName,
  SkeletonRows,
  Spinner,
  Switch,
  SwitchRow,
  toast,
  useDelayed,
  useLang,
  useNow,
  useStepUp,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { ChevronRight, CircleAlert, Ellipsis, Router, Upload } from 'lucide-react'
import { useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { CardRow } from '@/components/ui/card-row'
import { DocTile, StatusGlyph, WarningMark } from '@/components/ui/lead'
import { MetaLine } from '@/components/ui/meta-line'
import { PersonCircle } from '@/components/ui/people'
import { ModuleTile } from '@/components/ui/tile'
import { dialogsClosed } from '@/lib/dialogs'
import { adminName, badgeClass } from '@/lib/tabs'
import {
  agoShort,
  brokenKey,
  dayTime,
  endedByGeneralKill,
  endedByTick,
  hasOwnSettings,
  isBroken,
  isDown,
  joinNames,
  lookOf,
  lookTone,
  problemText,
  routeTone,
  routeWords,
  sessionsOf,
  statusWords,
  summaryParts,
  tunnelPath,
  warningParts,
  type TunnelCheck,
  type TunnelEventKind,
  type TunnelLook,
  type TunnelModule,
  type TunnelModuleRow,
  type TunnelProblem,
  type TunnelRoute,
  type TunnelScope,
  type TunnelSession,
  type TunnelState,
} from '@/lib/tunnel'
import { EndSessions, OverrideSheet } from './OverrideSheet'
import { tunnelKey, useTunnel } from './query'

// The tunnel card (FORKS.md Part T, the picks TB1, TD2, TE1; docs/DESIGN.md §8.12): one component for a family's
// tunnel and the hub's. The status card (the status row and «Profile»), the modules that may go through the tunnel
// with the family's sessions as rows of their own right under their module (the hub's route as a badge), «For all
// services» with the kill switch only (the home network opens per module, in its sheet), and the last events. The
// empty state is the upload card; the unavailable state its own card. Upload, removal and a module's home network ask
// for step-up through the hub's sheet.

export function TunnelCard({ scope }: { scope: TunnelScope }) {
  const { t } = useTranslation()
  const tunnel = useTunnel(scope, true)
  const showSkeleton = useDelayed(tunnel.isPending)
  if (tunnel.error && !tunnel.data) return <ErrorState text={errorText(tunnel.error, t)} onRetry={() => void tunnel.refetch()} />
  if (!tunnel.data) return showSkeleton ? <SkeletonRows rows={4} /> : null
  return <Card state={tunnel.data} />
}

/** The status tile's fill by the look's tone. */
/** No sessions: a stable empty list. */
const NONE: TunnelSession[] = []

const TILE_BG = { success: 'bg-success', warning: 'bg-warning', danger: 'bg-danger', neutral: 'bg-tile-gray' } as const

function Card({ state: s }: { state: TunnelState }) {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const look = lookOf(s)
  const [overrideId, setOverrideId] = useState<string>()
  const [profileOpen, setProfileOpen] = useState(false)
  const [eventsOpen, setEventsOpen] = useState(false)
  const [removing, setRemoving] = useState(false)
  // A change that would end running sessions (the general kill switch, a tick) waits here for T17 «End N sessions?».
  const [pendingEnd, setPendingEnd] = useState<{ ended: TunnelSession[]; run: () => void }>()
  const [problems, setProblems] = useState<TunnelProblem[]>()
  const [uploading, setUploading] = useState(false)
  const file = useRef<HTMLInputElement>(null)
  const key = tunnelKey(s.scope)
  const base = tunnelPath(s.scope)
  const hub = s.scope === 'hub'
  const modules = s.modules
  const sessions = sessionsOf(s)

  const set = (next: TunnelState | undefined) => {
    if (next) qc.setQueryData(key, next)
  }

  const upload = async (f: File) => {
    setUploading(true)
    try {
      const conf = await f.text()
      const next = await withStepUp(() => api.put<TunnelState>(`${base}/profile`, { conf }), t('tunnel.stepup.upload'))
      if (next === undefined) return
      setProblems(undefined)
      set(next)
      setProfileOpen(false)
      toast(t('tunnel.uploaded'))
    } catch (err) {
      if (isApiError(err, 'invalid_profile')) {
        setProblems((err.details.problems as TunnelProblem[] | undefined) ?? [])
        setProfileOpen(false)
      } else toast(errorText(err, t), 'warning')
    } finally {
      setUploading(false)
      if (file.current) file.current.value = ''
    }
  }
  const pick = () => file.current?.click()

  const putSettings = async (kill: boolean) => {
    try {
      set(await api.put<TunnelState>(`${base}/settings`, { kill_switch: kill }))
    } catch (err) {
      toast(errorText(err, t), 'warning')
    }
  }
  /** askFirst runs a change at once, or after T17 when it would end running sessions: nobody loses one unasked. */
  const askFirst = (ended: TunnelSession[], run: () => void) => {
    if (ended.length > 0) setPendingEnd({ ended, run })
    else run()
  }
  const putModule = async (m: TunnelModule, patch: Partial<TunnelModuleRow>) => {
    const row: TunnelModuleRow = { on: m.on, kill_switch: m.kill_switch, lan: m.lan, ...patch }
    // Only a write that opens the home network asks for step-up (403 step_up_required); the sheet names the module.
    const action = t(hub ? 'tunnel.stepup.lan_hub' : 'tunnel.stepup.lan', { module: quote(adminName(m, lang), lang) })
    try {
      set(await withStepUp(() => api.put<TunnelState>(`${base}/modules/${seg(m.id)}`, row), action))
    } catch (err) {
      toast(isApiError(err, 'too_many_routes') ? t('tunnel.too_many_routes') : errorText(err, t), 'warning')
    }
  }
  const remove = async () => {
    setRemoving(false)
    setProfileOpen(false)
    try {
      // The confirmation and the profile sheet close first: the step-up sheet must not cross-fade over them.
      await dialogsClosed()
      // A 204 has no body: the wrapper answers true, so a cancelled step-up (undefined) stays apart.
      const done = await withStepUp(async () => {
        await api.del(base)
        return true
      }, t('tunnel.stepup.remove'))
      if (done === undefined) return
      await qc.invalidateQueries({ queryKey: key })
      toast(t('tunnel.removed'))
    } catch (err) {
      toast(errorText(err, t), 'warning')
    }
  }

  const fileInput = (
    <input
      ref={file}
      type="file"
      accept=".conf,text/plain"
      className="sr-only"
      tabIndex={-1}
      aria-hidden
      data-testid="tunnel-file"
      onChange={(e) => {
        const f = e.target.files?.[0]
        if (f) void upload(f)
      }}
    />
  )

  if (look === 'unavailable') return <UnavailableCard state={s} />
  if (look === 'empty') {
    return (
      <>
        {fileInput}
        <EmptyCard problems={problems} uploading={uploading} onPick={pick} />
      </>
    )
  }

  const om = modules.find((m) => m.id === overrideId)
  const names = sessions.map((x) => shownName(x.name, t))
  const removeText = [t('tunnel.remove.text'), sessions.length > 0 && t('tunnel.remove.sessions', { count: sessions.length, names: joinNames(names, t) })]
    .filter(Boolean)
    .join(' ')
  return (
    <>
      {fileInput}
      {problems && (
        <Section className="mb-8">
          <div className="p-4">
            <Problems problems={problems} />
          </div>
        </Section>
      )}
      <StatusCard state={s} look={look} onProfile={() => setProfileOpen(true)} onReplace={pick} replacing={uploading} onChecked={(check) => set({ ...s, check })} />
      {modules.length > 0 && <Modules state={s} onToggle={(m, on) => askFirst(endedByTick(m, on), () => void putModule(m, { on }))} onOpen={(m) => setOverrideId(m.id)} />}
      <Section header={t(hub ? 'tunnel.general.header_hub' : 'tunnel.general.header')} id="tunnel-general" className="mt-8">
        <SwitchRow
          title={t('tunnel.kill')}
          subtitle={t(hub ? 'tunnel.kill.sub_hub' : 'tunnel.kill.sub')}
          checked={s.kill_switch}
          onChange={(kill) => {
            // The sessions of the modules that follow the general switch end with it (T17): ask first.
            askFirst(endedByGeneralKill(s, kill), () => void putSettings(kill))
          }}
        />
      </Section>
      <Events state={s} onAll={() => setEventsOpen(true)} />
      {hub && <Broken state={s} />}

      <OverrideSheet module={om} onClose={() => setOverrideId(undefined)} onChange={(m, patch) => void putModule(m, patch)} />
      <ProfileSheet open={profileOpen} state={s} uploading={uploading} onClose={() => setProfileOpen(false)} onReplace={pick} onRemove={() => setRemoving(true)} />
      <Sheet open={eventsOpen} onClose={() => setEventsOpen(false)} title={t('tunnel.events.title')}>
        <Section>
          <EventRows events={s.events} />
        </Section>
      </Sheet>
      <ActionSheet open={removing} title={t('tunnel.remove.confirm')} text={removeText} action={t('tunnel.remove.action')} onConfirm={() => void remove()} onCancel={() => setRemoving(false)} />
      <EndSessions
        sessions={pendingEnd?.ended ?? NONE}
        open={!!pendingEnd}
        onConfirm={() => {
          const p = pendingEnd
          setPendingEnd(undefined)
          p?.run()
        }}
        onCancel={() => setPendingEnd(undefined)}
      />
    </>
  )
}

// ---------------------------------------------------------------- empty and unavailable

/** CenterCard is the card of a state with nothing to manage yet: the router glyph, a title, a line, an action. */
function CenterCard({ title, text, children, footer }: { title: string; text: ReactNode; children?: ReactNode; footer?: string }) {
  return (
    <Section footer={footer}>
      <div className="flex flex-col items-center px-4 pt-7 pb-4 text-center" data-testid="tunnel-center">
        <span aria-hidden className="grid size-14 place-items-center rounded-[14px] bg-fill text-label-2">
          <Router className="size-7" strokeWidth={1.8} />
        </span>
        <h2 className="mt-4 type-title-3">{title}</h2>
        <div className="mt-1.5 max-w-[30rem] type-subheadline text-label-2">{text}</div>
        {children}
      </div>
    </Section>
  )
}

function EmptyCard({ problems, uploading, onPick }: { problems?: TunnelProblem[]; uploading: boolean; onPick: () => void }) {
  const { t } = useTranslation()
  return (
    <CenterCard title={t('tunnel.empty.title')} text={t('tunnel.empty.text')} footer={t('tunnel.empty.footnote')}>
      {problems && <Problems problems={problems} className="mt-5" />}
      <Button className="mt-5 w-full" variant={problems ? 'tinted' : 'filled'} size="lg" loading={uploading} icon={<Upload aria-hidden className="size-5" />} onClick={onPick}>
        {problems ? t('tunnel.upload_another') : t('tunnel.upload')}
      </Button>
    </CenterCard>
  )
}

/** UnavailableCard: the server cannot run tunnels; the family reads fixed words, the superadmin the deployer's reason. */
function UnavailableCard({ state: s }: { state: TunnelState }) {
  const { t } = useTranslation()
  return (
    <CenterCard
      title={t('tunnel.unavailable.title')}
      text={
        s.scope === 'hub' && s.reason ? (
          <span dir="ltr" className="font-mono text-[13px] [overflow-wrap:anywhere]">
            {s.reason}
          </span>
        ) : (
          t('tunnel.unavailable.text')
        )
      }
    />
  )
}

/** Problems is a refused upload's list: one calm danger-tinted box, a line each, the line number first. */
function Problems({ problems, className }: { problems: TunnelProblem[]; className?: string }) {
  const { t } = useTranslation()
  return (
    <div role="alert" className={cn('w-full rounded-md bg-[color-mix(in_srgb,var(--danger)_8%,transparent)] px-4 py-3.5 text-start dark:bg-[color-mix(in_srgb,var(--danger)_11%,transparent)]', className)}>
      <p className="flex items-center gap-2 type-headline text-danger-text">
        <CircleAlert aria-hidden className="size-[18px] shrink-0" />
        {t('tunnel.problems.title')}
      </p>
      <ul className="mt-2 flex flex-col gap-1.5">
        {problems.map((p, i) => (
          <li key={i} className="type-subheadline text-label">
            {p.line ? t('tunnel.problems.line', { line: p.line, text: problemText(p, t) }) : problemText(p, t)}
          </li>
        ))}
      </ul>
    </div>
  )
}

// ---------------------------------------------------------------- status

function StatusCard({
  state: s,
  look,
  onProfile,
  onReplace,
  replacing,
  onChecked,
}: {
  state: TunnelState
  look: TunnelLook
  onProfile: () => void
  onReplace: () => void
  replacing: boolean
  onChecked: (check: TunnelCheck) => void
}) {
  const { t } = useTranslation()
  const lang = useLang()
  const now = useNow(10_000)
  const [checking, setChecking] = useState(false)
  const words = statusWords(s, look, t, lang)
  const broken = isBroken(look)
  const down = isDown(look)
  const hub = s.scope === 'hub'
  const Glyph = broken ? CircleAlert : Router

  const check = async () => {
    setChecking(true)
    try {
      const res = await api.post<TunnelCheck>(`${tunnelPath(s.scope)}/check`, {})
      onChecked({ ...res, at: res.at || new Date().toISOString() })
      if (!res.ok) toast(hub && res.error ? res.error : t('tunnel.check.failed'), 'warning')
    } catch (err) {
      toast(isApiError(err, 'rate_limited') ? t('tunnel.check.too_often') : isApiError(err, 'upstream') ? t('tunnel.check.failed') : errorText(err, t), 'warning')
    } finally {
      setChecking(false)
    }
  }

  // The footnote under the card: how fresh the status is, what to do while down, and the hub's warnings.
  const handshake = s.status?.latest_handshake
  const fresh =
    look === 'up' && handshake
      ? [t('tunnel.up.answered', { ago: agoShort(handshake, now, t) }), s.check && t('tunnel.up.checked', { time: fmtTime(s.check.at, lang) })]
      : undefined
  const advice = down ? t(hub ? 'tunnel.down.footnote_hub' : 'tunnel.down.footnote') : undefined
  const warning = warningParts(s, t)
  const footnote = (fresh || advice || warning.length > 0) && (
    <span className="flex flex-col gap-1">
      {fresh && <MetaLine parts={fresh} />}
      {advice && <span>{advice}</span>}
      {warning.length > 0 && (
        <span className="flex items-start gap-1 font-medium text-warning-text" data-testid="tunnel-warning">
          <WarningMark className="mt-px" />
          <MetaLine className="min-w-0 flex-1" parts={warning} />
        </span>
      )}
    </span>
  )
  const deployerWords = hub && (down || broken) ? s.status?.error : undefined
  const checkButton = (look === 'up' || down) && (
    <Button variant="plain" size="sm" loading={checking} onClick={() => void check()} className="-me-1 min-h-11">
      {t('tunnel.check')}
    </Button>
  )

  return (
    <Section footer={footnote || undefined} id="tunnel-status" label={words.title}>
      <CardRow
        testId="tunnel-status"
        lead={
          <span aria-hidden className={cn('inline-grid size-[30px] place-items-center rounded-sm text-white', TILE_BG[lookTone(look)])}>
            <Glyph className="size-[18px]" strokeWidth={2} />
          </span>
        }
        title={<span className="type-headline">{words.title}</span>}
        body={
          <>
            <MetaLine parts={words.parts} />
            {deployerWords && (
              <span dir="ltr" className="block font-mono text-[13px] leading-[18px] [overflow-wrap:anywhere]">
                {deployerWords}
              </span>
            )}
          </>
        }
        interactiveTrailing
        trailing={look === 'connecting' ? <Spinner size="sm" /> : checkButton || undefined}
      />
      {broken && (
        <CardRow
          lead={replacing ? <Spinner size="sm" /> : <Upload aria-hidden className="size-5 text-accent" strokeWidth={2.1} />}
          title={<span className="text-accent-text">{t('tunnel.replace')}</span>}
          onClick={onReplace}
        />
      )}
      {s.profile && (
        <CardRow
          lead={<DocTile />}
          title={t('tunnel.profile.row')}
          trailing={
            <>
              <RowValue className="font-mono text-[15px]">{s.profile.endpoint_host}</RowValue>
              <ChevronRight aria-hidden className="size-4 shrink-0 text-label-3 rtl:-scale-x-100" strokeWidth={2.5} />
            </>
          }
          onClick={onProfile}
        />
      )}
    </Section>
  )
}

// ---------------------------------------------------------------- modules

function OwnBadge() {
  const { t } = useTranslation()
  return <Badge tone="accent">{t('tunnel.badge.own')}</Badge>
}

function Badge({ tone, children }: { tone: string; children: ReactNode }) {
  return <span className={cn('inline-block rounded-full px-[7px] text-[12px] leading-[17px] font-semibold whitespace-nowrap', badgeClass(tone))}>{children}</span>
}

/** RouteBadge is a route's state as a tinted badge (P2), the element of «на связи» and «свой режим»: no dot. */
function RouteBadge({ route }: { route: TunnelRoute | null }) {
  const { t } = useTranslation()
  const lang = useLang()
  return <Badge tone={routeTone(route?.state)}>{routeWords(route, t, lang)}</Badge>
}

function Modules({ state: s, onToggle, onOpen }: { state: TunnelState; onToggle: (m: TunnelModule, on: boolean) => void; onOpen: (m: TunnelModule) => void }) {
  const { t } = useTranslation()
  const lang = useLang()
  const hub = s.scope === 'hub'
  return (
    <Section header={t('tunnel.modules.header')} footer={t(hub ? 'tunnel.modules.footer_hub' : 'tunnel.modules.footer')} className="mt-8" id="tunnel-modules">
      {s.modules.flatMap((m) => {
        // Named as its tab is, in the person's language, as every screen names a service.
        const name = adminName(m, lang)
        const own = hasOwnSettings(m)
        const described = m.on || own
        const route = hub && m.on ? m.route : undefined
        const words = route?.state === 'error' ? route.error : undefined
        const sessions = !hub && m.on ? (m.sessions ?? []) : []
        const row = (
          <CardRow
            key={m.id}
            testId={`tunnel-module-${m.id}`}
            lead={<ModuleTile id={m.id} size="sm" />}
            title={name}
            body={
              described || route !== undefined ? (
                <>
                  {described && <MetaLine parts={summaryParts(m, t)} badge={own ? <OwnBadge /> : undefined} className="max-w-full" />}
                  {route !== undefined && <RouteBadge route={route} />}
                  {words && (
                    <span dir="ltr" className="block font-mono text-[12px] leading-[17px] [overflow-wrap:anywhere]">
                      {words}
                    </span>
                  )}
                </>
              ) : undefined
            }
            interactiveTrailing
            trailing={
              <>
                {/* «•••» on every row, a switched-off one too: its own settings stay reachable. Its 44 px target
                    overflows a 32 px box, so the text column keeps room on a phone. */}
                <button
                  type="button"
                  aria-label={t('tunnel.row.menu', { module: name })}
                  onClick={() => onOpen(m)}
                  className="-ms-2 -me-1 inline-grid size-11 shrink-0 place-items-center rounded-full text-label-2 hover:text-label"
                >
                  <Ellipsis aria-hidden className="size-5" strokeWidth={2.4} />
                </button>
                <Switch checked={m.on} disabled={!m.eligible && !m.on} onChange={(v) => onToggle(m, v)} aria-label={name} />
              </>
            }
          />
        )
        return [
          row,
          ...sessions.map((x) => (
            <CardRow
              key={`${m.id}:${x.person}`}
              testId={`tunnel-session-${x.person}`}
              lead={<PersonCircle person={{ id: x.person, name: shownName(x.name, t), color: x.color ?? undefined }} size={30} />}
              title={shownName(x.name, t)}
              body={<RouteBadge route={x.route} />}
            />
          )),
        ]
      })}
    </Section>
  )
}

// ---------------------------------------------------------------- events

/** The event glyphs: filled status circles as in Vault's «Activity» (D7): a drop is the orange circle with «!». */
const EVENT_LOOK: Record<TunnelEventKind, { name: string; cls: string }> = {
  restored: { name: 'done', cls: 'text-success' },
  down_blocked: { name: 'alert', cls: 'text-warning' },
  down_direct: { name: 'alert', cls: 'text-warning' },
  profile: { name: 'doc', cls: 'text-label-3' },
}

function EventRows({ events }: { events: TunnelState['events'] }) {
  const { t } = useTranslation()
  const lang = useLang()
  const now = useNow()
  return (
    <>
      {events.map((e, i) => {
        const look = EVENT_LOOK[e.kind] ?? EVENT_LOOK.profile
        return (
          <Row
            key={i}
            iconInset
            leading={<StatusGlyph name={look.name} className={look.cls} />}
            title={t(`tunnel.event.${e.kind}`, { defaultValue: e.kind })}
            subtitle={<span className="tabular-nums">{dayTime(e.at, lang, now, t)}</span>}
            subtitleLines={1}
            wrap
          />
        )
      })}
    </>
  )
}

function Events({ state: s, onAll }: { state: TunnelState; onAll: () => void }) {
  const { t } = useTranslation()
  const events = s.events
  if (events.length === 0) return null
  return (
    <Section header={t('tunnel.events.header')} className="mt-8" id="tunnel-events">
      <EventRows events={events.slice(0, 3)} />
      {events.length > 3 && <Row onClick={onAll} iconInset leading={<span className="w-[30px]" />} title={t('tunnel.events.all', { n: events.length })} chevron />}
    </Section>
  )
}

// ---------------------------------------------------------------- the profile sheet

function ProfileSheet({
  open,
  state: s,
  uploading,
  onClose,
  onReplace,
  onRemove,
}: {
  open: boolean
  state: TunnelState
  uploading: boolean
  onClose: () => void
  onReplace: () => void
  onRemove: () => void
}) {
  const { t } = useTranslation()
  const lang = useLang()
  const now = useNow()
  const p = s.profile
  if (!p) return null
  const warnings = p.warnings
  const fact = (label: string, value: string, mono = true) => (
    <Row
      title={label}
      trailing={
        <span dir="ltr" className={cn('truncate', mono && 'font-mono text-[15px]')}>
          {value}
        </span>
      }
    />
  )
  return (
    <Sheet open={open} onClose={onClose} title={t('tunnel.profile.title')}>
      <Section>
        {fact(t('tunnel.fact.router'), `${p.endpoint_host}:${p.endpoint_port}`)}
        {fact(t('tunnel.fact.address'), p.address.replace(/\/32$/, ''))}
        {fact(t('tunnel.fact.key'), p.peer_fingerprint)}
        {fact(t('tunnel.fact.psk'), t(p.preshared_key ? 'tunnel.fact.yes' : 'tunnel.fact.no'), false)}
        {fact(t('tunnel.fact.uploaded'), dayTime(p.uploaded_at, lang, now, t), false)}
      </Section>
      {warnings.length > 0 && (
        <Section header={t('tunnel.notes')} className="mt-6">
          {warnings.map((w, i) => (
            <CardRow key={i} lead={<StatusGlyph name="attention" className="text-warning" />} title={<span className="type-subheadline">{problemText(w, t)}</span>} />
          ))}
        </Section>
      )}
      <Section className="mt-6" footer={t('tunnel.replace.footnote')}>
        {/* The hub's 44 px accent row, as in the approved sheet: a sheet row, not a card row with a tile. */}
        <Row
          onClick={onReplace}
          accent
          iconInset
          leading={<span className="grid w-[30px] place-items-center text-accent-text">{uploading ? <Spinner size="sm" /> : <Upload aria-hidden className="size-5" />}</span>}
          title={t('tunnel.replace')}
        />
      </Section>
      <Section className="mt-6">
        <Row centered destructive title={t('tunnel.remove')} onClick={onRemove} />
      </Section>
    </Sheet>
  )
}

// ---------------------------------------------------------------- the hub's broken family tunnels

function Broken({ state: s }: { state: TunnelState }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const list = s.broken ?? []
  if (list.length === 0) return null
  const remove = async (account: string) => {
    try {
      const done = await withStepUp(async () => {
        await api.del(`/admin/tunnel/families/${seg(account)}`)
        return true
      }, t('tunnel.stepup.broken'))
      if (done === undefined) return
      qc.setQueryData<TunnelState>(tunnelKey('hub'), (old) => old && { ...old, broken: (old.broken ?? []).filter((b) => b.account !== account) })
      void qc.invalidateQueries({ queryKey: tunnelKey('hub') })
    } catch (err) {
      toast(errorText(err, t), 'warning')
    }
  }
  return (
    <Section header={t('tunnel.broken.header')} footer={t('tunnel.broken.footer')} className="mt-8" id="tunnel-broken">
      {list.map((b) => (
        <Row
          key={b.account}
          title={
            <span dir="ltr" className="font-mono text-[15px]">
              {b.account}
            </span>
          }
          subtitle={t(brokenKey(b.error), { defaultValue: b.error })}
          trailing={
            <Button variant="destructive" size="sm" className="min-h-11" onClick={() => void remove(b.account)}>
              {t('tunnel.broken.remove')}
            </Button>
          }
        />
      ))}
    </Section>
  )
}

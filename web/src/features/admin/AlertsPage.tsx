import {
  api,
  Button,
  EmptyState,
  ErrorState,
  errorText,
  fmtDateTime,
  IconTile,
  Page,
  quote,
  Row,
  RowValue,
  Section,
  Sheet,
  SheetFooter,
  SkeletonRows,
  StatusDot,
  SwitchRow,
  TextField,
  toast,
  useDelayed,
  useLang,
  useStepUp,
} from '@devxpro/mcp-gatekeeper-ui'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Bell, CircleCheck, HardDrive, Send, Server } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ModuleTile } from '@/components/ui/tile'
import { moduleAlerts, resourceAlerts } from '@/lib/alerts'
import { qk, useAdminModules, useAlerts, useTelegram } from '@/lib/queries'
import { fmtShare, type ResourceAlert } from '@/lib/resources'
import { adminName } from '@/lib/tabs'
import type { TelegramSettings } from '@/lib/types'

// "Alerts" (/admin/alerts): where the admin alerts go (Telegram: a bot token, write-only, and a chat id), which
// modules the hub checks, and the alerts that are active now. An alert shows the module, the family's account id and
// since when: nothing more (docs/SECURITY.md, the no-data-path rule).

export function AlertsPage() {
  const { t } = useTranslation()
  const lang = useLang()
  const alerts = useAlerts()
  const telegram = useTelegram()
  const modules = useAdminModules()
  const [editing, setEditing] = useState(false)
  const [sending, setSending] = useState(false)
  const showSkeleton = useDelayed(alerts.isPending)
  const active = moduleAlerts(alerts.data)
  const nameOf = (id: string) => {
    const m = modules.data?.find((x) => x.id === id)
    return m ? adminName(m, lang) : id
  }
  const ready = !!telegram.data?.token_set && !!telegram.data?.chat_id

  const sendTest = async () => {
    setSending(true)
    try {
      await api.post('/admin/alerts/telegram/test', {})
      toast(t('alerts.telegram.test.sent'))
    } catch (err) {
      toast(errorText(err, t), 'warning')
    } finally {
      setSending(false)
    }
  }

  return (
    <Page title={t('alerts.title')} back={{ to: '/admin', label: t('tab.admin') }}>
      <Section header={t('telegram.title')} footer={t('alerts.telegram.footer')}>
        <Row
          onClick={() => setEditing(true)}
          iconInset
          leading={<IconTile icon={Send} color="blue" />}
          title={t('telegram.title')}
          trailing={<RowValue className="font-mono">{ready ? <span dir="ltr">{telegram.data?.chat_id}</span> : t('alerts.telegram.off')}</RowValue>}
          chevron
        />
        <Row
          onClick={() => void sendTest()}
          disabled={!ready || sending}
          iconInset
          leading={<span className="w-[30px]" />}
          title={t('alerts.telegram.test')}
          accent
        />
      </Section>

      <WatchedSection />

      <Section header={t('alerts.active')} footer={active.length > 0 ? t('alerts.footer') : undefined} className="mt-8">
        {alerts.error && !alerts.data ? (
          <ErrorState compact text={errorText(alerts.error, t)} onRetry={() => void alerts.refetch()} />
        ) : !alerts.data ? (
          showSkeleton && <SkeletonRows rows={2} bare />
        ) : active.length === 0 ? (
          <EmptyState compact icon={CircleCheck} title={t('alerts.empty')} text={t('alerts.empty.text')} />
        ) : (
          active.map((a) => (
            <Row
              key={`${a.module}|${a.account ?? ''}`}
              to={`/admin/modules/${encodeURIComponent(a.module)}`}
              className="[--row-inset:60px]"
              leading={<ModuleTile id={a.module} size="sm" />}
              title={nameOf(a.module)}
              subtitle={
                <span className="inline-flex items-center gap-1.5">
                  <StatusDot tone="danger" />
                  <span className={a.account ? 'font-mono' : undefined} dir={a.account ? 'ltr' : undefined}>{a.account ?? t('alerts.down')}</span>
                  <span>· {t('alerts.since', { time: fmtDateTime(a.since, lang) })}</span>
                </span>
              }
              chevron
            />
          ))
        )}
      </Section>

      <ResourceAlertsSection alerts={resourceAlerts(alerts.data)} nameOf={nameOf} />

      <TelegramSheet open={editing} settings={telegram.data} onClose={() => setEditing(false)} />
    </Page>
  )
}


/**
 * ResourceAlertsSection lists the resource alerts: a container at 90 % of its own memory limit for 3 minutes (its
 * module, its role and the share, never a person's or family's name) and a disk under 10 % free. Each opens its
 * section of «Ресурсы». Nothing shows while there are none.
 */
function ResourceAlertsSection({ alerts, nameOf }: { alerts: ResourceAlert[]; nameOf: (id: string) => string }) {
  const { t } = useTranslation()
  const lang = useLang()
  if (alerts.length === 0) return null
  const since = (at: string) => t('alerts.since', { time: fmtDateTime(at, lang) })
  return (
    <Section id="alerts-resources" header={t('alerts.resources')} footer={t('alerts.resources.footer')} className="mt-8">
      {alerts.map((a) =>
        a.kind === 'disk' ? (
          <Row
            key="disk"
            to="/admin/resources?tab=disk"
            iconInset
            leading={<IconTile icon={HardDrive} color="red" />}
            title={t('alerts.disk')}
            subtitle={
              <span className="inline-flex items-center gap-1.5">
                <StatusDot tone="danger" />
                <span>
                  {t('alerts.disk.text', { percent: fmtShare(a.free_percent, lang) })} · {since(a.since)}
                </span>
              </span>
            }
            chevron
          />
        ) : (
          <Row
            key={a.container}
            to="/admin/resources?tab=modules"
            className="[--row-inset:60px]"
            leading={a.module ? <ModuleTile id={a.module} size="sm" /> : <IconTile icon={Server} color="gray" />}
            title={a.module ? nameOf(a.module) : t('res.core')}
            subtitle={
              <span className="inline-flex items-center gap-1.5">
                <StatusDot tone="danger" />
                <span>
                  {t('alerts.memory.text', { role: t(`res.role_plain.${a.role}`, { defaultValue: a.role }), percent: fmtShare(a.percent, lang) })} · {since(a.since)}
                </span>
              </span>
            }
            chevron
          />
        ),
      )}
    </Section>
  )
}

/**
 * WatchedSection picks the modules the hub checks for the alerts: a switch for every installed module, and for a
 * watched one that is not installed, so it can be switched off. A switch needs step-up and is optimistic (DESIGN.md
 * §7): it flips at once and goes back on an error or a cancelled confirmation.
 */
export function WatchedSection() {
  const { t } = useTranslation()
  const lang = useLang()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const telegram = useTelegram()
  const modules = useAdminModules()
  const showSkeleton = useDelayed(telegram.isPending || modules.isPending)
  const watched = telegram.data?.watched ?? []
  const toggle = useMutation({
    mutationFn: ({ name, on, next }: { name: string; on: boolean; next: string[] }) =>
      withStepUp(
        () => api.put<TelegramSettings>('/admin/alerts/telegram', { watched: next }),
        t(on ? 'stepup.action.watch' : 'stepup.action.unwatch', { module: quote(name, lang) }),
      ),
    onMutate: async ({ next }) => {
      await qc.cancelQueries({ queryKey: qk.telegram })
      const before = qc.getQueryData<TelegramSettings>(qk.telegram)
      qc.setQueryData<TelegramSettings>(qk.telegram, (s) => s && { ...s, watched: next })
      return { before }
    },
    onSuccess: (res, _v, ctx) => {
      if (res) qc.setQueryData(qk.telegram, res)
      else if (ctx?.before) qc.setQueryData(qk.telegram, ctx.before)
    },
    onError: (err, _v, ctx) => {
      if (ctx?.before) qc.setQueryData(qk.telegram, ctx.before)
      toast(errorText(err, t), 'warning')
    },
  })
  const installed = modules.data ?? []
  const rows = [
    ...installed.map((m) => ({ id: m.id, name: adminName(m, lang), missing: false })),
    ...watched.filter((id) => !installed.some((m) => m.id === id)).map((id) => ({ id, name: id, missing: true })),
  ]
  const failed = (telegram.error && !telegram.data) || (modules.error && !modules.data)

  return (
    <Section id="alerts-watched" header={t('alerts.watched')} footer={t('alerts.watched.footer')} className="mt-8">
      {failed ? (
        <ErrorState
          compact
          text={errorText(telegram.error ?? modules.error, t)}
          onRetry={() => {
            void telegram.refetch()
            void modules.refetch()
          }}
        />
      ) : !telegram.data || !modules.data ? (
        showSkeleton && <SkeletonRows rows={2} bare />
      ) : rows.length === 0 ? (
        <EmptyState compact icon={Bell} title={t('admin.modules.empty.title')} />
      ) : (
        rows.map((r) => (
          <SwitchRow
            key={r.id}
            leading={<ModuleTile id={r.id} size="sm" />}
            title={r.name}
            subtitle={r.missing ? t('alerts.watched.missing') : undefined}
            checked={watched.includes(r.id)}
            onChange={(on) => toggle.mutate({ name: r.name, on, next: on ? [...watched, r.id] : watched.filter((x) => x !== r.id) })}
            disabled={toggle.isPending}
          />
        ))
      )}
    </Section>
  )
}

/** TelegramSheet edits the chat id and the bot token; the token is write-only, and an empty field keeps it. */
function TelegramSheet({ open, settings, onClose }: { open: boolean; settings?: TelegramSettings; onClose: () => void }) {
  const { t } = useTranslation()
  return (
    <Sheet open={open} onClose={onClose} title={t('telegram.title')}>
      {open && <TelegramForm key={settings?.chat_id ?? ''} settings={settings} onDone={onClose} />}
    </Sheet>
  )
}

function TelegramForm({ settings, onDone }: { settings?: TelegramSettings; onDone: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { withStepUp } = useStepUp()
  const [chat, setChat] = useState(settings?.chat_id ?? '')
  const [token, setToken] = useState('')
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)

  const save = async () => {
    const body: { chat_id: string; token?: string } = { chat_id: chat.trim() }
    if (token.trim() !== '') body.token = token.trim()
    setBusy(true)
    setError(undefined)
    try {
      const res = await withStepUp(() => api.put<TelegramSettings>('/admin/alerts/telegram', body), t('stepup.action.telegram'))
      if (res === undefined) return
      qc.setQueryData(qk.telegram, res)
      toast(t('telegram.saved'))
      onDone()
    } catch (err) {
      setError(errorText(err, t))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form
      id="telegram-form"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void save()
      }}
    >
      <p className="mb-5 px-1 type-subheadline text-label-2">{t('telegram.text')}</p>
      <div className="flex flex-col gap-5">
        <TextField
          label={t('telegram.chat')}
          mono
          value={chat}
          placeholder="-1001234567890"
          onChange={(e) => setChat(e.target.value)}
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
        />
        <TextField
          label={t('telegram.token')}
          secret
          mono
          value={token}
          placeholder={settings?.token_set ? t('secrets.keep') : '123456:AA…'}
          onChange={(e) => setToken(e.target.value)}
          autoComplete="new-password"
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
        />
      </div>
      {error && (
        <p role="alert" className="mt-4 px-1 type-footnote text-danger-text">
          {error}
        </p>
      )}
      <SheetFooter>
        <Button type="submit" form="telegram-form" variant="filled" size="lg" loading={busy}>
          {t('common.save')}
        </Button>
      </SheetFooter>
    </form>
  )
}

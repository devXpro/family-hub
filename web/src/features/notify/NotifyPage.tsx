import {
  ActionSheet,
  api,
  EmptyState,
  errorText,
  ErrorState,
  fmtDate,
  fmtRelative,
  ltr,
  Page,
  Row,
  Section,
  seg,
  SkeletonRows,
  Spinner,
  SwitchRow,
  toast,
  useAccount,
  useDelayed,
  useLang,
  useNow,
} from '@devxpro/mcp-gatekeeper-ui'
import { useQueryClient } from '@tanstack/react-query'
import { BellOff, Smartphone } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  declaredKinds,
  devicesOf,
  isOn,
  rings,
  setRing,
  setSwitch,
  switchedModules,
  testKinds,
  withoutDevice,
  type NotifyDevice,
  type NotifyKind,
  type NotifyModule,
  type NotifyState,
} from '@/lib/notify'
import { PageTitle } from '@/components/ui/page-title'
import { qk, useNotify } from '@/lib/queries'
import { tabLabel } from '@/lib/tabs'
import type { FHAccount } from '@/lib/types'

// "Notifications and calls" (/account/notifications, docs/PUSH.md "Switches" and "Devices"): per service, a switch for
// each kind it declared (optimistic, like the services' own switch), and the person's own devices with their own
// switch, a test of each kind and "Delete". The web registers no device: only the iPhone app does.

export function NotifyPage() {
  const { t } = useTranslation()
  const notify = useNotify()
  const showSkeleton = useDelayed(notify.isPending)
  return (
    <Page title={t('notify.title')} back={{ to: '/account', label: t('tab.account') }} largeTitle={false}>
      <PageTitle>{t('notify.title')}</PageTitle>
      {notify.error && !notify.data ? (
        <ErrorState text={errorText(notify.error, t)} onRetry={() => void notify.refetch()} />
      ) : !notify.data ? (
        showSkeleton && <SkeletonRows rows={3} />
      ) : (
        <Content state={notify.data} />
      )}
    </Page>
  )
}

function Content({ state }: { state: NotifyState }) {
  const { t } = useTranslation()
  const modules = switchedModules(state)
  const devices = devicesOf(state)
  return (
    <>
      <p className="px-4 pb-6 type-footnote text-label-2">{t(state.push ? 'notify.intro' : 'notify.off')}</p>
      {modules.length === 0 ? (
        <EmptyState compact icon={BellOff} title={t('notify.modules.empty.title')} text={t('notify.modules.empty.text')} />
      ) : (
        modules.map((m) => <ModuleSwitches key={m.id} module={m} />)
      )}
      <h2 className="mt-10 px-4 pb-2 type-title-3">{t('notify.devices')}</h2>
      {devices.length === 0 ? (
        <EmptyState compact icon={Smartphone} title={t('notify.devices.empty.title')} text={t('notify.devices.empty.text')} />
      ) : (
        devices.map((d) => <DeviceCard key={d.id} device={d} />)
      )}
    </>
  )
}

/** useNotifyCache reads and writes the cached GET /api/me/notify, which the switches change before the hub answers. */
function useNotifyCache() {
  const qc = useQueryClient()
  return {
    get: () => qc.getQueryData<NotifyState>(qk.notify),
    set: (next: NotifyState | undefined) => qc.setQueryData(qk.notify, next),
    /** change applies fn to the cached state and returns the state before, for putting it back. */
    async change(fn: (s: NotifyState) => NotifyState) {
      await qc.cancelQueries({ queryKey: qk.notify })
      const before = qc.getQueryData<NotifyState>(qk.notify)
      if (before) qc.setQueryData(qk.notify, fn(before))
      return before
    },
  }
}

function ModuleSwitches({ module: m }: { module: NotifyModule }) {
  const { t } = useTranslation()
  const lang = useLang()
  // Named as its tab (and its Services card) is, in the person's language; a module without a tab by its name.
  const tab = useAccount<FHAccount>().data?.modules?.find((x) => x.id === m.id)?.tab
  const name = (tab && tabLabel(tab, lang)) || m.name
  const cache = useNotifyCache()
  const toggle = async (kind: NotifyKind, on: boolean) => {
    const before = await cache.change((s) => setSwitch(s, m.id, kind, on))
    try {
      await api.put(`/me/notify/${seg(m.id)}`, { [kind]: on })
    } catch (err) {
      cache.set(before)
      toast(errorText(err, t), 'warning')
    }
  }
  return (
    <Section header={name} id={`notify-${m.id}`}>
      {declaredKinds(m).map((kind) => (
        <SwitchRow key={kind} title={t(`notify.kind.${kind}`)} subtitle={t(`notify.kind.${kind}.hint`)} checked={isOn(m, kind)} onChange={(on) => void toggle(kind, on)} />
      ))}
    </Section>
  )
}

/** Fingerprint is a key's fingerprint in a fixed-width face, always left to right (it is Latin letters and digits). */
function Fingerprint({ value }: { value: string }) {
  const lang = useLang()
  return <span className="font-mono tracking-wide">{ltr(value, lang)}</span>
}

function DeviceCard({ device: d }: { device: NotifyDevice }) {
  const { t } = useTranslation()
  const lang = useLang()
  const now = useNow()
  const cache = useNotifyCache()
  const [testing, setTesting] = useState<NotifyKind>()
  const [deleting, setDeleting] = useState(false)

  const ring = async (on: boolean) => {
    const before = await cache.change((s) => setRing(s, d.id, on))
    try {
      await api.patch(`/me/devices/${seg(d.id)}`, { ring: on })
    } catch (err) {
      cache.set(before)
      toast(errorText(err, t), 'warning')
    }
  }

  const test = async (kind: NotifyKind) => {
    setTesting(kind)
    try {
      await api.post(`/me/devices/${seg(d.id)}/test`, { kind })
      toast(t(`notify.test.${kind}.sent`))
    } catch (err) {
      // 429 is "Too many tries": five tests per person in ten minutes.
      toast(errorText(err, t), 'warning')
    } finally {
      setTesting(undefined)
    }
  }

  const remove = async () => {
    setDeleting(false)
    try {
      await api.del(`/me/devices/${seg(d.id)}`)
      const s = cache.get()
      if (s) cache.set(withoutDevice(s, d.id))
      toast(t('notify.device.deleted'))
    } catch (err) {
      toast(errorText(err, t), 'warning')
    }
  }

  const seen = t('notify.device.seen', { time: fmtRelative(d.last_used_at ?? d.created_at, lang, now) })
  const added = t('notify.device.added', { date: fmtDate(d.created_at, lang) })
  return (
    <>
      <Section header={d.name} id={`notify-device-${d.id}`} footer={`${seen} · ${added}`}>
        {rings(d) && (
          <SwitchRow
            title={t('notify.ring')}
            checked={d.ring}
            onChange={(on) => void ring(on)}
          />
        )}
        {d.keys && (
          <>
            <Row title={t('notify.device.keys.sign')} subtitle={<Fingerprint value={d.keys.sign} />} />
            <Row title={t('notify.device.keys.agree')} subtitle={<Fingerprint value={d.keys.agree} />} />
          </>
        )}
        {testKinds(d).map((kind) => (
          <Row
            key={kind}
            accent
            title={t(`notify.test.${kind}`)}
            disabled={testing !== undefined}
            trailing={testing === kind ? <Spinner size="sm" /> : undefined}
            onClick={() => void test(kind)}
          />
        ))}
        <Row destructive title={t('notify.device.delete')} aria-label={t('notify.device.delete.label', { name: d.name })} onClick={() => setDeleting(true)} />
      </Section>
      <ActionSheet
        open={deleting}
        title={t('notify.device.delete.confirm', { name: d.name })}
        text={t('notify.device.delete.text')}
        action={t('notify.device.delete')}
        onConfirm={() => void remove()}
        onCancel={() => setDeleting(false)}
      />
    </>
  )
}

import { CircleAlert } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { LiveNotice } from '@/lib/live'

/** How long a notice line stays. */
export const NOTICE_MS = 4000

/**
 * NoticeLine is a calm result line over the picture's top (LIVE-SPEC «notice»): a refused address, no field to paste
 * into, a paste that went in only in part, a clipboard the browser would not read. The viewer's own words for a code it
 * knows; it goes after NOTICE_MS, and a new notice (or the same again) shows anew.
 */
export function NoticeLine({ notice }: { notice?: LiveNotice & { seq: number } }) {
  const { t } = useTranslation()
  const [gone, setGone] = useState(0)
  const seq = notice?.seq ?? 0
  useEffect(() => {
    if (!seq) return
    const timer = setTimeout(() => setGone(seq), NOTICE_MS)
    return () => clearTimeout(timer)
  }, [seq])
  if (!notice || seq === gone) return null
  const text =
    notice.code === 'address_refused'
      ? t('live.notice.refused')
      : notice.code === 'navigate_failed'
        ? t('live.notice.failed')
        : notice.code === 'nothing_focused'
        ? t('live.notice.nofield')
        : notice.code === 'paste_partial'
          ? t('live.notice.partial', { n: notice.n, count: notice.of })
          : notice.code === 'clipboard'
            ? t('live.notice.clipboard')
            : ''
  if (!text) return null
  return (
    <p
      key={seq}
      role="status"
      data-notice={notice.code}
      className="flex max-w-[460px] items-center gap-2.5 rounded-[22px] bg-surface-2/95 px-4 py-2.5 type-subheadline text-label shadow-[0_0_0_1px_rgba(0,0,0,0.08),0_10px_30px_rgba(0,0,0,0.25)] backdrop-blur-md dark:shadow-[0_0_0_1px_rgba(255,255,255,0.12),0_10px_30px_rgba(0,0,0,0.45)]"
    >
      <CircleAlert aria-hidden className="size-5 shrink-0 text-warning" strokeWidth={2.2} />
      <span className="min-w-0 break-words">{text}</span>
    </p>
  )
}

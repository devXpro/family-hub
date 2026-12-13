import { useTranslation } from 'react-i18next'

/**
 * DemoBanner says, on every page of a demo build, that the data is made up and nothing is kept. It floats over the page
 * (above the phone's tab bar, at the bottom of a wide window) and takes no taps, so it hides no control for long. The
 * text is the `demo.banner` string.
 */
export function DemoBanner() {
  const { t } = useTranslation()
  return (
    <div
      role="note"
      className="pointer-events-none fixed inset-x-0 bottom-[calc(57px+env(safe-area-inset-bottom))] z-40 flex justify-center px-3 lg:bottom-3 lg:ps-[var(--sidebar-w)]"
    >
      <p className="type-footnote rounded-full bg-accent-fill px-3 py-1 text-center font-semibold text-white shadow-[var(--shadow-sheet)]">{t('demo.banner')}</p>
    </div>
  )
}

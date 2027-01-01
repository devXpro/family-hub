import { Button, cn, fade, spring, Spinner, SurfaceContext, useIsPhone } from '@devxpro/mcp-gatekeeper-ui'
import { Check } from 'lucide-react'
import { AnimatePresence, motion } from 'motion/react'
import { createContext, useContext, useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'

// The sheet of a module's form: the iOS modal look. On a phone it opens at full height from the bottom, on a wide
// screen it is a centred dialog; both have the same header, "Cancel" on the left, the title in the middle and the
// primary action on the right (the content puts it there with <SheetPrimary>). Built on the native <dialog> shown with
// showModal(), like the package's Sheet: the browser traps focus, makes the page behind inert and sends Escape as
// "cancel". Nothing injects a <style> element, so the strict CSP holds.

const PrimaryContext = createContext<HTMLDivElement | null>(null)

/** SheetPrimary puts its button in the right of the sheet's header, from anywhere inside the sheet. */
export function SheetPrimary({ children }: { children: ReactNode }) {
  const el = useContext(PrimaryContext)
  return el ? createPortal(children, el) : null
}

/**
 * SheetSubmit is the sheet's text submit in its header (R8): a filled button with its words on a wide sheet; on a narrow
 * one (a phone) a ✓ icon button with a 44 px target whose words are its label, as the app's form sheet, so the title
 * has the width and is never cut.
 */
export function SheetSubmit({ form, label, loading, disabled }: { form: string; label: string; loading?: boolean; disabled?: boolean }) {
  const phone = useIsPhone()
  return (
    <SheetPrimary>
      {phone ? (
        <button
          type="submit"
          form={form}
          disabled={disabled || loading}
          aria-label={label}
          title={label}
          className="-me-1.5 grid size-11 place-items-center rounded-full text-accent-text disabled:text-label-3"
        >
          {loading ? <Spinner size="sm" /> : <Check aria-hidden className="size-[22px]" strokeWidth={2.6} />}
        </button>
      ) : (
        // While it runs the button spins in its own size: nothing in the sheet's bar moves.
        <Button type="submit" form={form} variant="filled" size="sm" disabled={disabled || loading} aria-busy={loading || undefined} aria-label={label} className={cn('relative', loading && 'disabled:opacity-100')}>
          <span className={cn(loading && 'invisible')}>{label}</span>
          {loading && (
            <span className="absolute inset-0 grid place-items-center">
              <Spinner size="sm" className="text-current" />
            </span>
          )}
        </Button>
      )}
    </SheetPrimary>
  )
}

export interface ModalSheetProps {
  open: boolean
  onClose: () => void
  title: ReactNode
  children?: ReactNode
  /** false while something must finish first: no Cancel, no scrim tap, no Escape */
  dismissible?: boolean
}

export function ModalSheet(props: ModalSheetProps) {
  return <AnimatePresence>{props.open && <ModalSheetDialog {...props} />}</AnimatePresence>
}

/** useKeyboardInset follows the on-screen keyboard on phones, so the sheet stays above it. */
function useKeyboardInset(): number {
  const [inset, setInset] = useState(0)
  useEffect(() => {
    const vv = window.visualViewport
    if (!vv) return
    const update = () => setInset(Math.max(0, window.innerHeight - vv.height - vv.offsetTop))
    vv.addEventListener('resize', update)
    vv.addEventListener('scroll', update)
    return () => {
      vv.removeEventListener('resize', update)
      vv.removeEventListener('scroll', update)
    }
  }, [])
  return inset
}

function ModalSheetDialog({ onClose, title, children, dismissible = true }: ModalSheetProps) {
  const { t } = useTranslation()
  const phone = useIsPhone()
  const ref = useRef<HTMLDialogElement>(null)
  const panelRef = useRef<HTMLDivElement>(null)
  const titleId = useId()
  const keyboard = useKeyboardInset()
  const [primaryEl, setPrimaryEl] = useState<HTMLDivElement | null>(null)

  // Open as a modal, move focus in (to the field marked data-autofocus, else the panel), give it back on unmount.
  useLayoutEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    const before = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const show = () => {
      if (!dialog.isConnected) return
      if (!dialog.open) {
        try {
          dialog.showModal()
        } catch {
          dialog.setAttribute('open', '')
        }
      }
      const root = panelRef.current
      const target = root?.querySelector<HTMLElement>('[data-autofocus]') ?? root
      target?.focus({ preventScroll: true })
    }
    const parent = dialog.parentElement?.closest('dialog')
    if (parent && !parent.open) queueMicrotask(show)
    else show()
    return () => {
      if (dialog.open) {
        if (typeof dialog.close === 'function') dialog.close()
        else dialog.removeAttribute('open')
      }
      if (before && before.isConnected) before.focus({ preventScroll: true })
    }
  }, [])

  // Focus the first field once the form has loaded (it arrives after the sheet opened).
  const autofocused = useRef(false)
  useEffect(() => {
    const root = panelRef.current
    if (!root) return
    const seek = () => {
      if (autofocused.current) return
      const el = root.querySelector<HTMLElement>('[data-autofocus]')
      if (el) {
        autofocused.current = true
        el.focus({ preventScroll: true })
      }
    }
    seek()
    const obs = new MutationObserver(seek)
    obs.observe(root, { childList: true, subtree: true })
    return () => obs.disconnect()
  }, [])

  const close = () => {
    if (dismissible) onClose()
  }

  const body = (
    <SurfaceContext.Provider value="sheet">
      <PrimaryContext.Provider value={primaryEl}>
        <div className="grid shrink-0 grid-cols-[1fr_auto_1fr] items-center gap-2 px-4 pt-3 pb-2">
          <div className="flex justify-start">
            <button
              type="button"
              onClick={close}
              disabled={!dismissible}
              className="-ms-2 h-11 rounded-md px-2 text-accent-text type-body hover:opacity-75 disabled:opacity-40"
            >
              {t('common.cancel')}
            </button>
          </div>
          {/* The title is never cut (R8): it wraps to as many lines as it needs, without hyphens. */}
          <h2 id={titleId} className="text-center text-balance type-headline [hyphens:manual] [overflow-wrap:anywhere]">
            {title}
          </h2>
          <div ref={setPrimaryEl} className="flex min-h-11 items-center justify-end" />
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pt-2 pb-[max(16px,env(safe-area-inset-bottom))]">{children}</div>
      </PrimaryContext.Provider>
    </SurfaceContext.Provider>
  )

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault()
        close()
      }}
      className="fixed inset-0 z-50"
    >
      <motion.div aria-hidden className="fixed inset-0 bg-scrim" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} transition={fade.fast} onClick={close} />
      {phone ? (
        <motion.div
          ref={panelRef}
          tabIndex={-1}
          className={cn('fixed inset-x-0 top-[max(12px,env(safe-area-inset-top))] flex flex-col rounded-t-xl bg-sheet shadow-[var(--shadow-sheet)] outline-none')}
          style={{ bottom: keyboard }}
          initial={{ y: '100%' }}
          animate={{ y: 0 }}
          exit={{ y: '100%' }}
          transition={spring.sheet}
        >
          {body}
        </motion.div>
      ) : (
        <div className="pointer-events-none fixed inset-0 flex items-center justify-center p-6">
          <motion.div
            ref={panelRef}
            tabIndex={-1}
            className="pointer-events-auto flex max-h-[85dvh] w-full max-w-[480px] flex-col overflow-hidden rounded-xl bg-sheet shadow-[var(--shadow-sheet)] outline-none"
            initial={{ opacity: 0, scale: 0.96 }}
            animate={{ opacity: 1, scale: 1 }}
            exit={{ opacity: 0, scale: 0.96 }}
            transition={spring.sheet}
          >
            {body}
          </motion.div>
        </div>
      )}
    </dialog>
  )
}

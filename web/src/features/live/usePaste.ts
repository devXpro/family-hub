import { useCallback } from 'react'
import { pasteCut, type LiveNotice, type LiveOutgoing } from '@/lib/live'

/**
 * usePaste is «Вставить» on the web (LIVE-SPEC): on the tap it reads the clipboard (navigator.clipboard.readText, which
 * a browser allows only inside a tap) and sends it as one `paste`, inserted at once by the module. A clipboard too long
 * for one message goes as its longest start that fits, and the person sees how much of it went (paste_partial); one
 * the browser would not read says so (clipboard). An empty clipboard sends nothing.
 */
export function usePaste(send: (m: LiveOutgoing) => void, notify: (n: LiveNotice) => void): () => void {
  return useCallback(() => {
    const read = typeof navigator !== 'undefined' ? navigator.clipboard?.readText?.bind(navigator.clipboard) : undefined
    if (!read) {
      notify({ code: 'clipboard', n: 0, of: 0 })
      return
    }
    read().then(
      (text) => {
        if (!text) return
        const cut = pasteCut(text)
        send({ t: 'paste', text: cut.text })
        if (cut.n < cut.of) notify({ code: 'paste_partial', n: cut.n, of: cut.of })
      },
      () => notify({ code: 'clipboard', n: 0, of: 0 }),
    )
  }, [send, notify])
}

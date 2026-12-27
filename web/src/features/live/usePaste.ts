import { useCallback } from 'react'
import { pasteMessages, type LiveNotice, type LiveOutgoing } from '@/lib/live'

/**
 * usePaste is «Вставить» on the web (LIVE-SPEC): on the tap it reads the clipboard (navigator.clipboard.readText, which
 * a browser allows only inside a tap) and sends it as `paste` messages, a long one in parts, in order; the module
 * inserts each at once and says how it went (its `notice`). Only a clipboard past the 20 000 characters a module takes
 * is told here, as the module never sees the rest; one the browser would not read says so (clipboard). An empty
 * clipboard sends nothing.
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
        const { messages, of, cut } = pasteMessages(text)
        for (const m of messages) send(m)
        if (cut) notify({ code: 'paste_partial', n: messages.reduce((k, m) => k + Array.from(m.text).length, 0), of })
      },
      () => notify({ code: 'clipboard', n: 0, of: 0 }),
    )
  }, [send, notify])
}

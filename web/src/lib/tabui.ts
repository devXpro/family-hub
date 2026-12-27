// Small helpers of the tab renderer's elements (features/tabs/parts.tsx): the phone layout, copying with the hub's
// toast, and a QR code's path.

import { copyText, toast, useMediaQuery } from '@devxpro/mcp-gatekeeper-ui'
import QRCode from 'qrcode'

/**
 * usePhoneLayout is true where a module's `phone` variants apply on the web: a viewport narrower than 600 CSS px,
 * followed on resize (BUILD-PLAN decision 1). No module learns it.
 */
export function usePhoneLayout(): boolean {
  return useMediaQuery('(max-width: 599.98px)')
}

/** copyWithToast copies a text and shows the hub's «Copied» (R11); a refused clipboard says nothing. */
export async function copyWithToast(text: string, copied: string): Promise<void> {
  if (await copyText(text)) toast(copied)
}

/** qrPath is a QR code (error correction M) as one SVG path in module units, with a quiet zone of 4 modules. */
export function qrPath(text: string): { d: string; size: number } {
  const qr = QRCode.create(text, { errorCorrectionLevel: 'M' })
  const n = qr.modules.size
  let d = ''
  for (let y = 0; y < n; y++) {
    for (let x = 0; x < n; x++) if (qr.modules.get(y, x)) d += `M${x + 4} ${y + 4}h1v1h-1z`
  }
  return { d, size: n + 8 }
}

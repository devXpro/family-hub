import { useState, useSyncExternalStore } from 'react'

/** The person's own choice on this device, `on` or `off`; with none the dark screen follows the app's theme. */
const KEY = 'fh.live.dark'

/** appDark says whether the app is dark now: the theme public/theme.js and the UI package set on <html>. */
const appDark = () => document.documentElement.getAttribute('data-theme') === 'dark'

/** onTheme calls back when the app's theme changes (the system's appearance, followed while the viewer is open). */
function onTheme(callback: () => void) {
  const observer = new MutationObserver(callback)
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
  return () => observer.disconnect()
}

function stored(): boolean | undefined {
  try {
    const v = localStorage.getItem(KEY)
    return v === 'on' ? true : v === 'off' ? false : undefined
  } catch {
    return undefined
  }
}

/**
 * useDarkScreen is the viewer's «Тёмный экран», a setting of this device: until the person taps the switch it follows
 * the app's theme (a dark app, a dark screen); a tap is stored and wins from then on. It changes only how the picture
 * shows here: the page in the module's browser stays as the site sends it.
 */
export function useDarkScreen(): [on: boolean, toggle: () => void] {
  const dark = useSyncExternalStore(onTheme, appDark)
  const [choice, setChoice] = useState(stored)
  const on = choice ?? dark
  const toggle = () => {
    try {
      localStorage.setItem(KEY, on ? 'off' : 'on')
    } catch {
      // storage blocked: the choice lasts while this page is open
    }
    setChoice(!on)
  }
  return [on, toggle]
}

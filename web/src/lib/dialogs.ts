// Sheets that follow one another (a confirmation, then the step-up sheet): the next one opens only once the one before
// has finished closing, so the two never cross-fade on top of each other.

/**
 * dialogsClosed resolves once no <dialog> is open any more (a sheet or a confirmation finished its exit animation and
 * unmounted), or after `timeout` ms whatever happens.
 */
export function dialogsClosed(timeout = 1000): Promise<void> {
  return new Promise((resolve) => {
    const start = performance.now()
    const tick = () => {
      if (!document.querySelector('dialog[open]') || performance.now() - start > timeout) resolve()
      else requestAnimationFrame(tick)
    }
    tick()
  })
}

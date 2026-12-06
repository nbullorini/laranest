import type { MessageApi } from 'naive-ui'
import { api, ApiError } from './api'

/**
 * Installs the latest Laranest: the daemon downloads it and restarts, so
 * wait for it to come back and reload the panel (it may be a new UI).
 * The new daemon is recognized by its version: a restart faster than the
 * polling may never be seen going down.
 */
export async function applyUpdate(message: MessageApi) {
  const info = message.loading('Downloading the new Laranest…', { duration: 0 })
  try {
    const before = (await api.health().catch(() => null))?.version
    // The daemon may restart before its answer arrives: a dropped connection
    // (not an error it reported) means it is already on its way.
    await api.updateLaranest().catch((e) => {
      if (e instanceof ApiError) throw e
    })
    info.content = 'Restarting Laranest…'
    const deadline = Date.now() + 120_000
    let wentDown = false
    while (Date.now() < deadline) {
      await new Promise((r) => setTimeout(r, 500))
      try {
        const { version } = await api.health()
        if (wentDown || (before && version !== before)) break
      } catch {
        wentDown = true
      }
    }
    location.reload()
  } catch (e) {
    message.error((e as Error).message)
  } finally {
    info.destroy()
  }
}

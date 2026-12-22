// Some computers reach the internet only through a proxy. Browsers and npm use
// it on their own. Node's fetch has to be told, or nobody there can reach the team.

import { execFileSync } from 'node:child_process'
import * as http from 'node:http'
import { platform } from 'node:os'

export interface Proxy { url: string; except: string[] }

/** What `scutil --proxy` prints: the proxy in macOS System Settings. */
export const parseScutil = (text: string): Proxy | null => {
  const get = (key: string): string | undefined => new RegExp(`^ *${key} : (.+)$`, 'm').exec(text)?.[1]?.trim()
  const [host, port] = [get('HTTPSProxy'), get('HTTPSPort')]
  if (get('HTTPSEnable') !== '1' || !host || !port) return null
  const list = /ExceptionsList : <array> \{([^}]*)\}/.exec(text)?.[1] ?? ''
  // Address ranges are left out: a team address is a name.
  return { url: `http://${host}:${port}`, except: [...list.matchAll(/^ *\d+ : (.+)$/gm)].map((m) => (m[1] as string).trim()).filter((x) => !x.includes('/')) }
}

/** The variables npm and curl read come first, then the system's own setting: apps opened from the desktop see no variables. */
export const findProxy = (env: NodeJS.ProcessEnv = process.env): Proxy | null => {
  const set = env.https_proxy || env.HTTPS_PROXY
  if (set) {
    const url = set.includes('://') ? set : `http://${set}`
    return /^https?:/.test(url) ? { url, except: (env.no_proxy ?? env.NO_PROXY ?? '').split(',').map((x) => x.trim()).filter(Boolean) } : null
  }
  if (platform() !== 'darwin') return null
  try {
    return parseScutil(execFileSync('/usr/sbin/scutil', ['--proxy'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'], timeout: 3_000 }))
  } catch {
    return null
  }
}

// Since Node 24.14. Older ones connect directly, as before.
const setGlobal = (http as { setGlobalProxyFromEnv?: (env: Record<string, string>) => () => void }).setGlobalProxyFromEnv
let checked = 0
let now: Proxy | null = null
let undo: (() => void) | undefined

/** Call before a request. People turn proxies on and off while their AI tools stay open, so it looks again every 10 seconds. */
export const useProxy = (url: string): void => {
  // Plain http is only ever this computer, or the hub talking to the mail server beside it.
  if (!url.startsWith('https:') || Date.now() - checked < 10_000) return
  checked = Date.now()
  const next = findProxy()
  if (JSON.stringify(next) === JSON.stringify(now)) return
  now = next
  undo?.()
  undo = next ? setGlobal?.({ https_proxy: next.url, no_proxy: ['localhost', '127.0.0.1', '::1', ...next.except].join(',') }) : undefined
}

/** Added to "cannot reach" messages when the reason is probably this. */
export const proxyHint = (): string => (now && !setGlobal ? ' This computer goes online through a proxy, and Baton needs Node 24.14 or later to use it.' : '')

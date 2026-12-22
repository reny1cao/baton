// A small JMAP client (RFC 8620/8621): only the calls Baton makes.

import { proxyHint, useProxy } from './proxy.ts'

const USING = ['urn:ietf:params:jmap:core', 'urn:ietf:params:jmap:mail', 'urn:ietf:params:jmap:submission']

export type Call = [method: string, args: Record<string, unknown>, id: string]
export interface Session { accountId: string; username: string; apiUrl: string; uploadUrl: string; downloadUrl: string; eventSourceUrl: string }

export class JmapError extends Error {
  type: string
  constructor(type: string, message: string) {
    super(message)
    this.type = type
  }
}

export const basic = (user: string, password: string): string => `Basic ${Buffer.from(`${user}:${password}`).toString('base64')}`

export class Jmap {
  #base: string
  #auth: string
  #using: string[]
  #session?: Promise<Session>

  constructor(base: string, auth: string, using = USING) {
    this.#base = base.replace(/\/+$/, '')
    this.#auth = auth
    this.#using = using
  }

  // The server advertises its own public address. Keep the path and stay on the
  // address this person connected to, so credentials never follow a redirect.
  #local(url: string): string {
    return this.#base + url.replace(/^(?:https?|wss?):\/\/[^/]+/, '').replace(/^(?!\/)/, '/')
  }

  async #fetch(url: string, init: RequestInit = {}): Promise<Response> {
    let res: Response
    useProxy(url)
    try {
      res = await fetch(url, {
        signal: AbortSignal.timeout(30_000), ...init, redirect: 'error',
        headers: { ...(init.headers as Record<string, string> | undefined), authorization: this.#auth },
      })
    } catch (e) {
      const cause = (e as { cause?: { code?: string } }).cause?.code
      throw new JmapError('unreachable', `Cannot reach the team server at ${this.#base}${cause ? ` (${cause})` : ''}.${proxyHint()}`)
    }
    if (res.status === 401 || res.status === 403) {
      throw new JmapError('auth', 'The team server rejected this device. Its access may have been revoked: ask an admin for a new invite.')
    }
    if (!res.ok) throw new JmapError(`http-${res.status}`, `The team server answered ${res.status}: ${(await res.text()).slice(0, 300)}`)
    return res
  }

  session(): Promise<Session> {
    this.#session ??= (async () => {
      const s = (await (await this.#fetch(`${this.#base}/jmap/session`)).json()) as {
        username: string; apiUrl: string; uploadUrl: string; downloadUrl: string; eventSourceUrl: string
        accounts: Record<string, unknown>; primaryAccounts?: Record<string, string>
      }
      const accountId = s.primaryAccounts?.[this.#using[1] ?? ''] ?? Object.keys(s.accounts)[0]
      if (!accountId) throw new JmapError('no-account', 'This login has no mailbox.')
      return {
        accountId, username: s.username, apiUrl: this.#local(s.apiUrl), uploadUrl: this.#local(s.uploadUrl),
        downloadUrl: this.#local(s.downloadUrl), eventSourceUrl: this.#local(s.eventSourceUrl),
      }
    })().catch((e: unknown) => {
      this.#session = undefined
      throw e
    })
    return this.#session
  }

  /** Runs calls in one request. Throws on a method-level error. */
  async call(calls: Call[]): Promise<Record<string, any>[]> {
    const s = await this.session()
    const res = await this.#fetch(s.apiUrl, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ using: this.#using, methodCalls: calls.map(([m, a, id]) => [m, { accountId: s.accountId, ...a }, id]) }),
    })
    const { methodResponses } = (await res.json()) as { methodResponses: [string, Record<string, any>, string][] }
    return methodResponses.map(([name, payload]) => {
      if (name === 'error') throw new JmapError(String(payload.type), String(payload.description ?? payload.type))
      return payload
    })
  }

  async upload(data: Uint8Array, type: string): Promise<string> {
    const s = await this.session()
    const res = await this.#fetch(s.uploadUrl.replace('{accountId}', s.accountId), {
      method: 'POST', headers: { 'content-type': type }, body: data as BodyInit, signal: AbortSignal.timeout(300_000),
    })
    return ((await res.json()) as { blobId: string }).blobId
  }

  async download(blobId: string, name: string, type: string): Promise<Buffer> {
    const s = await this.session()
    const url = s.downloadUrl
      .replace('{accountId}', encodeURIComponent(s.accountId)).replace('{blobId}', encodeURIComponent(blobId))
      .replace('{name}', encodeURIComponent(name)).replace('{type}', encodeURIComponent(type))
    return Buffer.from(await (await this.#fetch(url, { signal: AbortSignal.timeout(300_000) })).arrayBuffer())
  }

  /** Resolves true when mail changes, false after `ms`. Falls back to a pause if push is unavailable. */
  async waitForChange(ms: number, stop?: AbortSignal): Promise<boolean> {
    const started = Date.now()
    const signal = AbortSignal.any([AbortSignal.timeout(ms), ...(stop ? [stop] : [])])
    try {
      const s = await this.session()
      const url = s.eventSourceUrl.replace('{types}', 'Email').replace('{closeafter}', 'state').replace('{ping}', '30')
      const res = await fetch(url, { headers: { authorization: this.#auth, accept: 'text/event-stream' }, signal, redirect: 'error' })
      if (res.ok && res.body) {
        let buf = ''
        for await (const chunk of res.body as unknown as AsyncIterable<Uint8Array>) {
          buf += Buffer.from(chunk).toString('utf8')
          if (/^event: ?state/m.test(buf)) return true
          buf = buf.slice(-200)
        }
      }
    } catch {
      if (signal.aborted) return false
    }
    // No push, or the stream dropped: wait a little so a caller's loop cannot spin.
    await new Promise((r) => setTimeout(r, Math.max(0, Math.min(3_000, ms - (Date.now() - started)))))
    return true
  }
}

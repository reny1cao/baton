// The directory: who is on the team and what they know.

import { join } from 'node:path'

import { type Config, home, readJson, writePrivate } from './config.ts'
import type { Member } from './hub.ts'
import { basic } from './jmap.ts'
import { proxyHint, useProxy } from './proxy.ts'

export interface Team { team: string; domain: string; members: Member[]; program?: string }
export class NoSuchPerson extends Error {}

export class HubClient {
  #url: string
  #auth: string
  constructor(c: Pick<Config, 'url' | 'address'>, password: string) {
    this.#url = c.url
    this.#auth = basic(c.address, password)
  }

  async call<T>(method: string, path: string, body?: unknown): Promise<T> {
    return hubCall<T>(this.#url, method, path, body, this.#auth)
  }

  /** The team, from the hub or, when it cannot be reached, as last seen. */
  async team(): Promise<Team> {
    const cache = join(home(), 'team.json')
    const saved = readJson<{ at: number; team: Team } | null>(cache, null)
    if (saved && Date.now() - saved.at < 5_000) return saved.team
    try {
      const team = await this.call<Team>('GET', '/api/team')
      writePrivate(cache, JSON.stringify({ at: Date.now(), team }))
      return team
    } catch (e) {
      if (saved && !(e instanceof HubError)) return saved.team
      throw e
    }
  }
}

export class HubError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

export const hubCall = async <T>(url: string, method: string, path: string, body?: unknown, auth?: string): Promise<T> => {
  let res: Response
  useProxy(url)
  try {
    res = await fetch(url + path, {
      method, redirect: 'error', signal: AbortSignal.timeout(30_000),
      headers: { ...(auth ? { authorization: auth } : {}), ...(body === undefined ? {} : { 'content-type': 'application/json' }) },
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    })
  } catch {
    throw new Error(`Cannot reach the team server at ${url}.${proxyHint()}`)
  }
  const data = (await res.json().catch(() => ({ error: `The team server answered ${res.status}.` }))) as T & { error?: string }
  if (!res.ok) throw new HubError(res.status, data.error ?? `The team server answered ${res.status}.`)
  return data
}

export const describe = (m: Member): string => `${m.name} (${m.user})${m.role ? `, ${m.role}` : ''}${m.knows.length ? `. Knows: ${m.knows.join(', ')}` : ''}`

/** Finds one person by username, address, full name or first name. Never guesses between two. */
export const findPerson = (team: Team, who: string): Member => {
  const q = who.trim().toLowerCase().replace(/^@/, '')
  const tests: ((m: Member) => boolean)[] = [
    (m) => m.user === q || `${m.user}@${team.domain}` === q,
    (m) => m.name.toLowerCase() === q,
    (m) => m.name.toLowerCase().split(/\s+/).includes(q),
    (m) => q.length > 2 && (m.name.toLowerCase().startsWith(q) || m.user.startsWith(q)),
  ]
  for (const t of tests) {
    const hits = team.members.filter(t)
    if (hits.length === 1) return hits[0] as Member
    if (hits.length > 1) throw new NoSuchPerson(`"${who}" could be ${hits.map(describe).join(' or ')}. Ask which one.`)
  }
  throw new NoSuchPerson(`Nobody called "${who}" is on the team. The team:\n${team.members.map((m) => `- ${describe(m)}`).join('\n')}`)
}

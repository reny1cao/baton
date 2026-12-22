// The hub: the one address a team shares. It trades invites for mailboxes,
// serves the directory and this program, and passes mail requests through to
// Stalwart, which is never exposed itself.

import { createHash, randomBytes, timingSafeEqual } from 'node:crypto'
import { chmodSync, existsSync, readFileSync, renameSync, writeFileSync } from 'node:fs'
import { createServer, request, type IncomingMessage, type Server, type ServerResponse } from 'node:http'
import { isIP } from 'node:net'

import { z } from 'zod'

import { Stalwart } from './stalwart.ts'

const USERNAME = /^[a-z][a-z0-9._-]{0,30}$/
const RESERVED = new Set(['admin', 'postmaster', 'abuse', 'root', 'team', 'everyone', 'all', 'hostmaster', 'mailer-daemon'])
export const usernameProblem = (u: string): string | null =>
  !USERNAME.test(u) ? 'Usernames are lowercase letters, digits, dot, dash or underscore, starting with a letter.' : RESERVED.has(u) ? `"${u}" is reserved.` : null

export interface Member { user: string; name: string; role?: string; knows: string[]; admin: boolean; joinedAt: string }
interface Invite { hash: string; user: string; name: string; role?: string; knows: string[]; admin: boolean; expiresAt: string }
interface State { team: string; members: Member[]; invites: Invite[] }

const words = z.array(z.string().trim().min(1).max(80)).max(40)
const profile = { name: z.string().trim().min(1).max(100), role: z.string().trim().max(200), knows: words }
const inviteBody = z.object({ user: z.string(), name: profile.name.optional(), role: profile.role.optional(), knows: words.optional(), admin: z.boolean().optional(), hours: z.number().min(1).max(720).optional() })
const joinBody = z.object({ token: z.string().min(20).max(200), device: z.string().trim().min(1).max(60) })
const meBody = z.object(profile).partial()

export interface HubOptions {
  stalwartUrl: string; adminUser: string; adminPassword: string
  domain: string; publicUrl: string; team: string
  statePath: string; tarballPath: string
  /** Set when a proxy such as Caddy sits in front and adds X-Forwarded-For. */
  trustProxy: boolean
}

const sha = (s: string): string => createHash('sha256').update(s).digest('hex')
class HttpError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

export class Hub {
  #o: HubOptions
  #state: State
  #mail: Stalwart
  #logins = new Map<string, { user: string; until: number }>()
  // Mail requests in progress, by user, so signing someone out also ends their open push connections.
  #open = new Map<ServerResponse, string>()
  // Joins run one at a time, so one invite can never create two devices.
  #queue: Promise<unknown> = Promise.resolve()

  constructor(o: HubOptions) {
    this.#o = o
    this.#mail = new Stalwart(o.stalwartUrl, o.adminUser, o.adminPassword)
    this.#state = existsSync(o.statePath) ? (JSON.parse(readFileSync(o.statePath, 'utf8')) as State) : { team: o.team, members: [], invites: [] }
  }

  #save(): void {
    const tmp = `${this.#o.statePath}.tmp`
    writeFileSync(tmp, JSON.stringify(this.#state, null, 2), { mode: 0o600 })
    chmodSync(tmp, 0o600)
    renameSync(tmp, this.#o.statePath)
  }

  /** Returns the join link. The token is stored only as a hash and shown once. */
  invite(p: z.infer<typeof inviteBody>): string {
    const user = p.user.toLowerCase()
    const problem = usernameProblem(user)
    if (problem) throw new HttpError(400, problem)
    const known = this.#state.members.find((m) => m.user === user)
    const token = randomBytes(32).toString('base64url')
    this.#state.invites = this.#state.invites.filter((i) => i.user !== user && Date.parse(i.expiresAt) > Date.now())
    this.#state.invites.push({
      hash: sha(token), user, name: p.name ?? known?.name ?? user.replace(/^./, (c) => c.toUpperCase()), knows: p.knows ?? known?.knows ?? [],
      ...(p.role ?? known?.role ? { role: p.role ?? known?.role } : {}), admin: p.admin ?? known?.admin ?? false,
      expiresAt: new Date(Date.now() + (p.hours ?? 48) * 3_600_000).toISOString(),
    })
    this.#save()
    // After the #, so the token never reaches a server log or a proxy.
    return `${this.#o.publicUrl}/join#${token}`
  }

  /**
   * The program's download name, with a fingerprint of the file in it: npx keeps
   * what it once fetched from an address, so a new version needs a new one.
   */
  get #program(): string {
    return `baton-${createHash('sha256').update(readFileSync(this.#o.tarballPath)).digest('hex').slice(0, 10)}.tgz`
  }
  /** The one line a person pastes to join. */
  joinCommand(link: string): string {
    return `npx -y ${this.#o.publicUrl}/${this.#program} join '${link}'`
  }

  get isEmpty(): boolean {
    return this.#state.members.length === 0
  }

  async #join(raw: unknown): Promise<object> {
    const { token, device } = joinBody.parse(raw)
    const hash = Buffer.from(sha(token))
    const invite = this.#state.invites.find((i) => timingSafeEqual(Buffer.from(i.hash), hash))
    if (!invite || Date.parse(invite.expiresAt) < Date.now()) throw new HttpError(403, 'This invite was already used or has expired. Ask for a new one.')
    const { domain } = this.#o
    const password = await this.#mail.addDevice({ user: invite.user, name: invite.name, domain, device })
    this.#state.invites = this.#state.invites.filter((i) => i !== invite)
    const { hash: _h, expiresAt: _e, ...who } = invite
    const old = this.#state.members.find((m) => m.user === invite.user)
    if (old) Object.assign(old, who)
    else this.#state.members.push({ ...who, joinedAt: new Date().toISOString() })
    this.#save()
    return { user: invite.user, address: `${invite.user}@${domain}`, password, url: this.#o.publicUrl, team: this.#state.team }
  }

  #clientIp(req: IncomingMessage): string {
    const peer = (req.socket.remoteAddress ?? '').replace(/^::ffff:/, '')
    if (!this.#o.trustProxy) return peer
    const last = (String(req.headers['x-forwarded-for'] ?? '').split(',').at(-1)?.trim() ?? '').replace(/^::ffff:/i, '')
    // Someone on the proxy's own machine shows up as 127.0.0.1, and the mail server refuses that here.
    return isIP(last) && !/^127\.|^::1$/.test(last) ? last : peer
  }

  /** Who is asking, checked with the mail server: the hub keeps no passwords. */
  async #member(req: IncomingMessage): Promise<Member> {
    const auth = req.headers.authorization ?? ''
    const key = sha(auth)
    let login = this.#logins.get(key)
    if (!login || login.until < Date.now()) {
      this.#logins.delete(key)
      const res = await fetch(`${this.#o.stalwartUrl}/jmap/session`, { headers: { authorization: auth, 'x-forwarded-for': this.#clientIp(req) }, signal: AbortSignal.timeout(10_000) })
      if (!res.ok) throw new HttpError(res.status === 429 ? 429 : 401, 'Not signed in.')
      const { username } = (await res.json()) as { username: string }
      const [user = '', domain = this.#o.domain] = username.toLowerCase().split('@')
      if (domain !== this.#o.domain) throw new HttpError(401, 'Not signed in.')
      login = { user, until: Date.now() + 30_000 }
      if (this.#logins.size > 1_000) this.#logins.clear()
      this.#logins.set(key, login)
    }
    const m = this.#state.members.find((x) => x.user === login.user)
    if (!m) throw new HttpError(403, 'You are not on this team.')
    return m
  }

  async #api(req: IncomingMessage, path: string): Promise<object> {
    const route = `${req.method} ${path}`
    if (route === 'POST /api/join') {
      const body = await readJson(req)
      const run = this.#queue.then(() => this.#join(body))
      this.#queue = run.catch(() => {})
      return run
    }
    const me = await this.#member(req)
    if (route === 'GET /api/team') return { team: this.#state.team, domain: this.#o.domain, members: this.#state.members, program: this.#program }
    if (route === 'PATCH /api/me') {
      Object.assign(me, meBody.parse(await readJson(req)))
      this.#save()
      return me
    }
    if (route === 'POST /api/invites') {
      const p = inviteBody.parse(await readJson(req))
      // Anyone may add a device of their own. Adding people takes an admin.
      if (!me.admin && (p.user !== me.user || p.admin)) throw new HttpError(403, 'Only a team admin can invite people.')
      const link = this.invite(p)
      return { link, command: this.joinCommand(link), user: p.user, hours: p.hours ?? 48 }
    }
    const [, , , user = '', , id] = path.split('/')
    if (path.startsWith('/api/members/') && user) {
      if (!me.admin && user !== me.user) throw new HttpError(403, 'Only a team admin can manage other people.')
      if (req.method === 'GET' && path.endsWith('/devices')) return { devices: await this.#mail.devices(user, this.#o.domain) }
      if (req.method === 'DELETE') {
        const ids = id ? [id] : (await this.#mail.devices(user, this.#o.domain)).map((d) => d.id)
        for (const d of ids) await this.#mail.revokeDevice(user, this.#o.domain, d)
        this.#logins.clear()
        for (const [res, who] of this.#open) if (who === user) res.destroy()
        if (!id) {
          // The mailbox stays, so the team keeps the history and an admin can restore access.
          this.#state.members = this.#state.members.filter((m) => m.user !== user)
          this.#state.invites = this.#state.invites.filter((i) => i.user !== user)
          this.#save()
        }
        return { revoked: ids.length }
      }
    }
    throw new HttpError(404, 'Not found.')
  }

  /** Passes a mail request through, streaming both ways. */
  #proxy(req: IncomingMessage, res: ServerResponse): void {
    // The server's admin interface is the same endpoint with an admin login. Keep it inside.
    const login = Buffer.from((req.headers.authorization ?? '').replace(/^Basic /i, ''), 'base64').toString().split(':')[0]?.toLowerCase() ?? ''
    if (!/^basic /i.test(req.headers.authorization ?? '') || login === this.#o.adminUser.toLowerCase() || login.split('@')[0] === 'admin') {
      res.writeHead(401, { 'content-type': 'application/json' }).end('{"error":"Not signed in."}')
      return
    }
    const target = new URL(this.#o.stalwartUrl)
    const headers: Record<string, string | string[] | undefined> = { ...req.headers, host: target.host, 'x-forwarded-for': this.#clientIp(req) }
    delete headers.forwarded
    const up = request({ host: target.hostname, port: target.port || 80, method: req.method, path: req.url, headers }, (r) => {
      res.writeHead(r.statusCode ?? 502, r.headers)
      r.pipe(res)
    })
    up.on('error', () => (res.headersSent ? res.destroy() : res.writeHead(502, { 'content-type': 'application/json' }).end('{"error":"The mail server is not running."}')))
    this.#open.set(res, login.split('@')[0] ?? '')
    res.on('close', () => {
      this.#open.delete(res)
      up.destroy()
    })
    req.pipe(up)
  }

  async #handle(req: IncomingMessage, res: ServerResponse): Promise<void> {
    const path = (req.url ?? '/').split('?')[0] ?? '/'
    // Refuse anything that could resolve to another path further in.
    if (/%2e|%2f|%5c|\.\.|\/\/|\\/i.test(path)) throw new HttpError(400, 'Bad path.')
    if (path === '/jmap' || path.startsWith('/jmap/') || path === '/.well-known/jmap') return this.#proxy(req, res)
    if (path.startsWith('/api/')) {
      const body = JSON.stringify(await this.#api(req, path))
      res.writeHead(200, { 'content-type': 'application/json', 'cache-control': 'no-store' }).end(body)
      return
    }
    if (req.method !== 'GET' && req.method !== 'HEAD') throw new HttpError(405, 'Not allowed.')
    if (path === '/healthz') {
      const ok = await fetch(`${this.#o.stalwartUrl}/healthz/live`, { signal: AbortSignal.timeout(5_000) }).then((r) => r.ok, () => false)
      res.writeHead(ok ? 200 : 503, { 'content-type': 'text/plain' }).end(ok ? 'ok' : 'mail server down')
      return
    }
    if (/^\/baton(?:-[0-9a-f]{10})?\.tgz$/.test(path)) {
      res.writeHead(200, { 'content-type': 'application/gzip' }).end(readFileSync(this.#o.tarballPath))
      return
    }
    if (path === '/join' || path === '/') {
      const nonce = randomBytes(16).toString('base64')
      res.writeHead(200, {
        'content-type': 'text/html; charset=utf-8', 'referrer-policy': 'no-referrer', 'x-frame-options': 'DENY',
        'content-security-policy': `default-src 'none'; style-src 'nonce-${nonce}'; script-src 'nonce-${nonce}'; base-uri 'none'`,
      }).end(joinPage(this.#state.team, this.#program, nonce))
      return
    }
    throw new HttpError(404, 'Not found.')
  }

  listen(port: number, host: string): Promise<Server> {
    const server = createServer((req, res) => {
      this.#handle(req, res).catch((e: unknown) => {
        const known = e instanceof HttpError || e instanceof z.ZodError
        if (!known) console.error(`${req.method} ${(req.url ?? '').split('?')[0]}: ${e instanceof Error ? e.message : String(e)}`)
        const status = e instanceof HttpError ? e.status : e instanceof z.ZodError ? 400 : 500
        const message = e instanceof z.ZodError ? z.prettifyError(e) : known ? (e as Error).message : 'Something went wrong on the team server.'
        if (!res.headersSent) res.writeHead(status, { 'content-type': 'application/json' }).end(JSON.stringify({ error: message }))
        else res.destroy()
      })
    })
    return new Promise((resolve, reject) => server.once('error', reject).listen(port, host, () => resolve(server)))
  }
}

const readJson = async (req: IncomingMessage): Promise<unknown> => {
  let size = 0
  const chunks: Buffer[] = []
  for await (const c of req) {
    size += (c as Buffer).length
    if (size > 100_000) throw new HttpError(413, 'Too large.')
    chunks.push(c as Buffer)
  }
  try {
    return JSON.parse(Buffer.concat(chunks).toString('utf8'))
  } catch {
    throw new HttpError(400, 'Not JSON.')
  }
}

const esc = (s: string): string => s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`)
// Opened in a browser, an invite link shows the one command to paste.
const joinPage = (team: string, program: string, nonce: string): string => `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Join ${esc(team)}</title>
<style nonce="${nonce}">body{font:16px/1.6 system-ui,sans-serif;max-width:42rem;margin:12vh auto;padding:0 1.25rem;color:#1c1b1a;background:#faf9f7}h1{font-size:1.6rem;line-height:1.25}pre{white-space:pre-wrap;overflow-wrap:anywhere;background:#1c1b1a;color:#faf9f7;padding:1rem;border-radius:8px;font-size:14px}button{font:inherit;padding:.5rem 1rem;border-radius:8px;border:1px solid #1c1b1a;background:none;color:inherit;cursor:pointer}@media(prefers-color-scheme:dark){body{background:#1c1b1a;color:#faf9f7}pre{background:#000}button{border-color:#faf9f7}}</style>
<h1>Join ${esc(team)}</h1><p id="t">Ask a team admin for an invite link.</p><div id="c" hidden><pre id="p"></pre><button id="b">Copy</button><p>It sets up the AI tools already on your computer. The link works once.</p></div>
<script nonce="${nonce}">const h=location.hash.slice(1);if(/^[\\w-]{20,}$/.test(h)){t.textContent='Paste this in a terminal. You need Node 20.11 or later (nodejs.org).';p.textContent=(/Windows/.test(navigator.userAgent)?"npx.cmd":"npx")+" -y "+location.origin+"/${program} join '"+location.origin+"/join#"+h+"'";c.hidden=false;b.onclick=()=>navigator.clipboard.writeText(p.textContent).then(()=>b.textContent='Copied')}</script></html>`

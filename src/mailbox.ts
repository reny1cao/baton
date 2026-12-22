// This person's mailbox: reads it into messages and sends new ones.

import { mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs'
import { dirname } from 'node:path'

import { type Call, Jmap, JmapError } from './jmap.ts'
import { DATA_NAME, DATA_TYPE, type Envelope, type FileRef, type Msg, parseEnvelope, renderEnvelope, subjectOf } from './protocol.ts'

const CACHE_VERSION = 1
const PROPERTIES = ['id', 'receivedAt', 'keywords', 'mailboxIds', 'from', 'subject', 'messageId', 'inReplyTo', 'references', 'headers', 'textBody', 'attachments', 'bodyValues']

interface Part { partId: string | null; blobId: string | null; name: string | null; type: string; size: number; disposition: string | null }
interface Email {
  id: string; receivedAt: string; keywords: Record<string, boolean>; mailboxIds: Record<string, boolean>; subject: string | null
  from: { name: string | null; email: string }[] | null; messageId: string[] | null; inReplyTo: string[] | null; references: string[] | null
  headers: { name: string; value: string }[]; textBody: Part[]; attachments: Part[]; bodyValues: Record<string, { value: string }>
}
interface Folders { drafts: string; sent: string; trash?: string }

/**
 * Who really sent this. A teammate can put any address in `From:`, so only the
 * Return-Path counts: the hub's setup makes the server stamp one on every
 * message, from the login it was submitted with. A second one means the sender
 * added their own, and the message is treated as nobody's. A message in Sent
 * has none and is ours.
 */
export const verifiedSender = (e: Pick<Email, 'headers' | 'mailboxIds'>, folders: Pick<Folders, 'sent'>, me: string): string => {
  const paths = e.headers.filter((h) => h.name.toLowerCase() === 'return-path').map((h) => h.value)
  if (paths.length === 1) return (paths[0] ?? '').trim().replace(/^<|>$/g, '').toLowerCase()
  return paths.length === 0 && e.mailboxIds[folders.sent] ? me.toLowerCase() : ''
}

export const toMsg = (e: Email, ctx: { address: string; domain: string; folders: Pick<Folders, 'sent'> }): Msg => {
  const address = verifiedSender(e, ctx.folders, ctx.address)
  const mine = address === ctx.address.toLowerCase()
  const [local = '', domain] = address.split('@')
  const from = domain === ctx.domain ? (local.split('+')[0] ?? null) : null
  const data = e.attachments.find((p) => p.type === DATA_TYPE)
  const parsed = data?.partId ? parseEnvelope(e.bodyValues[data.partId]?.value ?? '') : null
  // The recorded sender and the claimed one must agree, or it is just mail.
  const env = parsed && parsed.from === from ? parsed : plainMail(e, from ?? address, ctx.domain)
  return {
    eid: e.id, env, from, address, mine, seen: mine || Boolean(e.keywords.$seen), receivedAt: e.receivedAt,
    files: e.attachments.filter((p) => p !== data && p.blobId).map((p) => ({ name: p.name ?? 'file', type: p.type, size: p.size, blobId: p.blobId as string })),
  }
}

/** Someone replied from an ordinary mail app. Keep it in the conversation it answers. */
const plainMail = (e: Email, from: string, domain: string): Envelope => {
  const suffix = `@${domain}`
  const ids = [...(e.inReplyTo ?? []), ...(e.references ?? [])].filter((m) => m.endsWith(suffix)).map((m) => m.slice(0, -suffix.length))
  const re = ids.find((i) => /^[a-z]{1,2}-[a-z0-9]{6,16}$/.test(i))
  const body = e.textBody.map((p) => (p.partId ? (e.bodyValues[p.partId]?.value ?? '') : '')).join('\n').trim()
  const id = `m-${e.id.toLowerCase().replace(/[^a-z0-9]/g, '').slice(-12).padStart(6, '0')}`
  return {
    v: 1, id, kind: re?.startsWith('q-') ? 'answer' : 'note', at: e.receivedAt, from, to: [], thread: re ?? id,
    ...(re ? { re } : {}), packet: { title: (e.subject ?? '(no subject)').slice(0, 200) || '(no subject)' }, body: body.slice(0, 100_000),
  }
}

const readCache = (path: string, address: string): { state: string; msgs: Msg[] } | null => {
  try {
    const c = JSON.parse(readFileSync(path, 'utf8')) as { v: number; address: string; state: string; msgs: Msg[] }
    return c.v === CACHE_VERSION && c.address === address ? c : null
  } catch {
    return null
  }
}
/** The mailbox as this computer last saw it, without asking the server. */
export const cachedMessages = (path: string, address: string): Msg[] => readCache(path, address)?.msgs ?? []

export class Mailbox {
  jmap: Jmap
  address: string
  domain: string
  #cachePath: string
  #msgs = new Map<string, Msg>()
  #state?: string
  #folders?: Folders
  #identity?: string
  #syncing?: Promise<Msg[]>

  constructor(jmap: Jmap, address: string, cachePath: string) {
    this.jmap = jmap
    this.address = address
    this.domain = address.split('@')[1] ?? ''
    this.#cachePath = cachePath
    // Only a speed-up: delete it any time and it is rebuilt from the mailbox.
    const c = readCache(cachePath, address)
    if (c) {
      this.#state = c.state
      for (const m of c.msgs) this.#msgs.set(m.eid, m)
    }
  }

  async #setup(): Promise<Folders> {
    if (this.#folders) return this.#folders
    const [boxes, identities] = await this.jmap.call([['Mailbox/get', { ids: null }, '0'], ['Identity/get', { ids: null }, '1']])
    const role = (r: string): string | undefined => boxes?.list.find((b: { role: string | null }) => b.role === r)?.id
    const [drafts, sent, trash] = [role('drafts'), role('sent'), role('trash')]
    this.#identity = identities?.list.find((i: { email: string }) => i.email.toLowerCase() === this.address.toLowerCase())?.id
    if (!drafts || !sent || !this.#identity) throw new JmapError('mailbox', `The mailbox for ${this.address} has no Drafts or Sent folder, or cannot send.`)
    return (this.#folders = { drafts, sent, ...(trash ? { trash } : {}) })
  }

  sync(): Promise<Msg[]> {
    this.#syncing ??= this.#sync().finally(() => (this.#syncing = undefined))
    return this.#syncing
  }

  async #sync(): Promise<Msg[]> {
    const folders = await this.#setup()
    const before = this.#state
    if (this.#state) {
      try {
        for (let more = true; more; ) {
          const [c] = await this.jmap.call([['Email/changes', { sinceState: this.#state }, '0']])
          for (const id of c?.destroyed as string[]) this.#msgs.delete(id)
          await this.#load([...new Set([...(c?.created as string[]), ...(c?.updated as string[])])], folders)
          this.#state = c?.newState as string
          more = Boolean(c?.hasMoreChanges)
        }
      } catch (e) {
        if (!(e instanceof JmapError) || e.type !== 'cannotCalculateChanges') throw e
        this.#state = undefined
      }
    }
    if (!this.#state) {
      this.#msgs.clear()
      // Taken before listing, so mail arriving meanwhile is picked up next time.
      const [now] = await this.jmap.call([['Email/get', { ids: [] }, '0']])
      for (let position = 0; ; ) {
        const [q] = await this.jmap.call([['Email/query', { sort: [{ property: 'receivedAt', isAscending: true }], position, limit: 200 }, '0']])
        const ids = q?.ids as string[]
        if (!ids.length) break
        await this.#load(ids, folders)
        position += ids.length
      }
      this.#state = now?.state as string
    }
    if (this.#state !== before) this.#save()
    return [...this.#msgs.values()]
  }

  async #load(ids: string[], folders: Folders): Promise<void> {
    for (let i = 0; i < ids.length; i += 100) {
      const [r] = await this.jmap.call([['Email/get', { ids: ids.slice(i, i + 100), properties: PROPERTIES, fetchAllBodyValues: true }, '0']])
      for (const e of r?.list as Email[]) {
        if (e.mailboxIds[folders.drafts] || (folders.trash && e.mailboxIds[folders.trash])) this.#msgs.delete(e.id)
        else this.#msgs.set(e.id, toMsg(e, { address: this.address, domain: this.domain, folders }))
      }
      for (const id of r?.notFound as string[]) this.#msgs.delete(id)
    }
  }

  #save(): void {
    const tmp = `${this.#cachePath}.${process.pid}.tmp`
    mkdirSync(dirname(this.#cachePath), { recursive: true, mode: 0o700 })
    writeFileSync(tmp, JSON.stringify({ v: CACHE_VERSION, address: this.address, state: this.#state, msgs: [...this.#msgs.values()] }), { mode: 0o600 })
    renameSync(tmp, this.#cachePath)
  }

  async send(env: Envelope, files: { name: string; type: string; data: Uint8Array }[] = []): Promise<void> {
    const folders = await this.#setup()
    const parts: Record<string, unknown>[] = [
      { type: 'text/plain', partId: 'text' },
      { type: DATA_TYPE, partId: 'data', name: DATA_NAME, disposition: 'attachment' },
    ]
    for (const f of files) parts.push({ type: f.type, name: f.name, disposition: 'attachment', blobId: await this.jmap.upload(f.data, f.type) })
    const mid = (id: string): string => `${id}@${this.domain}`
    const refs = [...new Set([env.thread, env.re].filter((r): r is string => Boolean(r) && r !== env.id))].map(mid)
    const to = env.to.map((u) => ({ email: `${u}@${this.domain}` }))
    const readable = `${renderEnvelope(env)}\n\n--\nSent with Baton (${env.id})`
    const calls: Call[] = [
      ['Email/set', {
        create: {
          m: {
            mailboxIds: { [folders.drafts]: true }, keywords: { $draft: true, $seen: true },
            from: [{ email: this.address }], to, subject: subjectOf(env), messageId: [mid(env.id)],
            ...(refs.length ? { inReplyTo: [refs.at(-1)], references: refs } : {}),
            bodyStructure: { type: 'multipart/mixed', subParts: parts },
            bodyValues: { text: { value: readable }, data: { value: JSON.stringify(env) } },
          },
        },
      }, '0'],
      ['EmailSubmission/set', {
        create: { s: { identityId: this.#identity, emailId: '#m', envelope: { mailFrom: { email: this.address }, rcptTo: to } } },
        onSuccessUpdateEmail: { '#s': { [`mailboxIds/${folders.drafts}`]: null, [`mailboxIds/${folders.sent}`]: true, 'keywords/$draft': null } },
      }, '1'],
    ]
    const [made, submitted] = await this.jmap.call(calls)
    const problem = made?.notCreated?.m ?? submitted?.notCreated?.s
    if (problem) {
      const left = made?.created?.m?.id
      if (left) await this.jmap.call([['Email/set', { destroy: [left] }, '0']]).catch(() => {})
      throw new JmapError(String(problem.type), `Not sent: ${problem.description ?? problem.type}`)
    }
  }

  async markSeen(msgs: Msg[]): Promise<void> {
    const ids = msgs.filter((m) => !m.seen).map((m) => m.eid)
    if (!ids.length) return
    await this.jmap.call([['Email/set', { update: Object.fromEntries(ids.map((id) => [id, { 'keywords/$seen': true }])) }, '0']])
    for (const id of ids) {
      const m = this.#msgs.get(id)
      if (m) m.seen = true
    }
    this.#save()
  }

  download(f: FileRef): Promise<Buffer> {
    return this.jmap.download(f.blobId, f.name, f.type)
  }
}

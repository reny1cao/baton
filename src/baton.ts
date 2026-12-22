// The team verbs. The MCP tools and the command line both go through here, so
// the same checks apply however a message is written.

import { existsSync, mkdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { basename, extname, join, resolve } from 'node:path'

import { type Board, buildBoard, isOpen, pickReviewer, type Task, threadOf } from './board.ts'
import { type Config, home, loadConfig, loadPassword } from './config.ts'
import { assertNoSecret, isSecretFile, SecretError } from './guard.ts'
import type { Member } from './hub.ts'
import { basic, Jmap } from './jmap.ts'
import { Mailbox } from './mailbox.ts'
import type { Origin } from './origin.ts'
import { type Envelope, type Kind, type Msg, newId, type Packet, projectSlug, renderEnvelope, type TaskSpec } from './protocol.ts'
import { findPerson, HubClient, type Team } from './team.ts'

/** Something the caller can put right. Shown to the agent as is. */
export class UserError extends Error {}

const MAX_FILES = 20
const MAX_BYTES = 20 * 1024 * 1024
const TYPES: Record<string, string> = {
  '.md': 'text/markdown', '.txt': 'text/plain', '.json': 'application/json', '.csv': 'text/csv', '.html': 'text/html', '.pdf': 'application/pdf',
  '.png': 'image/png', '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg', '.svg': 'image/svg+xml', '.patch': 'text/x-patch', '.diff': 'text/x-patch', '.zip': 'application/zip',
}

export type Draft = Omit<Envelope, 'v' | 'id' | 'at' | 'from' | 'origin' | 'thread'> & { id?: string; thread?: string }
export interface SendOptions { origin?: Origin; files?: string[]; cwd?: string }

export class Baton {
  cfg: Config
  mailbox: Mailbox
  hub: HubClient
  #recent = new Map<string, { at: number; env: Envelope }>()

  constructor(cfg: Config = loadConfig(), password = loadPassword(cfg.address)) {
    this.cfg = cfg
    this.hub = new HubClient(cfg, password)
    this.mailbox = new Mailbox(new Jmap(cfg.url, basic(cfg.address, password)), cfg.address, join(home(), 'cache', 'mail.json'))
  }

  get me(): string {
    return this.cfg.user
  }
  team(): Promise<Team> {
    return this.hub.team()
  }
  /** Current team state. Messages from people who have left still count: they are history. */
  async board(): Promise<Board> {
    return buildBoard(await this.mailbox.sync())
  }
  async person(who: string): Promise<Member> {
    return findPerson(await this.team(), who)
  }
  async everyoneElse(): Promise<string[]> {
    const others = (await this.team()).members.map((m) => m.user).filter((u) => u !== this.me)
    // A team of one still keeps its projects: mail them to yourself.
    return others.length ? others : [this.me]
  }

  #check(text: string, where: string): void {
    const allowed = (this.cfg.allow ?? []).reduce((t, re) => t.replace(new RegExp(re, 'g'), ''), text)
    assertNoSecret(allowed, where)
  }

  #files(paths: string[], cwd: string): { name: string; type: string; data: Buffer }[] {
    if (paths.length > MAX_FILES) throw new UserError(`At most ${MAX_FILES} files in one message. Send an archive instead.`)
    let total = 0
    return paths.map((p) => {
      const path = resolve(cwd, p)
      if (!existsSync(path) || !statSync(path).isFile()) throw new UserError(`Not a file: ${path}. Nothing was sent.`)
      if (isSecretFile(path)) throw new SecretError(`Not sent: ${basename(path)} usually holds credentials.`)
      const data = readFileSync(path)
      if ((total += data.length) > MAX_BYTES) throw new UserError('The files are over 20 MB together. Share a link instead. Nothing was sent.')
      if (!data.subarray(0, 8_000).includes(0)) this.#check(data.toString('utf8'), basename(path))
      return { name: basename(path), type: TYPES[extname(path).toLowerCase()] ?? 'application/octet-stream', data }
    })
  }

  /** Every outgoing message passes through here. */
  async send(draft: Draft, o: SendOptions = {}): Promise<Envelope> {
    const id = draft.id ?? newId(draft.kind)
    const env: Envelope = {
      ...draft, v: 1, id, at: new Date().toISOString(), from: this.me, thread: draft.thread ?? id,
      ...(o.origin ? { origin: { ref: o.origin.ref, client: o.origin.client, device: this.cfg.device } } : {}),
    }
    if (!env.to.length) throw new UserError('There is nobody to send this to.')
    this.#check(JSON.stringify({ body: env.body, packet: env.packet, tasks: env.tasks }).replaceAll('\\n', '\n').replaceAll('\\"', '"'), 'the message')
    const files = this.#files(o.files ?? [], o.cwd ?? process.cwd())
    // An agent that retries after a slow reply must not send twice.
    const key = JSON.stringify([env.kind, env.to, env.re, env.project, env.body, env.packet, env.status, env.verdict, env.tasks?.map((t) => ({ ...t, id: '' })), o.files])
    const before = this.#recent.get(key)
    if (before && Date.now() - before.at < 60_000) return before.env
    await this.mailbox.send(env, files)
    this.#recent.set(key, { at: Date.now(), env })
    return env
  }

  async find(id: string, board?: Board): Promise<{ msg: Msg; task?: Task; board: Board }> {
    const b = board ?? (await this.board())
    const task = b.tasks.get(id)
    const msg = b.byId.get(id) ?? task?.history[0]
    if (!msg) throw new UserError(`There is no message or task ${id} in your mailbox. Use inbox or project to see ids.`)
    return { msg, board: b, ...(task ? { task } : {}) }
  }

  async handoff(p: { to: string; packet: Packet; project?: string }, o: SendOptions): Promise<{ env: Envelope; to: Member }> {
    const to = await this.person(p.to)
    if (to.user === this.me) throw new UserError('That is you. To save progress for yourself, use share with type "checkpoint".')
    const env = await this.send({ kind: 'handoff', to: [to.user], packet: p.packet, ...(p.project ? { project: projectSlug(p.project) } : {}) }, o)
    return { env, to }
  }

  async ask(p: { to?: string; question: string; context?: string; about?: string; wants?: 'answer' | 'handoff' }, o: SendOptions): Promise<{ env: Envelope; to: Member }> {
    const about = p.about ? await this.find(p.about) : undefined
    const name = p.to ?? about?.task?.owner ?? about?.msg.from
    if (!name) throw new UserError('Say who to ask.')
    const to = await this.person(name)
    if (to.user === this.me) throw new UserError('That is your own work: you can answer this yourself.')
    const env = await this.send({
      kind: 'question', to: [to.user], body: p.question, wants: p.wants ?? 'answer',
      ...(p.context ? { packet: { context: p.context } } : {}),
      ...(about ? { re: p.about, thread: about.msg.env.thread } : {}), ...(about?.msg.env.project ? { project: about.msg.env.project } : {}),
    }, o)
    return { env, to }
  }

  /** Waits for an answer to one of my questions. */
  async waitForAnswer(id: string, seconds: number): Promise<Msg | undefined> {
    for (const end = Date.now() + seconds * 1000; ; ) {
      const answer = (await this.board()).msgs.find((m) => m.env.kind === 'answer' && m.env.re === id && m.from && !m.mine)
      const left = end - Date.now()
      if (answer || left <= 0) return answer
      await this.mailbox.jmap.waitForChange(Math.min(left, 5_000))
    }
  }

  async reply(p: { id: string; body: string; packet?: Packet }, o: SendOptions): Promise<Envelope> {
    const { msg, task, board } = await this.find(p.id)
    // Replying to my own message means adding to the conversation, so it goes to the others in it.
    const others = [...new Set(threadOf(board, p.id).flatMap((m) => [m.from ?? '', ...m.env.to]))].filter((u) => u && u !== this.me)
    const to = msg.mine || task ? others : [msg.from ?? '']
    if (!to[0]) throw new UserError('This came from outside the team. Answer it from your mail app.')
    return this.send({
      kind: msg.env.kind === 'question' ? 'answer' : 'note', to, re: p.id, thread: msg.env.thread, body: p.body,
      ...(p.packet ? { packet: p.packet } : {}), ...(msg.env.project ? { project: msg.env.project } : {}),
    }, o)
  }

  async share(p: { project: string; type: 'research' | 'design' | 'checkpoint' | 'note'; final?: boolean; packet: Packet }, o: SendOptions): Promise<Envelope> {
    const project = projectSlug(p.project)
    if (!project) throw new UserError('Give the project a name.')
    return this.send({ kind: 'share', to: await this.everyoneElse(), project, share: { type: p.type, ...(p.final ? { final: true } : {}) }, packet: p.packet }, o)
  }

  async assign(p: { project: string; tasks: { title: string; owner: string; reviewer?: string; detail?: string; acceptance?: string; depends_on?: string[] }[] }, o: SendOptions): Promise<Envelope> {
    const team = await this.team()
    const people = team.members.map((m) => m.user)
    const ids = p.tasks.map(() => newId('task'))
    const load = new Map<string, number>()
    // Settle named reviewers first, so automatic picks balance around them.
    const named = p.tasks.map((t) => (t.reviewer ? findPerson(team, t.reviewer).user : undefined))
    for (const r of named) if (r) load.set(r, (load.get(r) ?? 0) + 1)
    const board = await this.board()
    const tasks: TaskSpec[] = p.tasks.map((t, i) => {
      const owner = findPerson(team, t.owner).user
      const reviewer = named[i] ?? pickReviewer(owner, people, load)
      if (reviewer === owner) throw new UserError(`"${t.title}": ${owner} cannot review their own work. Pick someone else, or leave the reviewer out. Nothing was sent.`)
      const depends_on = t.depends_on?.map((d) => {
        // Tasks made in the same call have no id yet, so they are named by title.
        const j = p.tasks.findIndex((x) => x.title === d)
        const id = j >= 0 ? (ids[j] as string) : d
        if (j === i || (j < 0 && !board.tasks.has(d))) throw new UserError(`"${t.title}" depends on "${d}", which is not another task here. Use an exact title or a task id. Nothing was sent.`)
        return id
      })
      return { id: ids[i] as string, title: t.title, owner, ...(reviewer ? { reviewer } : {}), ...(t.detail ? { detail: t.detail } : {}), ...(t.acceptance ? { acceptance: t.acceptance } : {}), ...(depends_on?.length ? { depends_on } : {}) }
    })
    return this.send({ kind: 'assign', to: await this.everyoneElse(), project: projectSlug(p.project), tasks }, o)
  }

  async #aboutTask(id: string): Promise<{ task: Task; base: Pick<Draft, 'to' | 're' | 'thread' | 'project'> }> {
    const { task, msg } = await this.find(id)
    if (!task) throw new UserError(`${id} is not a task.`)
    return { task, base: { to: await this.everyoneElse(), re: id, thread: msg.env.thread, ...(task.project ? { project: task.project } : {}) } }
  }

  async updateTask(p: { id: string; status: NonNullable<Envelope['status']>; summary: string; packet?: Packet }, o: SendOptions): Promise<Task> {
    const { task, base } = await this.#aboutTask(p.id)
    const mayCancel = p.status === 'cancelled' && task.assignedBy === this.me
    if (task.owner !== this.me && !mayCancel) throw new UserError(`${task.title} belongs to ${task.owner}. To take it over, use pick_up.`)
    if (!isOpen(task)) throw new UserError(`${task.title} is already ${task.state}.`)
    const env = await this.send({ kind: 'task_update', ...base, status: p.status, body: p.summary, ...(p.packet ? { packet: p.packet } : {}) }, o)
    return (await this.#after(env)).tasks.get(p.id) ?? task
  }

  async review(p: { id: string; verdict: NonNullable<Envelope['verdict']>; body: string; packet?: Packet }, o: SendOptions): Promise<Task | undefined> {
    const { task, msg } = await this.find(p.id)
    if (task && p.verdict !== 'comment') {
      if (task.reviewer !== this.me) throw new UserError(`${task.title} is reviewed by ${task.reviewer ?? 'nobody'}. Use verdict "comment" to add your view.`)
      if (task.state !== 'in_review') throw new UserError(`${task.title} is not ready for review: it is ${task.state.replaceAll('_', ' ')}.`)
    }
    if (!task && msg.mine && p.verdict !== 'comment') throw new UserError('That is your own work. A teammate has to review it.')
    const env = await this.send({
      kind: 'review', to: await this.everyoneElse(), re: p.id, thread: msg.env.thread, verdict: p.verdict, body: p.body,
      ...(p.packet ? { packet: p.packet } : {}), ...(msg.env.project ? { project: msg.env.project } : {}),
    }, o)
    return (await this.#after(env)).tasks.get(p.id)
  }

  async claim(id: string, plan: string, o: SendOptions): Promise<Task | undefined> {
    const { task, msg } = await this.find(id)
    if (task && !isOpen(task)) throw new UserError(`${task.title} is already ${task.state}.`)
    if (task?.owner === this.me) throw new UserError(`${task.title} is already yours.`)
    const env = await this.send({ kind: 'claim', to: await this.everyoneElse(), re: id, thread: msg.env.thread, body: plan, ...(msg.env.project ? { project: msg.env.project } : {}) }, o)
    return (await this.#after(env)).tasks.get(id)
  }

  /** The board once it includes a message just sent. */
  async #after(env: Envelope): Promise<Board> {
    for (let i = 0; ; i++) {
      const b = await this.board()
      if (b.byId.has(env.id) || i > 10) return b
      await new Promise((r) => setTimeout(r, 100))
    }
  }

  /** Saves a message's files outside the project, never over an existing file. */
  async saveFiles(msg: Msg, dir = join(home(), 'files', msg.env.id)): Promise<string[]> {
    if (!msg.files.length) return []
    mkdirSync(dir, { recursive: true, mode: 0o700 })
    const taken = new Set<string>()
    return Promise.all(msg.files.map(async (f) => {
      // The sender chose the name: keep it inside the folder and off dotfiles.
      const safe = f.name.replace(/[\p{Cc}/\\:]/gu, '_').replace(/^\.+/, '').slice(-150) || 'file'
      const ext = extname(safe)
      let path = join(dir, safe)
      for (let n = 2; taken.has(path); n++) path = join(dir, `${safe.slice(0, safe.length - ext.length)} (${n})${ext}`)
      taken.add(path)
      if (!existsSync(path)) writeFileSync(path, await this.mailbox.download(f), { mode: 0o600, flag: 'wx' })
      return path
    }))
  }
}

export const renderMsg = (m: Msg): string => renderEnvelope(m.env)
export type { Board, Kind }

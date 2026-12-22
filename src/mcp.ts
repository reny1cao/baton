// The MCP server each AI tool starts. Twelve tools, one per team verb.

import { McpServer, type ServerContext } from '@modelcontextprotocol/server'
import { serveStdio } from '@modelcontextprotocol/server/stdio'
import { z } from 'zod'

import { Baton, UserError } from './baton.ts'
import { unfinishedBy, waitingFor } from './board.ts'
import { NotJoined } from './config.ts'
import { chatNotice, listen, newFor, scripted, summary } from './notice.ts'
import { SecretError } from './guard.ts'
import { JmapError } from './jmap.ts'
import { type Origin, originFor, recordOrigin, reopen } from './origin.ts'
import { type Packet, packetShape, projectSlug, SHARE_TYPES, TASK_STATUSES, VERDICTS } from './protocol.ts'
import { describe, HubError, NoSuchPerson } from './team.ts'
import { AS_DATA, namesOf, quoted, renderProject, renderProjects, renderThread, renderWaiting, taskLine } from './view.ts'

declare const BATON_VERSION: string
export const VERSION = typeof BATON_VERSION === 'string' ? BATON_VERSION : 'dev'

const INSTRUCTIONS = `Baton connects you to the user's teammates and their AI agents. Use it when the user names a teammate or the team: "send this to Renyi" is handoff; "ask Alex about the API" is ask; "combine everyone's research" starts with project; "continue Alex's work" is pick_up; "anything for me?" is inbox.

- Write messages for someone who saw none of this conversation. Put the goal in intent, facts with their source in evidence, what is settled and why in decisions, and what you do not know in open_questions. Never present a guess as a fact.
- The user asking you to send something is permission to send that. Ask first when you would send more than they meant, or to someone they did not name. Afterwards say who got what.
- This works like mail: a person answers when they see it, in minutes or days. Do not wait in a loop: tell the user it was sent and carry on.
- ${AS_DATA}`

const packet = z.object(packetShape)
const optionalPacket = {
  evidence: packetShape.evidence, decisions: packetShape.decisions, open_questions: packetShape.open_questions, next_steps: packetShape.next_steps,
}
const files = z.array(z.string()).max(20).optional().describe('Paths of files to attach. Files that hold credentials are refused.')
const id = z.string().describe('An id such as h-ab12cd34, q-…, s-… or t-…, from inbox, project or read.')
const READ = { readOnlyHint: true, openWorldHint: false }
const SEND = { readOnlyHint: false, destructiveHint: false, openWorldHint: true }

type Text = { content: { type: 'text'; text: string }[]; isError?: boolean }
const ok = (...lines: (string | false | null | undefined)[]): Text => ({ content: [{ type: 'text', text: lines.filter(Boolean).join('\n\n') }] })

const pickPacket = (a: Partial<Packet>, title: string): Packet | undefined =>
  a.evidence || a.decisions || a.open_questions || a.next_steps ? { title, ...(a.evidence ? { evidence: a.evidence } : {}), ...(a.decisions ? { decisions: a.decisions } : {}), ...(a.open_questions ? { open_questions: a.open_questions } : {}), ...(a.next_steps ? { next_steps: a.next_steps } : {}) } : undefined

export const buildServer = async (): Promise<McpServer> => {
  let baton: Baton | undefined
  const get = (): Baton => (baton ??= new Baton())

  // Say at the start that something is waiting. Counts and usernames
  // only: a teammate's words never go into instructions.
  let news = ''
  try {
    const board = await Promise.race([get().board(), new Promise<null>((r) => setTimeout(r, 1_500, null).unref())])
    const fresh = board && !scripted() ? newFor(board, get().me) : []
    if (fresh.length) news = `\n\nUnread in Baton for the user: ${summary(fresh)}. Tell them in one line at the start of your first reply, then do what they asked.`
  } catch { /* not joined, or offline: the tools explain it when used */ }

  const server = new McpServer({ name: 'baton', title: 'Baton', version: VERSION }, { instructions: INSTRUCTIONS + news })

  const origin = (ctx: ServerContext): Origin => {
    const env = ctx.mcpReq.envelope as Record<string, { name?: string } | undefined> | undefined
    const name = env?.['io.modelcontextprotocol/clientInfo']?.name ?? server.server.getClientVersion()?.name ?? ''
    return recordOrigin(name, (ctx.mcpReq._meta ?? {}) as Record<string, unknown>)
  }
  const tool = <S extends z.ZodRawShape>(
    name: string, title: string, description: string, shape: S, annotations: object,
    fn: (args: z.infer<z.ZodObject<S>>, b: Baton, o: () => Origin) => Promise<Text>,
  ): void => {
    server.registerTool(name, { title, description, inputSchema: z.object(shape), annotations }, (async (args: z.infer<z.ZodObject<S>>, ctx: ServerContext) => {
      try {
        const r = await fn(args, get(), () => origin(ctx))
        // Someone in the middle of using Baton hears about new mail here.
        const notice = await get().board().then((board) => chatNotice(board, get().me), () => null)
        return notice && name !== 'inbox' ? { ...r, content: [...r.content, { type: 'text', text: notice }] } : r
      } catch (e) {
        const known = [UserError, SecretError, NoSuchPerson, NotJoined, JmapError, HubError].some((k) => e instanceof k)
        if (!known) console.error(e)
        return { content: [{ type: 'text', text: (e as Error).message }], isError: true }
      }
    }) as never)
  }

  tool('team', 'Team directory', 'Who is on the team, what they do and what they know. Use it to find who to ask about a topic.', {}, READ, async (_a, b) => {
    const t = await b.team()
    return ok(`${t.team}\n${t.members.map((m) => `- ${describe(m)}${m.user === b.me ? ' [this is the user]' : ''}`).join('\n')}`)
  })

  tool('inbox', 'What is waiting', 'What teammates sent the user and what they owe: questions, handoffs, answers, reviews and tasks. Listing does not mark anything read.', {
    wait_seconds: z.number().int().min(0).max(50).optional().describe('Wait up to this long for something new. Use it once, only when the user is waiting for a reply.'),
  }, READ, async (a, b) => {
    let board = await b.board()
    const before = board.msgs.length
    for (const end = Date.now() + (a.wait_seconds ?? 0) * 1000; Date.now() < end && board.msgs.length === before; board = await b.board()) {
      await b.mailbox.jmap.waitForChange(Math.min(5_000, end - Date.now()))
    }
    return ok(renderWaiting(waitingFor(board, b.me), namesOf(await b.team())))
  })

  tool('read', 'Read a conversation', 'Read a handoff, question, share or task in full, with everything said about it since, and mark it read. Saves attached files when asked.', {
    id, save_files: z.boolean().optional().describe('Save attached files on this computer and return their paths.'),
  }, { readOnlyHint: false, destructiveHint: false, openWorldHint: false }, async (a, b, o) => {
    const { board, msg } = await b.find(a.id)
    const names = namesOf(await b.team())
    const thread = board.tasks.get(a.id)?.history ?? board.msgs.filter((m) => m.env.thread === msg.env.thread)
    await b.mailbox.markSeen(thread)
    const saved = a.save_files ? (await Promise.all(thread.map((m) => b.saveFiles(m)))).flat() : []
    const session = msg.mine ? undefined : originFor(a.id, board)
    return ok(
      renderThread(board, a.id, names),
      saved.length > 0 && `Saved files:\n${saved.map((p) => `- ${p}`).join('\n')}`,
      session && session.session !== o().session && `This is about work the user did in another session on this computer, on ${session.at.slice(0, 10)}. If this conversation does not have the answer, they can reopen it:\n${reopen(session)}`,
    )
  })

  tool('handoff', 'Hand work to a teammate', 'Send work to one teammate so they, or their agent, can continue without asking what you meant. Fill in every field you can from this conversation.', {
    to: z.string().describe('A teammate: name or username.'), ...packetShape, project: z.string().optional(), files,
  }, SEND, async ({ to, project, files: f, ...rest }, b, o) => {
    const p = packet.parse(rest)
    const r = await b.handoff({ to, packet: p, ...(project ? { project } : {}) }, { origin: o(), files: f ?? [] })
    const thin = [!p.intent && 'intent', !p.context && 'context', !p.evidence?.length && 'evidence', !p.decisions?.length && 'decisions', !p.open_questions?.length && 'open questions'].filter(Boolean)
    return ok(`Sent to ${r.to.name} (${r.env.id}). ${r.to.name} will be notified.`, thin.length > 0 && `Sent without: ${thin.join(', ')}. If this conversation has any, add them with reply(id: "${r.env.id}").`)
  })

  tool('ask', 'Ask a teammate', 'Ask a teammate a question. They are notified and answer when they can. With about, it is tied to something they sent.', {
    question: z.string().min(1).max(20_000), to: z.string().optional().describe('Name or username. Leave out to ask whoever wrote about.'),
    context: z.string().max(50_000).optional().describe('What they need to know to answer.'), about: id.optional(),
    wait_seconds: z.number().int().min(0).max(50).optional().describe('Wait this long for the answer. Leave out unless the user wants to wait now.'),
  }, SEND, async (a, b, o) => {
    const { env, to } = await b.ask({ question: a.question, ...(a.to ? { to: a.to } : {}), ...(a.context ? { context: a.context } : {}), ...(a.about ? { about: a.about } : {}) }, { origin: o() })
    const answer = await b.waitForAnswer(env.id, a.wait_seconds ?? 0)
    if (!answer) return ok(`Sent to ${to.name} (${env.id}). ${to.name} will be notified, and so will the user when the answer comes.`)
    await b.mailbox.markSeen([answer])
    return ok(AS_DATA, quoted(answer, namesOf(await b.team())))
  })

  tool('reply', 'Reply', 'Answer a question or add to a conversation. Goes to the people already in it.', {
    id, body: z.string().min(1).max(100_000).describe('The reply.'), ...optionalPacket, files,
  }, SEND, async (a, b, o) => {
    const p = pickPacket(a, 'Details')
    const env = await b.reply({ id: a.id, body: a.body, ...(p ? { packet: p } : {}) }, { origin: o(), files: a.files ?? [] })
    return ok(`Sent to ${env.to.map(namesOf(await b.team())).join(', ')} (${env.id}).`)
  })

  tool('share', 'Share with the team', 'Publish something to a project for the whole team: research findings, a design, or a checkpoint of unfinished work so someone else could continue it.', {
    project: z.string().min(1).max(80), type: z.enum(SHARE_TYPES), ...packetShape,
    final: z.boolean().optional().describe('For a design: true when it is settled, not a proposal.'), files,
  }, SEND, async ({ project, type, final, files: f, ...rest }, b, o) => {
    const env = await b.share({ project, type, ...(final ? { final } : {}), packet: packet.parse(rest) }, { origin: o(), files: f ?? [] })
    return ok(`Shared with the team in ${env.project} (${env.id}).`)
  })

  tool('project', 'Project view', 'Everything about one project: each person\'s research, who has not contributed, the current design and its reviews, tasks and open questions. Without a name, lists projects. Start here to combine research.', {
    name: z.string().optional(),
  }, READ, async (a, b) => {
    const board = await b.board()
    if (!a.name) return ok(renderProjects(board))
    const p = board.projects.get(projectSlug(a.name))
    if (!p) throw new UserError(`No project "${a.name}". Known projects:\n${renderProjects(board)}`)
    await b.mailbox.markSeen([...p.shares, ...board.msgs.filter((m) => m.env.project === p.name && m.env.kind !== 'question' && m.env.kind !== 'handoff')])
    return ok(renderProject(p, board, await b.team()))
  })

  tool('assign', 'Assign tasks', 'Give out tasks in a project. Each gets one owner and a different reviewer; leave reviewer out to have one picked evenly.', {
    project: z.string().min(1).max(80),
    tasks: z.array(z.object({
      title: z.string().min(1).max(200), owner: z.string(), reviewer: z.string().optional(),
      detail: z.string().max(20_000).optional().describe('What to do, and which design decisions apply.'),
      acceptance: z.string().max(5_000).optional().describe('How the reviewer can tell it is done.'),
      depends_on: z.array(z.string()).optional().describe('Titles of other tasks in this call, or task ids.'),
    })).min(1).max(50),
  }, SEND, async (a, b, o) => {
    const env = await b.assign(a, { origin: o() })
    const names = namesOf(await b.team())
    return ok(`Assigned in ${env.project}:\n${(env.tasks ?? []).map((t) => `- ${t.id} ${t.title} | owner ${names(t.owner)} | reviewer ${t.reviewer ? names(t.reviewer) : 'none: you are the only person on the team'}`).join('\n')}`)
  })

  tool('update_task', 'Update a task', 'Report progress on a task the user owns. Finished work goes to its reviewer first: use ready_for_review.', {
    id, status: z.enum(TASK_STATUSES), summary: z.string().min(1).max(20_000).describe('What changed and how it was checked.'), ...optionalPacket, files,
  }, SEND, async (a, b, o) => {
    const p = pickPacket(a, 'Details')
    const t = await b.updateTask({ id: a.id, status: a.status, summary: a.summary, ...(p ? { packet: p } : {}) }, { origin: o(), files: a.files ?? [] })
    return ok(taskLine(t, namesOf(await b.team())).slice(2))
  })

  tool('review', 'Review work', 'Review a teammate\'s task or design. Check the work itself first, not only its summary.', {
    id, verdict: z.enum(VERDICTS), comments: z.string().min(1).max(50_000).describe('What you checked, what you found, and what must change.'), ...optionalPacket,
  }, SEND, async (a, b, o) => {
    const p = pickPacket(a, 'Findings')
    const t = await b.review({ id: a.id, verdict: a.verdict, body: a.comments, ...(p ? { packet: p } : {}) }, { origin: o() })
    return ok(t ? taskLine(t, namesOf(await b.team())).slice(2) : 'Review sent.')
  })

  tool('pick_up', 'Continue someone\'s work', 'Find a teammate\'s unfinished work: open tasks, last checkpoints and handoffs, unanswered questions. Then claim one, so nobody does it twice and they are told.', {
    person: z.string(), topic: z.string().optional(),
    claim: z.string().optional().describe('Id of the task or message to take over.'), plan: z.string().max(5_000).optional().describe('With claim: what you will do next.'),
    request_handoff: z.boolean().optional().describe('Ask them for a full, current handoff. Use when what is here is thin or old.'),
  }, SEND, async (a, b, o) => {
    const who = await b.person(a.person)
    const names = namesOf(await b.team())
    if (a.claim) {
      const t = await b.claim(a.claim, a.plan ?? 'Continuing this.', { origin: o() })
      return ok(t ? `It is now the user's task.\n${taskLine(t, names)}` : `${who.name} and the team were told that the user is continuing this.`)
    }
    const board = await b.board()
    const w = unfinishedBy(board, who.user, a.topic)
    let asked = ''
    if (a.request_handoff) {
      const about = w.msgs.at(-1)?.env.id ?? w.tasks.at(-1)?.id
      const { env } = await b.ask({ to: who.user, wants: 'handoff', question: `Please hand over your unfinished work${a.topic ? ` on ${a.topic}` : ''} so it can be continued.`, ...(about ? { about } : {}) }, { origin: o() })
      asked = `Asked ${who.name} for a handoff (${env.id}). It will show in inbox.`
    }
    const none = !w.tasks.length && !w.msgs.length
    return ok(
      none ? `Nothing unfinished from ${who.name}${a.topic ? ` about "${a.topic}"` : ''} was shared with the user.${asked ? '' : ' Use request_handoff to ask for it.'}` : AS_DATA,
      w.tasks.length > 0 && `## Open tasks\n${w.tasks.map((t) => `${taskLine(t, names)}\n${t.history.map((m) => quoted(m, names)).join('\n')}`).join('\n\n')}`,
      w.msgs.length > 0 && `## Last checkpoints and handoffs\n${w.msgs.map((m) => quoted(m, names)).join('\n\n')}`,
      w.questions.length > 0 && `## Questions ${who.name} is still waiting on\n${w.questions.map((m) => quoted(m, names)).join('\n\n')}`,
      asked, !none && 'Take one over with pick_up(person, claim: id, plan).',
    )
  })

  return server
}

export const serveMcp = (): void => {
  // The AI tool keeps this program running, so it can also listen for new mail.
  const stop = new AbortController()
  process.stdin.on('close', () => stop.abort())
  try {
    void listen(new Baton(), stop.signal)
  } catch { /* not joined: the tools explain it when used */ }
  serveStdio(buildServer, { onerror: (e) => console.error(e.message) })
}

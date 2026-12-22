// The message format. Every message is one email with two bodies: Markdown a
// person can read in any mail app, and the same content as data for agents.

import { randomBytes } from 'node:crypto'
import { z } from 'zod'

export const DATA_TYPE = 'text/x-baton'
export const DATA_NAME = 'baton.json'

const text = z.string().max(100_000)
const line = z.string().max(2_000)

export const evidenceSchema = z.object({
  claim: line.describe('What this shows.'),
  source: line.optional().describe('Where it can be checked: file:line, URL, command and its output, commit.'),
})
export const decisionSchema = z.object({
  decision: line,
  why: line.optional().describe('The reason, including what was rejected.'),
})

/** The content that must survive a handoff. All of it is optional except the title. */
export const packetShape = {
  title: z.string().min(1).max(200),
  intent: text.optional().describe('What the sender is trying to achieve and why. The goal, not the task list.'),
  context: text.optional().describe('Background the receiver cannot see: state of the work, constraints, what was tried.'),
  evidence: z.array(evidenceSchema).max(100).optional().describe('Facts found, each with where to check it.'),
  decisions: z.array(decisionSchema).max(100).optional().describe('What is settled, and why.'),
  open_questions: z.array(line).max(100).optional().describe('What is not settled or not known.'),
  next_steps: z.array(line).max(100).optional(),
}

export const SHARE_TYPES = ['research', 'design', 'checkpoint', 'note'] as const
export const TASK_STATUSES = ['in_progress', 'blocked', 'ready_for_review', 'done', 'cancelled'] as const
export const VERDICTS = ['approve', 'request_changes', 'comment'] as const

const taskSchema = z.object({
  id: z.string(),
  title: line,
  detail: text.optional(),
  acceptance: text.optional(),
  owner: z.string(),
  reviewer: z.string().optional(),
  depends_on: z.array(z.string()).optional(),
})
export type TaskSpec = z.infer<typeof taskSchema>

export const envelopeSchema = z.object({
  v: z.literal(1),
  id: z.string().regex(/^[a-z]{1,2}-[a-z0-9]{6,16}$/),
  kind: z.enum(['handoff', 'question', 'answer', 'share', 'assign', 'task_update', 'review', 'claim', 'note']),
  at: z.iso.datetime(),
  /** Username as the sender claims it. Trust Msg.from instead, which the server recorded. */
  from: z.string(),
  to: z.array(z.string()),
  /** Root message of the conversation. */
  thread: z.string(),
  /** The message or task this is about. */
  re: z.string().optional(),
  project: z.string().optional(),
  /** Which session wrote this. Only the sender's own machine can resolve `ref`. */
  origin: z.object({ ref: z.string(), client: z.string(), device: z.string() }).optional(),
  packet: z.object({ ...packetShape, title: packetShape.title.optional() }).optional(),
  body: text.optional(),
  /** question: the asker wants a full handoff of unfinished work, not a sentence. */
  wants: z.enum(['answer', 'handoff']).optional(),
  share: z.object({ type: z.enum(SHARE_TYPES), final: z.boolean().optional() }).optional(),
  tasks: z.array(taskSchema).optional(),
  status: z.enum(TASK_STATUSES).optional(),
  verdict: z.enum(VERDICTS).optional(),
})
export type Envelope = z.infer<typeof envelopeSchema>
export type Kind = Envelope['kind']
export type Packet = NonNullable<Envelope['packet']>

export interface FileRef { name: string; type: string; size: number; blobId: string }

/** One message as this mailbox holds it. */
export interface Msg {
  eid: string
  env: Envelope
  /** The verified sender: a teammate's username, or null when it is not a teammate. */
  from: string | null
  /** The address the server recorded, for senders who are not teammates. */
  address: string
  mine: boolean
  seen: boolean
  receivedAt: string
  files: FileRef[]
}

const ALPHABET = 'abcdefghjkmnpqrstuvwxyz23456789'
const PREFIX: Record<Kind | 'task', string> = {
  handoff: 'h', question: 'q', answer: 'a', share: 's', assign: 'g', task_update: 'u', review: 'r', claim: 'c', note: 'n', task: 't',
}
export const newId = (kind: Kind | 'task'): string => {
  // 31 symbols: reject the bytes that would make some letters likelier.
  let out = ''
  while (out.length < 8) for (const b of randomBytes(12)) if (b < 248 && out.length < 8) out += ALPHABET[b % 31]
  return `${PREFIX[kind]}-${out}`
}

export const projectSlug = (name: string): string =>
  name.trim().toLowerCase().normalize('NFKC').replace(/[^\p{L}\p{N}]+/gu, '-').replace(/^-+|-+$/g, '').slice(0, 80)

const section = (title: string, lines: string[]): string => (lines.length ? `## ${title}\n${lines.join('\n')}` : '')

export const renderPacket = (p: Packet): string =>
  [
    p.intent && `## Intent\n${p.intent}`,
    p.context && `## Context\n${p.context}`,
    section('Decisions', (p.decisions ?? []).map((d) => `- ${d.decision}${d.why ? `\n  Why: ${d.why}` : ''}`)),
    section('Evidence', (p.evidence ?? []).map((e) => `- ${e.claim}${e.source ? `\n  Source: ${e.source}` : ''}`)),
    section('Open questions', (p.open_questions ?? []).map((q) => `- ${q}`)),
    section('Next steps', (p.next_steps ?? []).map((s) => `- ${s}`)),
  ].filter(Boolean).join('\n\n')

export const renderTaskSpec = (t: TaskSpec): string =>
  [
    `- **${t.title}** (${t.id})`,
    `  Owner: ${t.owner}. Reviewer: ${t.reviewer ?? 'none'}.${t.depends_on?.length ? ` After: ${t.depends_on.join(', ')}.` : ''}`,
    t.detail && `  ${t.detail.replaceAll('\n', '\n  ')}`,
    t.acceptance && `  Done when: ${t.acceptance.replaceAll('\n', '\n  ')}`,
  ].filter(Boolean).join('\n')

/** The readable form, used both as the email body and as what an agent reads. */
export const renderEnvelope = (e: Envelope): string =>
  [
    e.status && `Status: ${e.status.replaceAll('_', ' ')}`,
    e.verdict && `Verdict: ${e.verdict.replaceAll('_', ' ')}`,
    e.body,
    e.packet && renderPacket(e.packet),
    e.tasks?.length && section('Tasks', e.tasks.map(renderTaskSpec)),
  ].filter(Boolean).join('\n\n')

export const subjectOf = (e: Envelope): string => {
  const about = e.packet?.title ?? e.body?.split('\n')[0]?.slice(0, 100) ?? ''
  const label: Record<Kind, string> = {
    handoff: 'Handoff', question: e.wants === 'handoff' ? 'Handoff requested' : 'Question', answer: 'Answer',
    share: e.share?.type === 'design' ? (e.share.final ? 'Final design' : 'Design proposal') : (e.share?.type ?? 'Shared').replace(/^./, (c) => c.toUpperCase()),
    assign: `${e.tasks?.length ?? 0} task(s) assigned`, task_update: `Task ${(e.status ?? '').replaceAll('_', ' ')}`,
    review: `Review: ${(e.verdict ?? '').replaceAll('_', ' ')}`, claim: 'Picked up', note: 'Note',
  }
  return `${e.project ? `[${e.project}] ` : ''}${label[e.kind]}${about ? `: ${about}` : ''}`.replace(/[\r\n]+/g, ' ').slice(0, 250)
}

export const parseEnvelope = (json: string): Envelope | null => {
  try {
    const r = envelopeSchema.safeParse(JSON.parse(json))
    return r.success ? r.data : null
  } catch {
    return null
  }
}

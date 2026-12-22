// Team state, computed from messages. There is no other database: two people
// holding the same messages always compute the same board.

import type { Msg, TaskSpec } from './protocol.ts'

export type TaskState = 'open' | 'in_progress' | 'blocked' | 'in_review' | 'changes_requested' | 'done' | 'cancelled'
export interface Task extends TaskSpec {
  project?: string
  assignedBy: string
  state: TaskState
  /** The assignment and everything said about the task since. */
  history: Msg[]
}
export interface Project {
  name: string
  people: Set<string>
  shares: Msg[]
  tasks: Task[]
  /** Newest design, final ones winning over proposals. */
  design?: Msg
  designVersion: number
}
export interface Board {
  msgs: Msg[]
  byId: Map<string, Msg>
  tasks: Map<string, Task>
  projects: Map<string, Project>
  answered: Set<string>
}

const FINISHED: ReadonlySet<TaskState> = new Set(['done', 'cancelled'])
export const isOpen = (t: Task): boolean => !FINISHED.has(t.state)

/**
 * Picks a reviewer who is not the owner: whoever has the fewest reviews, and
 * between equals the next person around the circle. With one task each, that
 * gives everyone exactly one review.
 */
export const pickReviewer = (owner: string, people: string[], load: Map<string, number>): string | undefined => {
  const at = people.indexOf(owner)
  const circle = [...people.slice(at + 1), ...people.slice(0, at + 1)].filter((p) => p !== owner)
  const best = circle.sort((a, b) => (load.get(a) ?? 0) - (load.get(b) ?? 0))[0]
  if (best) load.set(best, (load.get(best) ?? 0) + 1)
  return best
}

export const buildBoard = (input: Msg[]): Board => {
  // The mail server's clock orders messages, because senders' clocks differ and
  // can be set. The sender's time only settles messages from the same second.
  const ordered = [...input].sort((a, b) => a.receivedAt.localeCompare(b.receivedAt) || a.env.at.localeCompare(b.env.at) || a.env.id.localeCompare(b.env.id))
  // The first message to use an id keeps it, so nobody can replace or replay another's.
  const ids = new Set<string>()
  const msgs = ordered.filter((m) => !ids.has(m.env.id) && ids.add(m.env.id))
  const board: Board = { msgs, byId: new Map(), tasks: new Map(), projects: new Map(), answered: new Set() }

  const project = (name: string): Project => {
    let p = board.projects.get(name)
    if (!p) board.projects.set(name, (p = { name, people: new Set(), shares: [], tasks: [], designVersion: 0 }))
    return p
  }

  for (const m of msgs) {
    const { env, from } = m
    board.byId.set(env.id, m)
    // Only verified teammates change shared state.
    if (!from) continue
    const p = env.project ? project(env.project) : undefined
    if (p) for (const who of [from, ...env.to]) p.people.add(who)
    const task = env.re ? board.tasks.get(env.re) : undefined
    if (task) task.history.push(m)

    if (env.kind === 'answer' && env.re) board.answered.add(env.re)
    if (env.kind === 'share' && p) {
      p.shares.push(m)
      if (env.share?.type === 'design') {
        p.designVersion++
        if (env.share.final || !p.design?.env.share?.final) p.design = m
      }
    }
    if (env.kind === 'assign') {
      for (const spec of env.tasks ?? []) {
        if (board.tasks.has(spec.id)) continue
        const t: Task = {
          ...spec, ...(env.project ? { project: env.project } : {}), assignedBy: from, state: 'open', history: [m],
          // Nobody reviews their own work, whatever the message says.
          reviewer: spec.reviewer === spec.owner ? undefined : spec.reviewer,
        }
        board.tasks.set(spec.id, t)
        p?.tasks.push(t)
        p?.people.add(spec.owner)
      }
    }
    if (!task) continue

    if (env.kind === 'task_update' && env.status) {
      if (env.status === 'cancelled') {
        if (from === task.assignedBy || from === task.owner) task.state = 'cancelled'
      } else if (from === task.owner) {
        // An owner cannot skip review: "done" means "ready for review" when there is a reviewer.
        const done = env.status === 'done' || env.status === 'ready_for_review'
        task.state = done ? (task.reviewer ? 'in_review' : 'done') : (env.status as TaskState)
      }
    }
    if (env.kind === 'review' && from === task.reviewer && task.state === 'in_review') {
      if (env.verdict === 'approve') task.state = 'done'
      if (env.verdict === 'request_changes') task.state = 'changes_requested'
    }
    if (env.kind === 'claim' && isOpen(task) && from !== task.owner) {
      const previous = task.owner
      task.owner = from
      if (task.reviewer === from) task.reviewer = task.assignedBy !== from ? task.assignedBy : previous
      if (task.state === 'blocked') task.state = 'open'
    }
  }
  return board
}

/** Every message in a conversation, oldest first. */
export const threadOf = (board: Board, id: string): Msg[] => {
  const root = board.byId.get(id)?.env.thread ?? board.tasks.get(id)?.history[0]?.env.thread ?? id
  return board.msgs.filter((m) => m.env.thread === root)
}

/**
 * Whether a message is this person's business. Task news goes to the whole
 * team, so that every mailbox knows the state, but only those involved want to
 * be told about it.
 */
export const concerns = (m: Msg, board: Board, me: string): boolean => {
  const { env } = m
  if (m.mine || !m.from) return false
  if (env.kind === 'assign') return (env.tasks ?? []).some((t) => t.owner === me || t.reviewer === me)
  if (env.kind !== 'task_update' && env.kind !== 'review' && env.kind !== 'claim') return true
  const t = board.tasks.get(env.re ?? '')
  if (!t) return Boolean(board.byId.get(env.re ?? '')?.mine)
  const first = t.history[0]?.env.tasks?.find((x) => x.id === t.id)
  return [t.owner, t.reviewer, t.assignedBy, first?.owner].includes(me)
}

export interface Waiting {
  questions: Msg[]
  handoffs: Msg[]
  answers: Msg[]
  reviews: Task[]
  tasks: Task[]
  updates: Msg[]
}

/** What this person should look at, most urgent kinds separated out. */
export const waitingFor = (board: Board, me: string): Waiting => {
  const forMe = board.msgs.filter((m) => !m.mine)
  const unread = forMe.filter((m) => !m.seen)
  const tasks = [...board.tasks.values()]
  return {
    questions: forMe.filter((m) => m.env.kind === 'question' && m.env.to.includes(me) && !board.answered.has(m.env.id)),
    handoffs: unread.filter((m) => m.env.kind === 'handoff'),
    answers: unread.filter((m) => m.env.kind === 'answer'),
    reviews: tasks.filter((t) => t.reviewer === me && t.state === 'in_review'),
    tasks: tasks.filter((t) => t.owner === me && isOpen(t) && t.state !== 'in_review'),
    updates: unread.filter((m) => !['question', 'handoff', 'answer'].includes(m.env.kind) && concerns(m, board, me)),
  }
}

/** A teammate's unfinished work, as far as this mailbox can see. */
export const unfinishedBy = (board: Board, who: string, topic?: string): { tasks: Task[]; msgs: Msg[]; questions: Msg[] } => {
  const words = (topic ?? '').toLowerCase().split(/\s+/).filter((w) => w.length > 2)
  const about = (s: string): boolean => !words.length || words.some((w) => s.toLowerCase().includes(w))
  const say = (m: Msg): string => `${m.env.project ?? ''} ${m.env.packet?.title ?? ''} ${JSON.stringify(m.env.packet ?? '')} ${m.env.body ?? ''}`
  return {
    tasks: [...board.tasks.values()].filter((t) => t.owner === who && isOpen(t) && about(`${t.project ?? ''} ${t.title} ${t.detail ?? ''}`)),
    msgs: board.msgs
      .filter((m) => m.from === who && (m.env.kind === 'handoff' || (m.env.kind === 'share' && m.env.share?.type === 'checkpoint')) && about(say(m)))
      .slice(-5),
    questions: board.msgs.filter((m) => m.from === who && m.env.kind === 'question' && !board.answered.has(m.env.id) && about(say(m))),
  }
}

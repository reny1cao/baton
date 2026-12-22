// Remembers which session wrote a message, so that when a teammate asks about
// it, the person can reopen that session with everything still in it. Teammates
// only ever see a random reference: the session id and folder stay here.

import { randomBytes } from 'node:crypto'
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { homedir, platform } from 'node:os'
import { join } from 'node:path'

import { type Board, threadOf } from './board.ts'
import { home, readJson, writePrivate } from './config.ts'

export interface Origin { ref: string; agent: 'claude' | 'codex' | 'other'; client: string; session?: string; cwd: string; at: string }

const path = (): string => join(home(), 'sessions.json')
const KEEP = 500

export const findOrigin = (ref: string | undefined): Origin | undefined =>
  ref ? readJson<Origin[]>(path(), []).find((o) => o.ref === ref) : undefined

const claudeDir = (): string => process.env.CLAUDE_CONFIG_DIR ?? join(homedir(), '.claude')

/**
 * Claude Code sets the session id when it starts this server, but `/clear` and
 * `/resume` change it without a restart. The transcript that holds this very
 * tool call is the right one, so look for it first.
 */
const claudeSession = (cwd: string, toolUseId: string | undefined): string | undefined => {
  const started = process.env.CLAUDE_CODE_SESSION_ID
  const dir = join(claudeDir(), 'projects', cwd.replace(/[^a-zA-Z0-9]/g, '-'))
  if (!toolUseId || !existsSync(dir)) return started
  try {
    const recent = readdirSync(dir).filter((f) => f.endsWith('.jsonl'))
      .map((f) => ({ id: f.slice(0, -6), at: statSync(join(dir, f)).mtimeMs })).filter((f) => Date.now() - f.at < 600_000)
      .sort((a, b) => b.at - a.at).slice(0, 5)
    return recent.find((f) => readFileSync(join(dir, f.id + '.jsonl'), 'utf8').includes(toolUseId))?.id ?? started
  } catch {
    return started
  }
}

const codexSession = (meta: Record<string, unknown>): string | undefined => {
  let turn = meta['x-codex-turn-metadata'] as Record<string, unknown> | string | undefined
  if (typeof turn === 'string') {
    try {
      turn = JSON.parse(turn) as Record<string, unknown>
    } catch {
      return undefined
    }
  }
  const id = turn?.thread_id ?? turn?.session_id ?? meta.threadId ?? process.env.CODEX_THREAD_ID
  return typeof id === 'string' ? id : undefined
}

/** Notes the session making this call and returns the reference to send. */
export const recordOrigin = (clientName: string, meta: Record<string, unknown> = {}): Origin => {
  const claude = /claude-code/i.test(clientName) || Boolean(process.env.CLAUDE_CODE_SESSION_ID)
  const agent = claude ? 'claude' : /codex/i.test(clientName) ? 'codex' : 'other'
  const cwd = (claude && process.env.CLAUDE_PROJECT_DIR) || process.cwd()
  const session = agent === 'claude' ? claudeSession(cwd, meta['claudecode/toolUseId'] as string | undefined) : agent === 'codex' ? codexSession(meta) : undefined
  const all = readJson<Origin[]>(path(), [])
  const known = session ? all.find((o) => o.session === session) : all.find((o) => !o.session && o.cwd === cwd && o.client === clientName)
  const origin: Origin = { ref: known?.ref ?? randomBytes(9).toString('base64url'), agent, client: clientName || 'unknown', ...(session ? { session } : {}), cwd, at: new Date().toISOString() }
  writePrivate(path(), JSON.stringify([...all.filter((o) => o.ref !== origin.ref), origin].slice(-KEEP), null, 1))
  return origin
}

/** The session of mine that a teammate's message is about. */
export const originFor = (id: string, board: Board): Origin | undefined => {
  const re = board.byId.get(id)?.env.re ?? ''
  const mine = [board.byId.get(re), ...(board.tasks.get(re)?.history ?? []).toReversed(), ...threadOf(board, id).toReversed()]
  for (const m of mine) {
    const o = m?.mine ? findOrigin(m.env.origin?.ref) : undefined
    if (o?.session && existsSync(o.cwd)) return o
  }
  return undefined
}

/** The command that reopens a session, for the person to run. */
export const reopen = (o: Origin, os: string = platform()): string => {
  const resume = `${o.agent === 'codex' ? 'codex resume' : 'claude --resume'} ${o.session}`
  // Two lines on Windows: its own PowerShell has no &&, and pushd changes the drive in both of its shells.
  return os === 'win32' ? `pushd "${o.cwd}"\n${resume}` : `cd ${JSON.stringify(o.cwd)} && ${resume}`
}

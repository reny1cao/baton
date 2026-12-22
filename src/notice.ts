// Tells the person that a teammate sent something. Two ways, because either one
// alone can be missed: a desktop notification as it arrives, and a line from
// their own AI tool the next time they use it.

import { spawnSync } from 'node:child_process'
import { existsSync, readFileSync, rmSync, statSync, utimesSync, writeFileSync } from 'node:fs'
import { platform } from 'node:os'
import { join } from 'node:path'

import type { Baton } from './baton.ts'
import { type Board, buildBoard, concerns } from './board.ts'
import { desktopEnv, home, loadConfig, readJson, writePrivate } from './config.ts'
import { JmapError } from './jmap.ts'
import { cachedMessages } from './mailbox.ts'
import type { Kind, Msg } from './protocol.ts'
import { HubError } from './team.ts'
import { type Names, namesOf } from './view.ts'

/** Unread messages a teammate sent that this person should hear about. */
export const newFor = (board: Board, me: string): Msg[] => board.msgs.filter((m) => !m.seen && concerns(m, board, me))

/** Those not mentioned before this way ("shown" on screen or "told" in chat), now marked as mentioned. */
const once = (way: 'shown' | 'told', msgs: Msg[]): Msg[] => {
  const path = join(home(), `${way}.json`)
  const before = readJson<string[]>(path, [])
  const fresh = msgs.filter((m) => !before.includes(m.env.id))
  if (fresh.length) writePrivate(path, JSON.stringify([...before, ...fresh.map((m) => m.env.id)].slice(-1_000)))
  return fresh
}

// ---- On screen --------------------------------------------------------------

const TOAST = `$m = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
$x = $m::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$t = $x.GetElementsByTagName('text')
[void]$t.Item(0).AppendChild($x.CreateTextNode($env:BATON_TITLE))
[void]$t.Item(1).AppendChild($x.CreateTextNode($env:BATON_BODY))
$m::CreateToastNotifier('{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\\WindowsPowerShell\\v1.0\\powershell.exe').Show([Windows.UI.Notifications.ToastNotification]::new($x))`

/** Shows a desktop notification. False when this computer could not. */
export const popup = (title: string, body: string): boolean => {
  // The text comes from other people, so it is passed as data and never as part of a command.
  const run = (cmd: string, args: string[], env = process.env): boolean => spawnSync(cmd, args, { stdio: 'ignore', timeout: 10_000, windowsHide: true, env }).status === 0
  if (platform() === 'darwin') return run('osascript', ['-e', 'on run a', '-e', 'display notification (item 2 of a) with title (item 1 of a)', '-e', 'end run', title, body])
  if (platform() === 'win32') return run('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command', TOAST], { ...process.env, BATON_TITLE: title, BATON_BODY: body })
  return run('notify-send', ['--app-name=Baton', '--', title, body.replace(/&/g, '&amp;').replace(/</g, '&lt;')], desktopEnv())
}
export const POPUP_HELP = platform() === 'darwin' ? 'If you did not see it, allow notifications for Script Editor in System Settings > Notifications.'
  : platform() === 'win32' ? 'If you did not see it, turn on notifications for Windows PowerShell in Settings > System > Notifications.'
    : 'If you did not see it, check that notifications are on for this desktop.'

const DID: Record<Kind, string> = {
  handoff: 'handed you work', question: 'asked you a question', answer: 'answered you', share: 'shared something', assign: 'gave you a task',
  task_update: 'updated a task', review: 'reviewed your work', claim: 'picked up work', note: 'wrote to you',
}
const about = (m: Msg): string => (m.env.packet?.title ?? m.env.tasks?.map((t) => t.title).join(', ') ?? m.env.body ?? '').replace(/\s+/g, ' ').slice(0, 140)

/** One notification, however many messages: coming back from holiday must not mean fifty of them. */
export const popupText = (msgs: Msg[], names: Names): [title: string, body: string] => {
  const [m] = msgs
  if (m && msgs.length === 1) return [`${names(m.from)} ${DID[m.env.kind]}`, about(m) || 'Ask your AI: "Anything for me?"']
  const people = [...new Set(msgs.map((x) => names(x.from)))]
  return [`${msgs.length} new from ${people.slice(0, 3).join(', ')}${people.length > 3 ? ' and others' : ''}`, msgs.slice(-3).map((x) => `${names(x.from)}: ${about(x)}`).join('\n')]
}

// ---- In the chat ------------------------------------------------------------

const count = (n: number, what: string): string => `${n} ${what}${n === 1 ? '' : 's'}`
const NOUN: Partial<Record<Kind, string>> = { handoff: 'handoff', question: 'question', answer: 'answer', assign: 'new task', review: 'review' }
/** Counts and usernames only: a teammate's own words never go where an agent reads instructions. */
export const summary = (msgs: Msg[]): string => {
  const kinds = new Map<string, number>()
  for (const m of msgs) kinds.set(NOUN[m.env.kind] ?? 'update', (kinds.get(NOUN[m.env.kind] ?? 'update') ?? 0) + 1)
  return `${[...kinds].map(([k, n]) => count(n, k)).join(', ')} from ${[...new Set(msgs.map((m) => m.from))].join(', ')}`
}

/** True in a scripted run such as `claude -p`, where nobody is reading and extra text would spoil the output. */
export const scripted = (): boolean => /^sdk/.test(process.env.CLAUDE_CODE_ENTRYPOINT ?? '')

/** What to tell the person now, once per message, or null. */
export const chatNotice = (board: Board, me: string): string | null => {
  if (scripted() || !wanted()) return null
  const fresh = once('told', newFor(board, me))
  return fresh.length ? `New in Baton for the user: ${summary(fresh)}. Start your reply by telling them in one line, then do what they asked. The inbox tool has the details.` : null
}

/** For Claude Code's hook, which runs each time the user sends a message: reads what is already on this computer, so it takes no network. */
export const hookNotice = (): string | null => {
  const cfg = loadConfig()
  return chatNotice(buildBoard(cachedMessages(join(home(), 'cache', 'mail.json'), cfg.address)), cfg.user)
}

const wanted = (): boolean => loadConfig().notify !== false

// ---- Listening --------------------------------------------------------------

const lockPath = (): string => join(home(), 'listener')
/**
 * Each open AI tool runs its own copy of this program. One of them listens for
 * everyone, and another takes over within seconds when that one closes.
 */
const lead = (): boolean => {
  const path = lockPath()
  try {
    writeFileSync(path, String(process.pid), { flag: 'wx', mode: 0o600 })
    return true
  } catch { /* someone holds it */ }
  try {
    const pid = Number(readFileSync(path, 'utf8'))
    if (pid === process.pid) {
      utimesSync(path, new Date(), new Date())
      return true
    }
    // An old timestamp means the id now belongs to some other program, after a restart.
    if (Date.now() - statSync(path).mtimeMs < 180_000 && alive(pid)) return false
    rmSync(path, { force: true })
  } catch { /* it changed hands meanwhile */ }
  return false
}
const alive = (pid: number): boolean => {
  try {
    process.kill(pid, 0)
    return true
  } catch (e) {
    return (e as NodeJS.ErrnoException).code === 'EPERM'
  }
}

/** Shows what arrived. Returns the messages it showed. */
export const showNew = async (b: Baton): Promise<Msg[]> => {
  const fresh = newFor(await b.board(), b.me)
  if (!fresh.length || !wanted()) return []
  const names = namesOf(await b.team())
  const show = once('shown', fresh)
  if (show.length) popup(...popupText(show, names))
  return show
}

/** Listens until stopped. Runs inside the MCP server, so it works whenever an AI tool is open. */
export const listen = async (b: Baton, stop: AbortSignal): Promise<void> => {
  const pause = (ms: number): Promise<void> => new Promise((r) => {
    const t = setTimeout(done, ms)
    function done(): void {
      clearTimeout(t)
      stop.removeEventListener('abort', done)
      r()
    }
    stop.addEventListener('abort', done)
  })
  stop.addEventListener('abort', () => {
    if (existsSync(lockPath()) && readFileSync(lockPath(), 'utf8') === String(process.pid)) rmSync(lockPath(), { force: true })
  })
  while (!stop.aborted) {
    try {
      if (!lead()) {
        await pause(5_000)
        continue
      }
      await showNew(b)
      // The timeout is a safety net for a push that got lost.
      if (!stop.aborted) await b.mailbox.jmap.waitForChange(60_000, stop)
    } catch (e) {
      // Signed out for good: stop. Retrying a dead password could get everyone
      // behind the same address locked out.
      if ((e instanceof JmapError && e.type === 'auth') || (e instanceof HubError && [401, 403].includes(e.status))) return
      await pause(10_000)
    }
  }
}

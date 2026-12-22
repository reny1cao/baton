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
import { packageRoot } from './deploy.ts'
import { JmapError } from './jmap.ts'
import { BUNDLE_ID, macApp } from './macapp.ts'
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

// Windows shows a notification under a name and icon it finds in the registry. A
// place of our own there needs no admin rights. Without it, PowerShell's is used.
const REGISTRY = `HKCU:\\Software\\Classes\\AppUserModelId\\${BUNDLE_ID}`
const TOAST = `$ErrorActionPreference = 'Stop'
$id = '${BUNDLE_ID}'
$k = '${REGISTRY}'
try {
  if (-not (Test-Path $k)) { [void](New-Item $k -Force) }
  Set-ItemProperty $k DisplayName 'Baton'
  Set-ItemProperty $k IconUri $env:BATON_ICON
} catch { $id = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\\WindowsPowerShell\\v1.0\\powershell.exe' }
$m = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
$x = $m::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$t = $x.GetElementsByTagName('text')
[void]$t.Item(0).AppendChild($x.CreateTextNode($env:BATON_TITLE))
[void]$t.Item(1).AppendChild($x.CreateTextNode($env:BATON_BODY))
$m::CreateToastNotifier($id).Show([Windows.UI.Notifications.ToastNotification]::new($x))`
const powershell = (script: string, env = {}): boolean =>
  spawnSync('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command', script], { stdio: 'ignore', timeout: 10_000, windowsHide: true, env: { ...process.env, ...env } }).status === 0
/** The copy that stays: on joining, this program still runs from a temporary folder. */
const windowsIcon = (): string => [join(home(), 'app'), packageRoot()].map((d) => join(d, 'assets', 'baton.png')).find((p) => existsSync(p)) ?? ''

/** Undoes what showing notifications left on this computer outside Baton's own folder. */
export const forgetApp = (): void => {
  if (platform() === 'win32') powershell(`Remove-Item '${REGISTRY}' -Recurse`)
}

/** Shows a desktop notification. False when this computer could not. */
export const popup = (title: string, body: string): boolean => {
  // The text comes from other people, so it is passed as data and never as part of a command.
  const run = (cmd: string, args: string[], env = process.env): boolean => spawnSync(cmd, args, { stdio: 'ignore', timeout: 10_000, windowsHide: true, env }).status === 0
  if (platform() === 'darwin') {
    try {
      if (run(macApp(home(), join(packageRoot(), 'assets', 'baton.icns')), [], { ...process.env, BATON_TITLE: title, BATON_BODY: body })) return true
    } catch { /* the app could not be made: send it as Script Editor */ }
    return run('osascript', ['-e', 'on run a', '-e', 'display notification (item 2 of a) with title (item 1 of a)', '-e', 'end run', title, body])
  }
  if (platform() === 'win32') return powershell(TOAST, { BATON_TITLE: title, BATON_BODY: body, BATON_ICON: windowsIcon() })
  return run('notify-send', ['--app-name=Baton', '--', title, body.replace(/&/g, '&amp;').replace(/</g, '&lt;')], desktopEnv())
}
export const POPUP_HELP = platform() === 'darwin' ? 'The first time, macOS asks whether Baton may send notifications: choose Allow. If you saw neither, turn on Baton in System Settings > Notifications, and check that no Focus such as Do Not Disturb is on.'
  : platform() === 'win32' ? 'If you did not see it, turn on Baton in Settings > System > Notifications, and check that Do not disturb is off.'
    : 'If you did not see it, check that notifications are on for this desktop.'

const flat = (s = ''): string => {
  const line = (x: string): string => x.replace(/\s+/g, ' ').trim()
  // Section headings say nothing in one line, unless there is nothing else.
  return line(s.replace(/^#{1,6}\s.*$/gm, '')) || line(s)
}
/** Said only where the words of the message may not say it themselves. */
const outcome = ({ kind, status, verdict, tasks }: Msg['env']): string => {
  if (kind === 'assign') return tasks?.length === 1 ? 'New task' : `${tasks?.length ?? 0} new tasks`
  if (kind === 'claim') return 'Picked up'
  if (verdict) return { approve: 'Approved', request_changes: 'Changes requested', comment: '' }[verdict]
  return (status ?? '').replaceAll('_', ' ').replace(/^./, (c) => c.toUpperCase())
}

/** A message the way a mail app lists it: its subject, and how it begins. */
const asMail = (m: Msg, board: Board): { subject: string; text: string } => {
  const { re, packet, tasks, body } = m.env
  const first = re ? board.byId.get(re)?.env : undefined
  const about = re && (board.tasks.get(re)?.title ?? first?.packet?.title ?? first?.body)
  const subject = flat(about ? `Re: ${about}` : (packet?.title ?? tasks?.map((t) => t.title).join(', ')))
  const says = body ?? packet?.intent ?? packet?.context ?? (tasks?.length === 1 ? tasks[0]?.detail : undefined)
  return { subject: subject.slice(0, 100), text: [outcome(m.env), flat(says)].filter(Boolean).join(': ').slice(0, 200) }
}

/** One notification, however many messages: coming back from holiday must not mean fifty of them. */
export const popupText = (msgs: Msg[], names: Names, board: Board): [title: string, body: string] => {
  const [m] = msgs
  if (m && msgs.length === 1) {
    const { subject, text } = asMail(m, board)
    return subject && text ? [`${names(m.from)}: ${subject}`, text] : [names(m.from), subject || text || 'Ask your AI: "Anything for me?"']
  }
  const people = [...new Set(msgs.map((x) => names(x.from)))]
  const line = (x: Msg): string => {
    const { subject, text } = asMail(x, board)
    return `${names(x.from)}: ${subject || text}`
  }
  return [`${msgs.length} new from ${people.slice(0, 3).join(', ')}${people.length > 3 ? ' and others' : ''}`, msgs.slice(-3).map(line).join('\n')]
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
  const board = await b.board()
  const fresh = newFor(board, b.me)
  if (!fresh.length || !wanted()) return []
  const names = namesOf(await b.team())
  const show = once('shown', fresh)
  if (show.length) popup(...popupText(show, names, board))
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

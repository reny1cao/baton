// The baton command.

import { spawnSync } from 'node:child_process'
import { cpSync, existsSync, mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { homedir, hostname, platform } from 'node:os'
import { join } from 'node:path'
import { createInterface } from 'node:readline/promises'
import { parseArgs } from 'node:util'

import { Baton, UserError } from './baton.ts'
import { waitingFor } from './board.ts'
import { CLIENTS, genericEntry, install, type Launch, type Result, steadyNode, uninstall } from './clients.ts'
import { type Config, forgetPassword, home, loadConfig, loadPassword, NotJoined, saveConfig, savePassword, shellCommand } from './config.ts'
import { deploy, hubSetup, isLoopback, packageRoot, runHub, toUsername } from './deploy.ts'
import { SecretError } from './guard.ts'
import type { Member } from './hub.ts'
import { JmapError } from './jmap.ts'
import { serveMcp, VERSION } from './mcp.ts'
import { forgetApp, hookNotice, popup, POPUP_HELP } from './notice.ts'
import { originFor, reopen } from './origin.ts'
import { projectSlug } from './protocol.ts'
import type { Device } from './stalwart.ts'
import { describe, hubCall, HubClient, HubError, NoSuchPerson } from './team.ts'
import { namesOf, renderProject, renderProjects, renderThread, renderWaiting } from './view.ts'

const HELP = `baton ${VERSION}: your team's AI agents, working together.

Start a team
  baton deploy [--domain team.example.com | --url https://…] [--team NAME] [--owner USER]
  baton invite USER [--name "Alex Kim"] [--role "Backend"] [--knows api,auth] [--admin]
  baton join LINK            Usually pasted as one line from an invite

Every day (your AI tools do this for you)
  baton inbox                What is waiting for you
  baton read ID              A conversation or task
  baton project [NAME]       One project, or all of them
  baton team                 Who is on the team

Settings
  baton profile [--name …] [--role …] [--knows a,b]
  baton notify [on | off]    Tell you when something arrives. Alone, it shows a test
  baton clients [--add ID | --print]   AI tools set up on this computer
  baton device | baton devices [USER] | baton revoke USER [DEVICE]
  baton doctor               Check everything
  baton update               Get the version your team server has
  baton leave                Undo everything on this computer
  baton langmail             General mail tools (Langmail MCP) for this mailbox, over stdio`

// "baton inbox | head" closes our output early. That must not stop a join halfway.
process.stdout.on('error', (e: NodeJS.ErrnoException) => {
  if (e.code !== 'EPIPE') throw e
})
const say = (s = ''): void => console.log(s)
const { positionals, values } = parseArgs({
  allowPositionals: true,
  options: {
    help: { type: 'boolean', short: 'h' }, version: { type: 'boolean', short: 'v' }, yes: { type: 'boolean', short: 'y' },
    dir: { type: 'string' }, domain: { type: 'string' }, url: { type: 'string' }, 'mail-domain': { type: 'string' }, port: { type: 'string' }, team: { type: 'string' },
    owner: { type: 'string' },
    name: { type: 'string' }, role: { type: 'string' }, knows: { type: 'string' }, admin: { type: 'boolean' }, hours: { type: 'string' },
    device: { type: 'string' }, clients: { type: 'string' }, add: { type: 'string' }, print: { type: 'boolean' },
  },
})
const [cmd = '', ...args] = positionals
const list = (s: string | undefined): string[] | undefined => s?.split(',').map((x) => x.trim()).filter(Boolean)
const need = (v: string | undefined, usage: string): string => {
  if (!v) throw new UserError(`Usage: baton ${usage}`)
  return v
}
const number = (s: string | undefined, flag: string, max: number): number | undefined => {
  if (s === undefined) return undefined
  const n = Number(s)
  if (!Number.isFinite(n) || n < 0 || n > max) throw new UserError(`--${flag} must be a number from 0 to ${max}.`)
  return n
}

// The program is copied here on join, so AI tools start it without the network.
const appDir = (): string => join(home(), 'app')
const program = (): string => join(appDir(), 'dist', 'baton.mjs')
const launch = (): Launch => ({
  // A full path: tools opened from the desktop do not see a shell's PATH.
  command: steadyNode(process.execPath), args: [program(), 'mcp'],
  ...(process.env.BATON_HOME ? { env: { BATON_HOME: process.env.BATON_HOME } } : {}),
})
const installSelf = (): void => {
  const root = packageRoot()
  if (root === appDir()) return
  // Built beside the old copy and swapped in, so a tool starting now never finds half a program.
  const next = `${appDir()}.new`
  rmSync(next, { recursive: true, force: true })
  mkdirSync(next, { recursive: true, mode: 0o700 })
  for (const f of ['package.json', 'dist', 'skill', 'assets', 'README.md', 'LICENSE']) if (existsSync(join(root, f))) cpSync(join(root, f), join(next, f), { recursive: true })
  rmSync(appDir(), { recursive: true, force: true })
  renameSync(next, appDir())
}
/** Where a `baton` command can go: a folder on the PATH that this person may write to. */
const commandDirs = (): string[] => {
  const path = (process.env.PATH ?? '').split(':').filter((d) => d && !d.includes('node_modules'))
  const mine = (d: string): boolean => d.startsWith(homedir() + '/') || ['/usr/local/bin', '/opt/homebrew/bin'].includes(d)
  return [join(homedir(), '.local', 'bin'), join(homedir(), 'bin'), ...path].filter((d, i, all) => path.includes(d) && mine(d) && all.indexOf(d) === i)
}
const ourCommand = (dir: string): boolean => {
  try {
    return readFileSync(join(dir, 'baton'), 'utf8').includes(program())
  } catch {
    return false
  }
}
const installCommand = (): void => {
  if (platform() === 'win32' || process.env.BATON_HOME || commandDirs().some(ourCommand)) return
  for (const dir of commandDirs()) {
    if (existsSync(join(dir, 'baton'))) continue
    try {
      mkdirSync(dir, { recursive: true })
      writeFileSync(join(dir, 'baton'), `#!/bin/sh\nexec "${steadyNode(process.execPath)}" "${program()}" "$@"\n`, { mode: 0o755, flag: 'wx' })
      return
    } catch { /* not writable: try the next one */ }
  }
}
const self = (): string =>
  // Windows shells do not read ~ in a command.
  commandDirs().some(ourCommand) ? 'baton' : platform() === 'win32' ? `node "${program()}"` : `node ${program().replace(homedir(), '~')}`
const setUp = (only?: string[]): void => showClients(install(launch(), join(appDir(), 'skill', 'baton'), only))
const showClients = (results: Result[]): void => {
  for (const r of results) say(`  ${r.ok ? '✓' : '✗'} ${r.client.name}${r.ok ? '' : `: ${r.detail}`}`)
  if (!results.length) say(`  No AI tools found. For any MCP client, add:\n${genericEntry(launch())}`)
}

const joinTeam = async (link: string): Promise<void> => {
  const m = /^(https?:\/\/[^#]+)\/join#([\w-]{20,})$/.exec(link.trim().replace(/^['"]+|['"]+$/g, ''))
  if (!m) throw new UserError('That is not an invite link. It looks like https://team.example.com/join#…, and needs quotes in a terminal.')
  const [, url, token] = m as unknown as [string, string, string]
  if (!url.startsWith('https://') && !isLoopback(url)) throw new UserError('This link is not https, so your password could be read on the way. Ask the admin for an https address.')
  const before = existsSync(join(home(), 'config.json')) ? loadConfig() : null
  if (before && before.url !== url) throw new UserError(`This computer is already on ${before.team} (${before.url}). Run "${self()} leave" first.`)

  const device = (values.device ?? hostname().split('.')[0] ?? 'computer').slice(0, 60)
  const j = await hubCall<{ user: string; address: string; password: string; url: string; team: string }>(url, 'POST', '/api/join', { token, device })
  // Save first: the link works once, so nothing after this may lose the password.
  const where = savePassword(j.address, j.password)
  const cfg: Config = { url, team: j.team, user: j.user, address: j.address, device, ...(before?.notify === false ? { notify: false } : {}), ...(before?.allow ? { allow: before.allow } : {}) }
  saveConfig(cfg)
  installSelf()
  installCommand()
  say(`Joined ${j.team} as ${j.address}.`)
  say(`Password for this device: ${where}. It is not in any AI tool's settings.\n`)
  say('AI tools set up:')
  setUp(list(values.clients))
  await new Baton(cfg, j.password).board()
  if (cfg.notify !== false) {
    say()
    testPopup()
  }
  say(`\nRestart those tools, then try: "Who is on my team?" or "Anything for me in Baton?"`)
}

/** The person is looking at the terminal now, so this is the moment to find out that notifications are blocked. */
const testPopup = (): void => {
  if (popup('Baton', 'You will see this when a teammate sends you something.')) say(`You should see a test notification now. ${POPUP_HELP}`)
  else say('This computer cannot show desktop notifications here. Your AI tool will still tell you about new mail.')
}

const doctor = async (): Promise<void> => {
  let bad = 0
  const check = async (what: string, fn: () => Promise<string> | string): Promise<void> => {
    try {
      say(`✓ ${what}: ${await fn()}`)
    } catch (e) {
      bad++
      say(`✗ ${what}: ${(e as Error).message}`)
    }
  }
  const cfg = loadConfig()
  const b = new Baton(cfg)
  await check('Team server', async () => `${(await b.team()).members.length} people on ${cfg.team}`)
  await check('Mailbox', async () => `${(await b.mailbox.sync()).length} messages for ${cfg.address}`)
  await check('Sender check', async () => {
    // Send myself a message that claims to be from someone else, and see that it is caught.
    const { jmap } = b.mailbox
    const [boxes, ids] = await jmap.call([['Mailbox/get', { ids: null }, '0'], ['Identity/get', { ids: null }, '1']])
    const drafts = boxes?.list.find((x: { role: string }) => x.role === 'drafts').id as string
    const subject = `Baton check ${Date.now()}`
    const forged = `someone-else@${b.mailbox.domain}`
    const [made] = await jmap.call([
      ['Email/set', { create: { m: { mailboxIds: { [drafts]: true }, from: [{ email: forged }], to: [{ email: cfg.address }], subject, 'header:Return-Path:asRaw': ` <${forged}>`, bodyStructure: { type: 'text/plain', partId: 't' }, bodyValues: { t: { value: 'Baton checks that forged senders are caught.' } } } } }, '0'],
      ['EmailSubmission/set', { create: { s: { identityId: ids?.list[0].id, emailId: '#m', envelope: { mailFrom: { email: cfg.address }, rcptTo: [{ email: cfg.address }] } } }, onSuccessDestroyEmail: ['#s'] }, '1'],
    ])
    if (made?.notCreated?.m) return 'the server refuses forged senders'
    for (const end = Date.now() + 10_000; Date.now() < end; await new Promise((r) => setTimeout(r, 300))) {
      const hit = (await b.mailbox.sync()).find((m) => m.env.packet?.title === subject)
      if (!hit) continue
      await jmap.call([['Email/set', { destroy: [hit.eid] }, '0']])
      if (hit.from === 'someone-else') throw new Error('a forged sender was believed. Run baton deploy again on the server.')
      return 'forged senders are caught'
    }
    throw new Error('the test message did not arrive')
  })
  await check('Program', () => (existsSync(program()) ? appDir() : (() => { throw new Error('missing. Run the join command again with a new invite.') })()))
  await check('AI tools', () => {
    const on = CLIENTS.filter((c) => c.found())
    if (!on.length) throw new Error('none found on this computer')
    return on.map((c) => c.name).join(', ')
  })
  if (cfg.notify === false) say(`  Notifications are off. Turn them on with: ${self()} notify on`)
  else testPopup()
  if (bad) process.exitCode = 1
}

const confirm = async (q: string): Promise<boolean> => {
  if (values.yes) return true
  if (!process.stdin.isTTY) return false
  const rl = createInterface({ input: process.stdin, output: process.stdout })
  const a = await rl.question(`${q} [y/N] `)
  rl.close()
  return /^y(es)?$/i.test(a.trim())
}

/** PowerShell prefers npx.ps1 to npx.cmd, and a new Windows refuses to run it. */
const onWindows = (command: string): string => `\n\nThe same for Windows:\n\n  ${command.replace(/^npx /, 'npx.cmd ')}`

const commands: Record<string, () => Promise<void> | void> = {
  mcp: serveMcp,
  hub: runHub,
  'hub-setup': () => hubSetup(args[0] ?? '', ...args.slice(1)),
  doctor,
  join: () => joinTeam(need(args[0], "join 'LINK'")),
  deploy: async () => {
    const port = number(values.port, 'port', 65_535) ?? 7460
    const command = await deploy({
      dir: values.dir ?? join(homedir(), 'baton-server'), port,
      ...(values.team ? { team: values.team } : {}), ...(values.owner ? { owner: toUsername(values.owner) } : {}),
      ...(values.name ? { ownerName: values.name } : {}), ...(values.domain ? { domain: values.domain } : {}), ...(values.url ? { url: values.url } : {}), ...(values['mail-domain'] ? { mailDomain: values['mail-domain'] } : {}),
    }, (s) => say(`· ${s}`))
    say('\nThe team server is running.')
    if (!values.domain && (!values.url || isLoopback(values.url)) && (!command || isLoopback(command.split(' ')[2] ?? ''))) say('Only this computer can reach it for now. To let the team in, run deploy again with --domain or --url (see the README).')
    if (!command) return say('People, mail and settings were kept. Everyone can get this version with: baton update')
    say(`\nJoin from your computer by pasting this. It works once, for 48 hours:\n\n  ${command}\n\nThen invite people with: baton invite alex --name "Alex Kim" --knows api,auth`)
  },
  invite: async () => {
    const b = new Baton()
    const r = await b.hub.call<{ command: string; hours: number }>('POST', '/api/invites', {
      user: toUsername(need(args[0], 'invite USER [--name "Alex Kim"] [--role …] [--knows a,b]')), ...(values.name ? { name: values.name } : {}), ...(values.role ? { role: values.role } : {}),
      ...(values.knows ? { knows: list(values.knows) } : {}), ...(values.admin ? { admin: true } : {}), ...(values.hours ? { hours: number(values.hours, 'hours', 720) } : {}),
    })
    say(`Send this to them privately. It works once, for ${r.hours} hours:\n\n  ${r.command}${onWindows(r.command)}`)
  },
  device: async () => {
    const b = new Baton()
    const r = await b.hub.call<{ command: string }>('POST', '/api/invites', { user: b.me })
    say(`Paste this on your other computer:\n\n  ${r.command}${onWindows(r.command)}`)
  },
  team: async () => {
    const t = await new Baton().team()
    say(`${t.team}\n${t.members.map((m) => `- ${describe(m)}${m.admin ? ' [admin]' : ''}`).join('\n')}`)
  },
  profile: async () => {
    const change = { ...(values.name ? { name: values.name } : {}), ...(values.role !== undefined ? { role: values.role } : {}), ...(values.knows !== undefined ? { knows: list(values.knows) } : {}) }
    const b = new Baton()
    say(describe(Object.keys(change).length ? await b.hub.call<Member>('PATCH', '/api/me', change) : await b.person(b.me)))
  },
  inbox: async () => {
    const b = new Baton()
    const board = await b.board()
    say(renderWaiting(waitingFor(board, b.me), namesOf(await b.team())))
  },
  read: async () => {
    const b = new Baton()
    const { board } = await b.find(need(args[0], 'read ID'))
    say(renderThread(board, args[0] as string, namesOf(await b.team())))
    const o = originFor(args[0] as string, board)
    if (o) say(`\nReopen the session this is about:\n  ${reopen(o)}`)
  },
  project: async () => {
    const b = new Baton()
    const board = await b.board()
    const p = args[0] ? board.projects.get(projectSlug(args.join(' '))) : undefined
    if (args[0] && !p) throw new UserError(`No project "${args.join(' ')}".\n${renderProjects(board)}`)
    say(p ? renderProject(p, board, await b.team()) : renderProjects(board))
  },
  notify: () => {
    const cfg = loadConfig()
    if (args[0] && !['on', 'off'].includes(args[0])) throw new UserError('Usage: baton notify [on | off]')
    if (args[0]) saveConfig({ ...cfg, notify: args[0] === 'on' })
    if (args[0] === 'off') return say('Off. New mail still waits in your inbox.')
    if (!args[0] && cfg.notify === false) return say(`Off. Turn it on with: ${self()} notify on`)
    testPopup()
  },
  // Runs inside Claude Code each time the user sends a message. It must never get in their way.
  notice: () => {
    try {
      const n = hookNotice()
      if (n) say(n)
    } catch { /* say nothing */ }
  },
  clients: () => {
    loadConfig()
    if (values.print) return say(genericEntry(launch()))
    if (values.add) {
      const ids = list(values.add) ?? []
      const wrong = ids.filter((i) => !CLIENTS.some((c) => c.id === i))
      if (wrong.length) throw new UserError(`Unknown: ${wrong.join(', ')}. Known: ${CLIENTS.map((c) => c.id).join(', ')}. For anything else: baton clients --print`)
      return setUp(ids)
    }
    setUp()
  },
  devices: async () => {
    const b = new Baton()
    const who = args[0] ? (await b.person(args[0])).user : b.me
    const { devices } = await b.hub.call<{ devices: Device[] }>('GET', `/api/members/${who}/devices`)
    say(devices.map((d) => `- ${d.name} (${d.id}), added ${d.createdAt.slice(0, 10)}`).join('\n') || 'No devices.')
  },
  revoke: async () => {
    const b = new Baton()
    const who = (await b.person(need(args[0], 'revoke USER [DEVICE-ID]'))).user
    if (!args[1] && !(await confirm(`Remove ${who} from the team and sign out all their devices? Their mail stays on the server.`))) return say('Nothing changed. Add --yes to do it without asking.')
    const r = await b.hub.call<{ revoked: number }>('DELETE', `/api/members/${who}${args[1] ? `/devices/${encodeURIComponent(args[1])}` : ''}`)
    say(`Signed out ${r.revoked} device(s).`)
  },
  leave: async () => {
    const cfg = loadConfig()
    if (!(await confirm(`Remove Baton and this device's access to ${cfg.team}?`))) return say('Nothing changed. Add --yes to do it without asking.')
    try {
      const hub = new HubClient(cfg, loadPassword(cfg.address))
      const { devices } = await hub.call<{ devices: Device[] }>('GET', `/api/members/${cfg.user}/devices`)
      const mine = devices.filter((d) => d.name === cfg.device)
      if (mine.length === 1) await hub.call('DELETE', `/api/members/${cfg.user}/devices/${encodeURIComponent(mine[0]?.id as string)}`)
      else if (mine.length) say(`Several devices are called ${cfg.device}, so ask an admin to revoke this one.`)
    } catch (e) {
      say(`The server did not confirm: ${(e as Error).message} Ask an admin to revoke this device.`)
    }
    showClients(uninstall())
    forgetApp()
    forgetPassword(cfg.address)
    for (const d of commandDirs().filter(ourCommand)) rmSync(join(d, 'baton'), { force: true })
    rmSync(home(), { recursive: true, force: true })
    say('Removed from this computer. Your mail is still on the team server.')
  },
  update: async () => {
    loadConfig()
    if (packageRoot() === appDir()) {
      // Runs the new version, which then copies itself into place.
      const { program } = await new Baton().hub.call<{ program: string }>('GET', '/api/team')
      const [npx, rest, shell] = shellCommand('npx', ['-y', `${loadConfig().url}/${program}`, 'update'])
      process.exitCode = spawnSync(npx, rest, { stdio: 'inherit', ...shell }).status ?? 1
      return
    }
    installSelf()
    say(`Baton ${VERSION}. AI tools set up:`)
    setUp()
    say('Restart them to use it.')
  },
  langmail: () => {
    const cfg = loadConfig()
    // Starts Langmail with the saved password, so it is in no settings file. It
    // may not send by itself: sending goes through Baton's checks.
    const [npx, rest, shell] = shellCommand('npx', ['-y', 'langmail-mcp@3.1.0'])
    const r = spawnSync(npx, rest, {
      stdio: 'inherit', ...shell,
      env: { ...process.env, STALWART_URL: cfg.url, STALWART_USERNAME: cfg.address, STALWART_PASSWORD: loadPassword(cfg.address), MCP_ACCESS: 'no-send' },
    })
    process.exitCode = r.status ?? 1
  },
}

try {
  if (values.version) say(VERSION)
  else if (values.help || !cmd) say(HELP)
  else if (!commands[cmd]) throw new UserError(`Unknown command "${cmd}".\n\n${HELP}`)
  else await commands[cmd]()
} catch (e) {
  const known = [UserError, SecretError, NotJoined, NoSuchPerson, HubError, JmapError].some((k) => e instanceof k)
  console.error(known || !process.env.DEBUG ? (e as Error).message : e)
  process.exitCode = 1
}

// What this computer knows: which team and who I am. The password is kept apart
// from it, in the system keychain where there is one.

import { execFileSync } from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { homedir, platform } from 'node:os'
import { dirname, join } from 'node:path'

export const home = (): string => process.env.BATON_HOME ?? join(homedir(), '.baton')

export interface Config {
  url: string; team: string; user: string; address: string; device: string
  /** false: no desktop notifications and no mention of new mail in the chat. */
  notify?: boolean
  /** Regular expressions the secret check lets through, for false alarms. */
  allow?: string[]
}
export const readJson = <T>(path: string, fallback: T): T => {
  try {
    return JSON.parse(readFileSync(path, 'utf8')) as T
  } catch (e) {
    if ((e as NodeJS.ErrnoException).code === 'ENOENT') return fallback
    throw new Error(`${path} is damaged: ${(e as Error).message}`)
  }
}

export const writePrivate = (path: string, content: string): void => {
  mkdirSync(dirname(path), { recursive: true, mode: 0o700 })
  const tmp = `${path}.${process.pid}.tmp`
  writeFileSync(tmp, content, { mode: 0o600 })
  chmodSync(tmp, 0o600)
  renameSync(tmp, path)
}

export class NotJoined extends Error {
  constructor() {
    super('This computer has not joined a team. Paste the join command from your invite in a terminal.')
  }
}

export const loadConfig = (): Config => {
  const c = readJson<Config | null>(join(home(), 'config.json'), null)
  if (!c) throw new NotJoined()
  return c
}
export const saveConfig = (c: Config): void => writePrivate(join(home(), 'config.json'), `${JSON.stringify(c, null, 2)}\n`)

/**
 * Some AI tools start MCP servers without the variables that lead to the Linux
 * desktop, so the keyring and notifications would fail. The address is a
 * standard one, so put it back.
 */
export const desktopEnv = (): NodeJS.ProcessEnv => {
  const dir = process.env.XDG_RUNTIME_DIR ?? `/run/user/${process.getuid?.() ?? 0}`
  const bus = process.env.DBUS_SESSION_BUS_ADDRESS ?? (existsSync(join(dir, 'bus')) ? `unix:path=${join(dir, 'bus')}` : undefined)
  return { ...process.env, XDG_RUNTIME_DIR: dir, ...(bus ? { DBUS_SESSION_BUS_ADDRESS: bus } : {}) }
}

/**
 * How to start npm, npx or claude. On Windows those are scripts that only a shell
 * can start, and a shell splits a path like C:\Program Files at the space.
 */
export const shellCommand = (cmd: string, args: string[], os: string = platform()): [cmd: string, args: string[], shell: { shell: boolean }] =>
  os === 'win32' ? [[cmd, ...args].map((a) => (/^[\w.:/\\@=-]+$/.test(a) ? a : `"${a}"`)).join(' '), [], { shell: true }] : [cmd, args, { shell: false }]

// ---- Password ---------------------------------------------------------------

const SERVICE = 'baton'
const file = (): string => join(home(), 'password')
const run = (cmd: string, args: string[], input?: string): string =>
  execFileSync(cmd, args, { input: input ?? '', encoding: 'utf8', stdio: ['pipe', 'pipe', 'ignore'], timeout: 10_000, env: platform() === 'linux' ? desktopEnv() : process.env })

/** Saves the password and says where it went. */
export const savePassword = (account: string, password: string): string => {
  if (process.env.BATON_PASSWORD_STORE !== 'file') {
    try {
      // The password goes in through stdin: arguments show in the process list.
      if (platform() === 'darwin') {
        run('security', ['-i'], `add-generic-password -U -s ${SERVICE} -a "${account}" -w "${password}"\n`)
        if (run('security', ['find-generic-password', '-s', SERVICE, '-a', account, '-w']).trim() === password) {
          rmSync(file(), { force: true })
          return 'the macOS keychain'
        }
      } else if (platform() === 'linux' && (process.env.DISPLAY || process.env.WAYLAND_DISPLAY)) {
        run('secret-tool', ['store', `--label=Baton (${account})`, 'service', SERVICE, 'account', account], password)
        if (run('secret-tool', ['lookup', 'service', SERVICE, 'account', account]).trim() === password) {
          rmSync(file(), { force: true })
          return 'your system keyring'
        }
      }
    } catch { /* no keychain here: use the file */ }
  }
  writePrivate(file(), password)
  return `${file()} (readable only by you)`
}

export const loadPassword = (account: string): string => {
  if (existsSync(file())) return readFileSync(file(), 'utf8').trim()
  try {
    if (platform() === 'darwin') return run('security', ['find-generic-password', '-s', SERVICE, '-a', account, '-w']).trim()
    if (platform() === 'linux') return run('secret-tool', ['lookup', 'service', SERVICE, 'account', account]).trim()
  } catch { /* fall through */ }
  throw new Error('The password for this device is missing. Ask an admin for a new invite.')
}

export const forgetPassword = (account: string): void => {
  rmSync(file(), { force: true })
  try {
    if (platform() === 'darwin') run('security', ['delete-generic-password', '-s', SERVICE, '-a', account])
    if (platform() === 'linux') run('secret-tool', ['clear', 'service', SERVICE, 'account', account])
  } catch { /* was not there */ }
}

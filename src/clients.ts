// Finds the AI tools on this computer and adds Baton to each: one MCP entry, one
// skill and, in Claude Code, a hook that mentions new mail. Touches nothing else,
// keeps a backup, and can undo itself.

import { execFileSync } from 'node:child_process'
import { copyFileSync, cpSync, existsSync, mkdirSync, readFileSync, renameSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { homedir, platform } from 'node:os'
import { delimiter, dirname, join } from 'node:path'

import { applyEdits, modify, parse, type ParseError } from 'jsonc-parser'

import { shellCommand } from './config.ts'

export const SERVER = 'baton'
export interface Launch { command: string; args: string[]; env?: Record<string, string> }

interface Client {
  id: string
  name: string
  found: () => boolean
  /** Config files to write. The first is the main one; others only if they already exist. */
  configs: () => string[]
  format: { type: 'json'; at: string; entry: (l: Launch) => object } | { type: 'codex' }
  /** Folder that holds skills, when the client reads them. */
  skills?: () => string
}

/** Homebrew removes a version's folder when it upgrades Node. Its opt folder always leads to the current one. */
export const steadyNode = (path: string): string => {
  const m = /^(.+)\/Cellar\/(node(?:@\d+)?)\/[^/]+\/bin\/node$/.exec(path)
  const steady = m && join(m[1] as string, 'opt', m[2] as string, 'bin', 'node')
  return steady && existsSync(steady) ? steady : path
}

const h = (...p: string[]): string => join(homedir(), ...p)
const appData = (...p: string[]): string =>
  platform() === 'darwin' ? h('Library', 'Application Support', ...p)
    : platform() === 'win32' ? join(process.env.APPDATA ?? h('AppData', 'Roaming'), ...p)
      : join(process.env.XDG_CONFIG_HOME ?? h('.config'), ...p)
const onPath = (cmd: string): boolean =>
  (process.env.PATH ?? '').split(delimiter).some((d) => ['', '.cmd', '.exe'].some((x) => existsSync(join(d, cmd + x))))
const plain = (l: Launch): object => ({ command: l.command, args: l.args, ...(l.env ? { env: l.env } : {}) })
const typed = (l: Launch): object => ({ type: 'stdio', ...plain(l) })
const servers = { type: 'json', at: 'mcpServers', entry: plain } as const
const claudeHome = (): string => process.env.CLAUDE_CONFIG_DIR ?? h('.claude')
const codexHome = (): string => process.env.CODEX_HOME ?? h('.codex')

export const CLIENTS: Client[] = [
  {
    id: 'claude-code', name: 'Claude Code', found: () => onPath('claude') || existsSync(h('.claude.json')),
    configs: () => [process.env.CLAUDE_CONFIG_DIR ? join(process.env.CLAUDE_CONFIG_DIR, '.claude.json') : h('.claude.json')],
    format: { type: 'json', at: 'mcpServers', entry: typed }, skills: () => join(claudeHome(), 'skills'),
  },
  { id: 'codex', name: 'Codex', found: () => onPath('codex') || existsSync(codexHome()), configs: () => [join(codexHome(), 'config.toml')], format: { type: 'codex' }, skills: () => h('.agents', 'skills') },
  { id: 'cursor', name: 'Cursor', found: () => existsSync(h('.cursor')) || onPath('cursor-agent'), configs: () => [h('.cursor', 'mcp.json')], format: servers, skills: () => h('.cursor', 'skills') },
  {
    id: 'antigravity', name: 'Antigravity', found: () => existsSync(h('.gemini', 'antigravity')) || existsSync(h('.gemini', 'config')) || existsSync(h('.gemini', 'antigravity-cli')) || existsSync(h('.antigravity')) || onPath('agy') || onPath('antigravity'),
    // The first is the current location, the second the one early versions used.
    configs: () => [h('.gemini', 'config', 'mcp_config.json'), h('.gemini', 'antigravity', 'mcp_config.json')], format: servers, skills: () => h('.gemini', 'skills'),
  },
  { id: 'gemini', name: 'Gemini CLI', found: () => onPath('gemini') || existsSync(h('.gemini', 'settings.json')), configs: () => [h('.gemini', 'settings.json')], format: servers, skills: () => h('.gemini', 'skills') },
  { id: 'vscode', name: 'VS Code', found: () => existsSync(appData('Code', 'User')), configs: () => [appData('Code', 'User', 'mcp.json')], format: { type: 'json', at: 'servers', entry: typed } },
  { id: 'windsurf', name: 'Windsurf', found: () => existsSync(h('.codeium', 'windsurf')), configs: () => [h('.codeium', 'windsurf', 'mcp_config.json')], format: servers, skills: () => h('.codeium', 'windsurf', 'skills') },
  { id: 'claude-desktop', name: 'Claude Desktop', found: () => existsSync(appData('Claude')), configs: () => [appData('Claude', 'claude_desktop_config.json')], format: servers },
  {
    id: 'opencode', name: 'OpenCode', found: () => onPath('opencode') || existsSync(h('.config', 'opencode')), configs: () => [h('.config', 'opencode', 'opencode.json')],
    format: { type: 'json', at: 'mcp', entry: (l) => ({ type: 'local', command: [l.command, ...l.args], enabled: true, ...(l.env ? { environment: l.env } : {}) }) }, skills: () => h('.agents', 'skills'),
  },
]

const readText = (path: string): string => (existsSync(path) ? readFileSync(path, 'utf8') : '')

/** Keeps the first backup: it is the file as it was before Baton. */
const save = (path: string, content: string): void => {
  mkdirSync(dirname(path), { recursive: true })
  const mode = existsSync(path) ? statSync(path).mode & 0o777 : 0o600
  if (existsSync(path) && !existsSync(`${path}.before-baton`)) copyFileSync(path, `${path}.before-baton`)
  const tmp = `${path}.baton-${process.pid}`
  writeFileSync(tmp, content, { mode })
  renameSync(tmp, path)
}

/** Sets or removes one key in a JSON file, keeping comments, order and spacing. */
export const editJson = (text: string, at: (string | number)[], value: unknown): string => {
  const errors: ParseError[] = []
  if (text.trim()) parse(text, errors, { allowTrailingComma: true })
  if (errors.length) throw new Error('it is not valid JSON, so it was left alone')
  const tab = /^\t/m.test(text)
  const edits = modify(text.trim() ? text : '{}', at, value, { formattingOptions: { insertSpaces: !tab, tabSize: 2 } })
  return applyEdits(text.trim() ? text : '{}', edits)
}

const TOML_TABLE = new RegExp(`^\\[mcp_servers\\.(?:${SERVER}|"${SERVER}")(?:\\.[^\\]]+)?\\][^\\n]*\\n(?:(?!\\s*\\[).*(?:\\n|$))*`, 'gm')
export const editCodex = (text: string, l: Launch | null): string => {
  const rest = text.replace(TOML_TABLE, '').replace(/\n{3,}/g, '\n\n').trimEnd()
  if (!l) return rest ? `${rest}\n` : ''
  const q = (s: string): string => JSON.stringify(s)
  const env = l.env ? `\n[mcp_servers.${SERVER}.env]\n${Object.entries(l.env).map(([k, v]) => `${k} = ${q(v)}`).join('\n')}\n` : ''
  return `${rest ? `${rest}\n\n` : ''}[mcp_servers.${SERVER}]\ncommand = ${q(l.command)}\nargs = [${l.args.map(q).join(', ')}]\n${env}`
}

/**
 * Adds or removes the Claude Code hook that runs `baton notice` when the user
 * sends a message. Other hooks stay as they are.
 */
export const editHook = (text: string, l: Launch | null, os: string = platform()): string => {
  const at = ['hooks', 'UserPromptSubmit']
  const all = (parse(text || '{}', [], { allowTrailingComma: true }) as { hooks?: { UserPromptSubmit?: unknown[] } } | undefined)?.hooks?.UserPromptSubmit ?? []
  const ours = all.map((h, i) => (/baton\.mjs\W+notice/.test(JSON.stringify(h)) ? i : -1)).filter((i) => i >= 0)
  const env = Object.entries(l?.env ?? {}).map(([k, v]) => `${k}="${v}" `).join('')
  // On Windows a hook runs in Git Bash, or in PowerShell where that is missing, and no line suits both. With args there is no shell.
  const run = os === 'win32' && !env ? { command: l?.command, args: [l?.args[0], 'notice'] } : { command: `${env}"${l?.command}" "${l?.args[0]}" notice` }
  const hook = l && { hooks: [{ type: 'command', ...run, timeout: 5 }] }
  if (hook && ours.length === 1 && JSON.stringify(all[ours[0] as number]) === JSON.stringify(hook)) return text
  let out = text
  for (const i of ours.reverse()) out = editJson(out, [...at, i], undefined)
  if (hook) return editJson(out, [...at, all.length - ours.length], hook)
  // Leave no empty shells behind.
  const left = (parse(out || '{}', [], { allowTrailingComma: true }) as { hooks?: Record<string, unknown[]> } | undefined)?.hooks
  if (ours.length && left?.UserPromptSubmit?.length === 0) out = editJson(out, Object.keys(left).length === 1 ? ['hooks'] : at, undefined)
  return out
}
const applyHook = (l: Launch | null): void => {
  const path = join(claudeHome(), 'settings.json')
  const text = readText(path)
  const next = text || l ? editHook(text, l) : text
  if (next !== text) save(path, next)
}

const apply = (c: Client, path: string, l: Launch | null): void => {
  const text = readText(path)
  if (!text && !l) return
  if (c.id === 'claude-code' && onPath('claude')) {
    // Running sessions write this file too, so let Claude Code's own command edit it.
    if (text && !existsSync(`${path}.before-baton`)) copyFileSync(path, `${path}.before-baton`)
    const claude = (...args: string[]): void => {
      const [cmd, rest, shell] = shellCommand('claude', ['mcp', ...args])
      execFileSync(cmd, rest, { stdio: ['ignore', 'pipe', 'pipe'], timeout: 30_000, ...shell })
    }
    try {
      claude('remove', '--scope', 'user', SERVER)
    } catch { /* was not there */ }
    if (l) claude('add', '--scope', 'user', SERVER, ...Object.entries(l.env ?? {}).flatMap(([k, v]) => ['--env', `${k}=${v}`]), '--', l.command, ...l.args)
    return
  }
  const next = c.format.type === 'codex' ? editCodex(text, l) : editJson(text, [c.format.at, SERVER], l ? c.format.entry(l) : undefined)
  if (next !== text) save(path, next)
}

/** True for a skill folder this program wrote. */
const isOurs = (dir: string): boolean => readText(join(dir, 'SKILL.md')).includes('written-by: baton-team')

export interface Result { client: Client; ok: boolean; detail: string }

export const install = (l: Launch, skillDir: string, only?: string[]): Result[] =>
  CLIENTS.filter((c) => (only ? only.includes(c.id) : c.found())).map((client) => {
    try {
      const [main, ...older] = client.configs() as [string, ...string[]]
      apply(client, main, l)
      for (const p of older) if (existsSync(p)) apply(client, p, l)
      if (client.id === 'claude-code') applyHook(l)
      if (client.skills) {
        const to = join(client.skills(), SERVER)
        if (existsSync(to) && !isOurs(to)) throw new Error(`${to} is a different skill with the same name, so it was left alone`)
        rmSync(to, { recursive: true, force: true })
        cpSync(skillDir, to, { recursive: true })
      }
      return { client, ok: true, detail: main }
    } catch (e) {
      return { client, ok: false, detail: (e as Error).message }
    }
  })

export const uninstall = (): Result[] =>
  CLIENTS.filter((c) => c.configs().some((p) => readText(p).includes(SERVER)) || (c.skills && isOurs(join(c.skills(), SERVER)))).map((client) => {
    try {
      for (const p of client.configs()) apply(client, p, null)
      if (client.id === 'claude-code') applyHook(null)
      if (client.skills && isOurs(join(client.skills(), SERVER))) rmSync(join(client.skills(), SERVER), { recursive: true, force: true })
      return { client, ok: true, detail: 'removed' }
    } catch (e) {
      return { client, ok: false, detail: (e as Error).message }
    }
  })

/** For any other MCP client. */
export const genericEntry = (l: Launch): string => JSON.stringify({ mcpServers: { [SERVER]: plain(l) } }, null, 2)

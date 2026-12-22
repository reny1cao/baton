// A teammate's first minutes: paste the line from the invite, and use what it set
// up. The team server is a stand-in, so this runs where Docker cannot, on Windows.

import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import { platform, tmpdir } from 'node:os'
import { basename, delimiter, dirname, join } from 'node:path'
import { after, before, test } from 'node:test'

import { Client } from '@modelcontextprotocol/client'
import { StdioClientTransport } from '@modelcontextprotocol/client/stdio'

import { shellCommand } from '../../src/config.ts'

const windows = platform() === 'win32'
const root = mkdtempSync(join(tmpdir(), 'baton-join-'))
// A name with a space, and not in Latin letters: both are common.
const home = join(root, 'Li 雷')
const bin = join(root, 'bin')
for (const d of ['.cursor', '.codex', '.claude', 'work']) mkdirSync(join(home, d), { recursive: true })
mkdirSync(bin)
writeFileSync(join(home, '.claude.json'), '{}\n')
if (!windows) {
  // Real notifications only where nothing else can test them.
  for (const tool of ['notify-send', 'osascript', 'osacompile']) {
    writeFileSync(join(bin, tool), tool === 'osacompile' ? '#!/bin/sh\nexit 1\n' : '#!/bin/sh\nexit 0\n')
    chmodSync(join(bin, tool), 0o755)
  }
}
const env: Record<string, string> = {
  ...(windows ? process.env as Record<string, string> : { PATH: [bin, dirname(process.execPath), '/usr/bin', '/bin'].join(delimiter), BATON_PASSWORD_STORE: 'file', npm_config_cache: join(root, 'npm') }),
  HOME: home, USERPROFILE: home, APPDATA: join(home, 'AppData', 'Roaming'),
  // npm's own checks wait half a minute where its registry cannot be reached.
  npm_config_audit: 'false', npm_config_update_notifier: 'false',
}
const at = '2026-01-01T00:00:00.000Z'
const handoff = { v: 1, id: 'h-aaaaaaaa', kind: 'handoff', at, from: 'alex', to: ['lei'], thread: 'h-aaaaaaaa', packet: { title: '登录页改版', intent: 'Only the phone layout is left.' } }
const email = {
  id: 'e1', receivedAt: at, keywords: {}, mailboxIds: { in: true }, subject: 'x', from: null, messageId: null, inReplyTo: null, references: null,
  headers: [{ name: 'Return-Path', value: '<alex@team.internal>' }], textBody: [], bodyValues: { d: { value: JSON.stringify(handoff) } },
  attachments: [{ partId: 'd', blobId: 'b', name: 'baton.json', type: 'text/x-baton', size: 1, disposition: 'attachment' }],
}
const answers: Record<string, (a: { ids?: string[]; position?: number }) => object> = {
  'Mailbox/get': () => ({ list: [{ id: 'd', role: 'drafts' }, { id: 's', role: 'sent' }, { id: 'in', role: 'inbox' }] }),
  'Identity/get': () => ({ list: [{ id: 'i', email: 'lei@team.internal' }] }),
  'Email/get': (a) => ({ state: '1', list: a.ids?.length ? [email] : [], notFound: [] }),
  'Email/query': (a) => ({ ids: a.position ? [] : ['e1'] }),
  'Email/changes': () => ({ created: [], updated: [], destroyed: [], newState: '1', hasMoreChanges: false }),
}
let tarball = ''
let url = ''
const server = createServer(async (req, res) => {
  const path = (req.url ?? '').split('?')[0] ?? ''
  let body = ''
  for await (const c of req) body += String(c)
  const json = (x: object): void => void res.setHeader('content-type', 'application/json').end(JSON.stringify(x))
  if (path === `/${basename(tarball)}`) res.end(readFileSync(tarball))
  else if (path === '/api/join') json({ user: 'lei', address: 'lei@team.internal', password: 'secret-of-lei', url, team: 'Team' })
  else if (path === '/api/team') json({ team: 'Team', domain: 'team.internal', members: ['Alex', 'Lei'].map((name) => ({ user: name.toLowerCase(), name, knows: [] })) })
  else if (path === '/jmap/session') json({ username: 'lei', accounts: { a: {} }, apiUrl: `${url}/jmap`, uploadUrl: `${url}/up`, downloadUrl: `${url}/down`, eventSourceUrl: `${url}/events` })
  else if (path === '/jmap') json({ methodResponses: (JSON.parse(body).methodCalls as [string, object, string][]).map(([m, a, id]) => [m, answers[m]?.(a) ?? {}, id]) })
  else if (path === '/events') res.writeHead(200, { 'content-type': 'text/event-stream' }).write(': hello\n\n')
  else res.writeHead(404).end('{}')
})

before(async () => {
  const [npm, args, shell] = shellCommand('npm', ['pack', '--ignore-scripts', '--silent', '--pack-destination', root])
  execFileSync(npm, args, { stdio: ['ignore', 'ignore', 'inherit'], ...shell })
  tarball = join(root, readdirSync(root).find((f) => f.endsWith('.tgz')) as string)
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', r))
  url = `http://127.0.0.1:${(server.address() as AddressInfo).port}`
})
after(() => {
  server.closeAllConnections()
  server.close()
  rmSync(root, { recursive: true, force: true, maxRetries: 5 })
})

/** Runs without blocking, because the stand-in server lives in this process. */
const run = async (cmd: string, args: string[], extra: Record<string, string> = {}, verbatim = false): Promise<{ out: string; code: number | null }> => {
  const { spawn } = await import('node:child_process')
  const p = spawn(cmd, args, { cwd: join(home, 'work'), env: { ...env, ...extra }, stdio: ['ignore', 'pipe', 'pipe'], windowsVerbatimArguments: verbatim, timeout: 120_000 })
  let out = ''
  for (const s of [p.stdout, p.stderr]) s.on('data', (d) => { out += String(d) })
  return { code: await new Promise((r) => p.on('close', r)), out }
}
const settings = (...p: string[]): any => JSON.parse(readFileSync(join(home, ...p), 'utf8'))
const registry = (): string => spawnSync('reg', ['query', 'HKCU\\Software\\Classes\\AppUserModelId\\io.github.reny1cao.baton'], { encoding: 'utf8' }).stdout ?? ''
const line = (npx: string): string => `${npx} -y ${url}/${basename(tarball)} join '${url}/join#${'x'.repeat(24)}'`
const baton = (...args: string[]): Promise<{ out: string; code: number | null }> => run(process.execPath, [join(home, '.baton', 'app', 'dist', 'baton.mjs'), ...args])

test('the line from an invite works when pasted', async () => {
  const shells: [string, string[], boolean?][] = windows
    ? [['powershell.exe', ['-NoProfile', '-ExecutionPolicy', 'Restricted', '-Command', line('npx.cmd')]], ['cmd.exe', ['/d', '/s', '/c', `"${line('npx.cmd')}"`], true]]
    : [['/bin/sh', ['-c', line('npx')]]]
  for (const [cmd, args, verbatim] of shells) {
    const r = await run(cmd, args, {}, verbatim)
    assert.equal(r.code, 0, `${cmd}: ${r.out}`)
    for (const s of ['Joined Team as lei@team.internal', '✓ Claude Code', '✓ Cursor', '✓ Codex', 'You should see a test notification']) assert.ok(r.out.includes(s), `${cmd}: ${s}\n${r.out}`)
  }
  if (windows) assert.match(registry(), /DisplayName\s+REG_SZ\s+Baton[\s\S]*IconUri\s+REG_SZ\s+.*\.baton\\app\\assets\\baton\.png/)
})

test('an AI tool can start Baton and read what is waiting', async () => {
  const { command, args } = settings('.cursor', 'mcp.json').mcpServers.baton as { command: string; args: string[] }
  const client = new Client({ name: 'cursor', version: '1' })
  await client.connect(new StdioClientTransport({ command, args, cwd: join(home, 'work'), env }))
  const r = await client.callTool({ name: 'inbox', arguments: {} })
  assert.match(JSON.stringify(r), /登录页改版/)
  await client.close()
})

test('Claude Code has the same program, and its hook mentions the new mail', async () => {
  const entry = settings('.claude.json').mcpServers.baton as { command: string; args: string[] }
  assert.ok(existsSync(entry.command) && existsSync(entry.args[0] as string), JSON.stringify(entry))
  const [hook] = settings('.claude', 'settings.json').hooks.UserPromptSubmit[0].hooks as { command: string; args?: string[] }[]
  assert.equal(Boolean(hook?.args), windows)
  rmSync(join(home, '.baton', 'told.json'), { force: true })
  const as = { CLAUDE_CODE_ENTRYPOINT: 'cli' }
  const r = hook?.args ? await run(hook.command, hook.args, as) : await run('/bin/sh', ['-c', hook?.command ?? ''], as)
  assert.match(r.out, /^New in Baton for the user: 1 handoff from alex\./)
})

test('Claude Code itself can start it', { skip: !process.env.BATON_TEST_CLAUDE && 'set BATON_TEST_CLAUDE where Claude Code is installed' }, async () => {
  // It starts nothing in a folder the person has not trusted yet, so answer that question for them.
  const path = join(home, '.claude.json')
  const work = join(home, 'work')
  const trusted = [work, realpathSync.native(work)].flatMap((d) => [d, d.replaceAll('\\', '/')]).map((d) => [d, { hasTrustDialogAccepted: true }])
  const now = settings('.claude.json')
  writeFileSync(path, JSON.stringify({ ...now, projects: { ...now.projects, ...Object.fromEntries(trusted) } }))
  const [cmd, args, { shell }] = shellCommand('claude', ['mcp', 'list'])
  const r = shell ? await run('cmd.exe', ['/d', '/s', '/c', `"${cmd}"`], {}, true) : await run(cmd, args)
  assert.match(r.out, /baton:.*Connected/, r.out)
})

test('leaving takes everything away again', async () => {
  const r = await baton('leave', '--yes')
  assert.match(r.out, /Removed from this computer/, r.out)
  assert.ok(!existsSync(join(home, '.baton')))
  assert.ok(!readFileSync(join(home, '.claude', 'settings.json'), 'utf8').includes('baton'))
  if (windows) assert.equal(registry(), '')
})

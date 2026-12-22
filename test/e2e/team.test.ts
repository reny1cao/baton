// The whole thing, for real: `baton deploy` with Docker, three people joining
// from invites, and AI tools talking to the MCP server they were given.
// Needs Docker. Run `npm run build` first. Takes about a minute.

import assert from 'node:assert/strict'
import { execFileSync, spawn, spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, writeFileSync, chmodSync, statSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { delimiter, dirname, join, resolve } from 'node:path'
import { after, before, test } from 'node:test'

import { Client } from '@modelcontextprotocol/client'
import { StdioClientTransport } from '@modelcontextprotocol/client/stdio'

// The real path: on macOS the temporary folder is behind a link, and programs report the real one.
const root = realpathSync(mkdtempSync(join(tmpdir(), 'baton-e2e-')))
const bundle = resolve('dist/baton.mjs')
const PORT = '7461'
const url = `http://localhost:${PORT}`
const dir = join(root, 'server')
const composeEnv = { ...process.env, COMPOSE_PROJECT_NAME: 'baton-e2e' }

// Stands in for the desktop: writes down every notification, and on whose computer.
const bin = join(root, 'bin')
mkdirSync(bin)
// The title and text are the last two arguments, on Linux and on macOS.
for (const tool of ['notify-send', 'osascript']) {
  writeFileSync(join(bin, tool), '#!/bin/sh\nwhile [ $# -gt 2 ]; do shift; done\nprintf "%s | %s\\n" "$1" "$2" >> "$HOME/popups"\n')
  chmodSync(join(bin, tool), 0o755)
}
// On macOS, no app of our own: its notifications would really appear.
writeFileSync(join(bin, 'osacompile'), '#!/bin/sh\nexit 1\n')
chmodSync(join(bin, 'osacompile'), 0o755)
const popups = (p: Person): string[] => (existsSync(join(p.home, 'popups')) ? readFileSync(join(p.home, 'popups'), 'utf8').trim().split('\n') : [])
const eventually = async (what: string, ok: () => boolean, ms = 10_000): Promise<number> => {
  for (const start = Date.now(); ; await new Promise((r) => setTimeout(r, 50))) {
    if (ok()) return Date.now() - start
    if (Date.now() - start > ms) assert.fail(`${what}: not within ${ms} ms`)
  }
}

interface Person { user: string; home: string; env: NodeJS.ProcessEnv }
const people: Record<string, Person> = {}
const makePerson = (user: string): Person => {
  const home = join(root, user)
  // The AI tools this person already uses, with settings of their own.
  mkdirSync(join(home, '.cursor'), { recursive: true })
  mkdirSync(join(home, '.codex'), { recursive: true })
  mkdirSync(join(home, '.gemini', 'config'), { recursive: true })
  mkdirSync(join(home, '.claude'), { recursive: true })
  mkdirSync(join(home, 'work'), { recursive: true })
  writeFileSync(join(home, '.cursor', 'mcp.json'), '{\n  // keep me\n  "mcpServers": { "mine": { "command": "x" } }\n}\n')
  writeFileSync(join(home, '.codex', 'config.toml'), 'model = "keep-me"\n')
  // Claude Code is recognised by this file, wherever its command is installed.
  writeFileSync(join(home, '.claude.json'), '{}\n')
  writeFileSync(join(home, '.claude', 'settings.json'), '{ "hooks": { "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "keep-me" }] }] } }')
  return (people[user] = {
    user, home,
    env: { HOME: home, PATH: [bin, dirname(process.execPath), '/usr/bin', '/bin'].join(delimiter), BATON_PASSWORD_STORE: 'file', npm_config_cache: join(root, 'npm') },
  })
}
const cli = (p: Person, args: string[], env: NodeJS.ProcessEnv = {}): { out: string; code: number } => {
  const r = spawnSync(process.execPath, [join(p.home, '.baton', 'app', 'dist', 'baton.mjs'), ...args], { cwd: join(p.home, 'work'), env: { ...p.env, ...env }, encoding: 'utf8', timeout: 60_000 })
  return { out: r.stdout + r.stderr, code: r.status ?? 1 }
}
const linkIn = (s: string): string => /'(http[^']+\/join#[\w-]+)'/.exec(s)?.[1] ?? assert.fail(`no link in: ${s}`)

const clients: Client[] = []
/** Starts the MCP server exactly as the person's Cursor settings say to. */
const agent = async (p: Person, name = 'cursor', extra: Record<string, string> = {}): Promise<(tool: string, args?: object, fail?: boolean) => Promise<string>> => {
  const { baton } = JSON.parse(readFileSync(join(p.home, '.cursor', 'mcp.json'), 'utf8').replace(/^\s*\/\/.*$/gm, '')).mcpServers as { baton: { command: string; args: string[] } }
  const client = new Client({ name, version: '1' })
  await client.connect(new StdioClientTransport({ ...baton, cwd: join(p.home, 'work'), env: { HOME: p.home, PATH: p.env.PATH as string, ...extra } }))
  clients.push(client)
  return async (tool, args = {}, fail = false) => {
    const r = await client.callTool({ name: tool, arguments: args as Record<string, unknown> })
    const text = (r.content as { text: string }[]).map((c) => c.text).join('\n')
    assert.equal(Boolean(r.isError), fail, text)
    return text
  }
}
type Agent = Awaited<ReturnType<typeof agent>>
const id = (s: string, prefix: string): string => new RegExp(`\\b${prefix}-[a-z0-9]{8}\\b`).exec(s)?.[0] ?? assert.fail(`no ${prefix}- id in: ${s}`)

let renyi: Agent, alex: Agent, dana: Agent
const down = (): void => void spawnSync('docker', ['compose', 'down', '-v'], { cwd: dir, env: composeEnv, stdio: 'ignore' })

before(async () => {
  const out = execFileSync(process.execPath, [bundle, 'deploy', '--dir', dir, '--port', PORT, '--team', 'Rocket', '--owner', 'renyi', '--name', 'Renyi'], { env: composeEnv, encoding: 'utf8' })
  const [r, a, d] = ['renyi', 'alex', 'dana'].map(makePerson) as [Person, Person, Person]
  // The first person pastes the printed line, npx and all.
  const line = out.split('\n').find((l) => l.includes('npx -y')) as string
  assert.match(line, /baton-[0-9a-f]{10}\.tgz/, 'npx must not reuse an old version')
  const joined = execFileSync('sh', ['-c', line], { env: r.env, cwd: r.home, encoding: 'utf8' })
  assert.match(joined, /Joined Rocket as renyi@team\.internal/)
  const invite = (user: string, ...more: string[]): string => linkIn(cli(r, ['invite', user, ...more]).out)
  for (const [p, l] of [[a, invite('alex', '--name', 'Alex Kim', '--knows', 'api,billing')], [d, invite('dana', '--name', 'Dana Lee')]] as const) {
    execFileSync(process.execPath, [bundle, 'join', l], { env: p.env, cwd: p.home })
  }
  ;[renyi, alex, dana] = await Promise.all([agent(r), agent(a), agent(d)])
}, { timeout: 180_000 })

after(async () => {
  await Promise.all(clients.map((c) => c.close()))
  down()
  rmSync(root, { recursive: true, force: true })
})

test('joining sets up every tool found, keeps their settings and leaves no password in them', () => {
  const p = people.alex as Person
  const password = readFileSync(join(p.home, '.baton', 'password'), 'utf8')
  assert.equal(statSync(join(p.home, '.baton', 'password')).mode & 0o777, 0o600)
  const cursor = readFileSync(join(p.home, '.cursor', 'mcp.json'), 'utf8')
  const codex = readFileSync(join(p.home, '.codex', 'config.toml'), 'utf8')
  const antigravity = readFileSync(join(p.home, '.gemini', 'config', 'mcp_config.json'), 'utf8')
  assert.ok(cursor.includes('// keep me') && cursor.includes('"mine"') && codex.includes('model = "keep-me"'))
  for (const s of [cursor, codex, antigravity]) assert.ok(s.includes('baton.mjs') && !s.includes(password))
  const hooks = readFileSync(join(p.home, '.claude', 'settings.json'), 'utf8')
  assert.ok(hooks.includes('"keep-me"') && /baton\.mjs\\" notice/.test(hooks), hooks)
  assert.match(popups(p)[0] ?? '', /You will see this when a teammate/, 'joining shows a test notification')
  for (const s of ['.cursor/skills', '.agents/skills', '.gemini/skills', '.claude/skills']) assert.ok(existsSync(join(p.home, s, 'baton', 'SKILL.md')), s)
})

test('an invite works once, and only an admin can invite', async () => {
  const link = linkIn(cli(people.renyi as Person, ['invite', 'sam']).out)
  const sam = makePerson('sam')
  execFileSync(process.execPath, [bundle, 'join', link], { env: sam.env, cwd: sam.home })
  const again = spawnSync(process.execPath, [bundle, 'join', link], { env: makePerson('eve').env, encoding: 'utf8' })
  assert.match(again.stderr, /already used or has expired/)
  assert.match(cli(people.alex as Person, ['invite', 'mallory']).out, /Only a team admin/)
  assert.match(cli(people.alex as Person, ['invite', 'alex', '--admin']).out, /Only a team admin/)
  // Removing someone signs them out at once, and the team stops seeing them.
  assert.equal(cli(sam, ['inbox']).code, 0)
  assert.match(cli(people.renyi as Person, ['revoke', 'sam', '--yes']).out, /Signed out 1/)
  assert.match(cli(sam, ['inbox']).out, /access may have been revoked/)
  await new Promise((r) => setTimeout(r, 5_000))
  assert.ok(!(await renyi('team')).includes('Sam'))
})

test('"Send this to Renyi": Renyi is told at once, everything arrives, and Alex can go back to the session it came from', async () => {
  const [r, a] = [people.renyi, people.alex] as [Person, Person]
  writeFileSync(join(a.home, 'work', 'api.patch'), '--- a\n+++ b\n')
  const writer = await agent(a, 'claude-code', { CLAUDE_CODE_SESSION_ID: 'session-of-alex' })
  const sent = await writer('handoff', {
    to: 'Renyi', title: 'Retry logic', intent: 'Stop losing webhooks', context: 'Branch retry-v2', evidence: [{ claim: '3% are lost', source: 'logs/12-01.txt:88' }],
    decisions: [{ decision: 'Back off exponentially', why: 'Fixed delays overloaded the API' }], open_questions: ['Alert after how many failures?'], files: ['api.patch'],
  })
  const h = id(sent, 'h')
  const ms = await eventually('a notification', () => popups(r).includes('Alex Kim: Retry logic | Stop losing webhooks'))
  assert.ok(ms < 5_000, `${ms} ms`)

  // In Claude Code, the next message the user types brings it up, once, and never in a scripted run.
  assert.equal(cli(r, ['notice'], { CLAUDE_CODE_ENTRYPOINT: 'sdk-cli' }).out, '')
  assert.match(cli(r, ['notice'], { CLAUDE_CODE_ENTRYPOINT: 'cli' }).out, /^New in Baton for the user: 1 handoff from alex\./)
  assert.equal(cli(r, ['notice'], { CLAUDE_CODE_ENTRYPOINT: 'cli' }).out, '')

  assert.match(await renyi('inbox'), new RegExp(`Handed to you:\\n- ${h} Alex Kim`))
  const full = await renyi('read', { id: h, save_files: true })
  for (const s of ['Stop losing webhooks', 'Branch retry-v2', '3% are lost', 'logs/12-01.txt:88', 'Back off exponentially', 'Fixed delays', 'Alert after how many']) assert.ok(full.includes(s), s)
  assert.equal(readFileSync(/^- (\/.*api\.patch)$/m.exec(full)?.[1] as string, 'utf8'), '--- a\n+++ b\n')
  assert.ok(!full.includes('session-of-alex') && !full.includes(join(root, 'alex')), 'the session id and folder stay on the sender\'s computer')

  // A follow-up. Alex is told, and can reopen the session that knows the answer.
  const q = id(await renyi('ask', { about: h, question: 'When do retries stop?' }), 'q')
  await eventually('a notification', () => popups(a).includes('Renyi: Re: Retry logic | When do retries stop?'))
  const seen = await alex('read', { id: q })
  assert.ok(seen.includes(`cd "${join(a.home, 'work')}" && claude --resume session-of-alex`), seen)
  assert.ok(!(await writer('read', { id: q })).includes('claude --resume'), 'not said inside that very session')
  await writer('reply', { id: q, body: 'After 5 attempts.' })
  await eventually('a notification', () => popups(r).includes('Alex Kim: Re: When do retries stop? | After 5 attempts.'))
})

test('one notification per message, however many tools are open or close', async () => {
  const p = people.dana as Person
  const more = await Promise.all([agent(p), agent(p)])
  await new Promise((r) => setTimeout(r, 1_000))
  const seen = (title: string): number => popups(p).filter((x) => x.includes(title)).length
  await alex('handoff', { to: 'dana', title: 'First' })
  await eventually('a notification', () => seen('First') > 0)
  // Close the tool that was listening. Another one takes over.
  const listener = Number(readFileSync(join(p.home, '.baton', 'listener'), 'utf8'))
  process.kill(listener)
  await alex('handoff', { to: 'dana', title: 'Second' })
  await eventually('a notification from another tool', () => seen('Second') > 0, 12_000)
  await new Promise((r) => setTimeout(r, 1_500))
  assert.deepEqual([seen('First'), seen('Second')], [1, 1])

  dana = (await Promise.all([dana, ...more].map((x) => x('project').then(() => x, () => null)))).find((x) => x !== null) as Agent

  // And whatever tool they use, their AI brings it up the next time it uses Baton. Once.
  await alex('handoff', { to: 'dana', title: 'Chat' })
  await eventually('a notification', () => seen('Chat') === 1)
  assert.match(await dana('team'), /New in Baton for the user: 1 handoff from alex\./)
  assert.ok(!(await dana('team')).includes('New in Baton'))

  assert.equal(cli(p, ['notify', 'off']).code, 0)
  await alex('handoff', { to: 'dana', title: 'Third' })
  await new Promise((r) => setTimeout(r, 2_000))
  assert.equal(seen('Third'), 0, 'off means off')
  assert.match(await alex('team'), /Dana/)
  cli(p, ['notify', 'on'])
})

test('the program ends when its AI tool closes', async () => {
  const p = people.alex as Person
  const child = spawn(process.execPath, [join(p.home, '.baton', 'app', 'dist', 'baton.mjs'), 'mcp'], { env: p.env, stdio: ['pipe', 'ignore', 'ignore'] })
  const exit = new Promise<number | null>((r) => child.on('exit', r))
  await new Promise((r) => setTimeout(r, 1_500))
  child.stdin.end()
  assert.equal(await Promise.race([exit, new Promise((r) => setTimeout(r, 5_000, 'still running').unref())]), 0)
})

test('"Combine research, finalize the design, distribute tasks and cross-review"', async () => {
  await Promise.all([
    renyi('share', { project: 'Checkout v2', type: 'research', title: 'Payments', evidence: [{ claim: 'Stripe needs 2 calls', source: 'docs' }] }),
    alex('share', { project: 'checkout v2', type: 'research', title: 'API', evidence: [{ claim: 'Stripe needs 3 calls', source: 'trace.har' }] }),
  ])
  let view = await renyi('project', { name: 'Checkout V2' })
  assert.match(view, /Nothing from: Dana Lee/)
  await dana('share', { project: 'checkout-v2', type: 'research', title: 'UX' })
  view = await renyi('project', { name: 'checkout-v2' })
  assert.match(view, /everyone has contributed/)
  assert.ok(view.includes('2 calls') && view.includes('3 calls'), 'the disagreement is visible')

  const design = id(await renyi('share', { project: 'checkout-v2', type: 'design', title: 'One-page checkout', decisions: [{ decision: '3 calls', why: 'The trace shows it' }] }), 's')
  await alex('review', { id: design, verdict: 'approve', comments: 'Matches my trace.' })
  assert.match(await renyi('review', { id: design, verdict: 'approve', comments: 'mine' }, true), /your own work/)
  await renyi('share', { project: 'checkout-v2', type: 'design', final: true, title: 'One-page checkout' })
  assert.match(await dana('project', { name: 'checkout-v2' }), /version 2, final/)

  const made = await renyi('assign', { project: 'checkout-v2', tasks: [{ title: 'API', owner: 'Alex', acceptance: 'Tests pass' }, { title: 'Page', owner: 'Dana', depends_on: ['API'] }, { title: 'Docs', owner: 'renyi' }] })
  const rows = [...made.matchAll(/(t-\w{8}) (\w+) \| owner (.+?) \| reviewer (.+)/g)].map((m) => ({ id: m[1] as string, title: m[2], owner: m[3], reviewer: m[4] as string }))
  assert.equal(rows.length, 3)
  for (const r of rows) assert.notEqual(r.owner, r.reviewer)
  assert.equal(new Set(rows.map((r) => r.reviewer)).size, 3, 'each person reviews one')

  const api = rows[0] as (typeof rows)[0]
  assert.match(await dana('update_task', { id: api.id, status: 'done', summary: 'x' }, true), /belongs to alex/)
  assert.match(await alex('update_task', { id: api.id, status: 'done', summary: 'Built, 12 tests pass' }), /in review/)
  assert.match(await alex('review', { id: api.id, verdict: 'approve', comments: 'lgtm' }, true), /is reviewed by/)
  const reviewer = api.reviewer === 'Renyi' ? renyi : dana
  assert.match(await reviewer('inbox'), /Waiting for your review/)
  assert.match(await reviewer('review', { id: api.id, verdict: 'request_changes', comments: 'No timeout test' }), /changes requested/)
  await alex('update_task', { id: api.id, status: 'ready_for_review', summary: 'Added it' })
  assert.match(await reviewer('review', { id: api.id, verdict: 'approve', comments: 'Ran them all' }), /\| done \|/)
  assert.match(await alex('project', { name: 'checkout-v2' }), /1 done/)
})

test('"Ask Alex about the API": the answer comes back to the one who is waiting', async () => {
  assert.match(await renyi('team'), /Alex Kim \(alex\)\. Knows: api, billing/)
  const [answer] = await Promise.all([
    renyi('ask', { to: 'Alex', question: 'What is the rate limit?', wait_seconds: 20 }),
    (async () => {
      await new Promise((r) => setTimeout(r, 800))
      const q = /(q-\w{8}) Renyi: "Question: What is the rate limit/.exec(await alex('inbox', { wait_seconds: 10 }))?.[1]
      await alex('reply', { id: q, body: '100 requests per minute.' })
    })(),
  ])
  assert.match(answer, /100 requests per minute/)
  assert.match(await renyi('ask', { to: 'Bob', question: '?' }, true), /Nobody called "Bob"/)
})

test('"Continue Alex\'s unfinished work": found, claimed once, and Alex is told', async () => {
  await alex('share', { project: 'billing', type: 'checkpoint', title: 'Billing export', context: 'CSV done, JSON half done', next_steps: ['Finish JSON'] })
  const t = id(await alex('assign', { project: 'billing', tasks: [{ title: 'Billing export', owner: 'alex', reviewer: 'dana' }] }), 't')
  const found = await dana('pick_up', { person: 'Alex', topic: 'billing' })
  assert.ok(found.includes('CSV done, JSON half done') && found.includes(t))
  // Dana was the reviewer. Taking the work over must not leave Dana reviewing it.
  assert.match(await dana('pick_up', { person: 'alex', claim: t, plan: 'Finish JSON today' }), /owner Dana Lee \| reviewer Alex Kim/)
  assert.match(await alex('inbox'), /Picked up: Finish JSON today/)
  assert.match(await dana('pick_up', { person: 'alex', claim: t }, true), /already yours/)
})

test('credentials are refused, in text and in files', async () => {
  const key = ['ghp', 'aB3'.repeat(12)].join('_')
  const work = join((people.renyi as Person).home, 'work')
  writeFileSync(join(work, '.env'), 'A=1')
  writeFileSync(join(work, 'notes.md'), `token: ${key}`)
  for (const [args, why] of [[{ context: `use ${key}` }, /GitHub token/], [{ files: ['.env'] }, /usually holds credentials/], [{ files: ['notes.md'] }, /notes\.md contains a GitHub token/]] as const) {
    const said = await renyi('handoff', { to: 'alex', title: 'x', ...args }, true)
    assert.match(said, why)
    assert.ok(!said.includes(key))
  }
})

test('the hub keeps the mail server\'s admin side in, and one person out of another\'s mail', async () => {
  const basic = (u: string, p: string): Record<string, string> => ({ authorization: `Basic ${Buffer.from(`${u}:${p}`).toString('base64')}` })
  const admin = /ADMIN_PASSWORD='(.+)'/.exec(readFileSync(join(dir, '.env'), 'utf8'))?.[1] as string
  const status = async (path: string, headers: Record<string, string> = {}, init: RequestInit = {}): Promise<number> => (await fetch(url + path, { headers, ...init })).status
  assert.equal(await status('/jmap/session', basic('admin', admin)), 401)
  for (const p of ['/admin', '/api/../admin', '/account', '/login', '/dav/cal']) assert.equal(await status(p), 404, p)
  assert.equal(await status('/api/team'), 401)
  assert.equal(await status('/api/team', basic('alex@team.internal', 'wrong')), 401)
  const password = readFileSync(join((people.alex as Person).home, '.baton', 'password'), 'utf8')
  const session = (await (await fetch(`${url}/jmap/session`, { headers: basic('alex@team.internal', password) })).json()) as { accounts: object }
  assert.equal(Object.keys(session.accounts).length, 1)
  assert.equal(await status('/api/members/dana/devices', basic('alex@team.internal', password)), 403)
})

test('doctor passes, including the forged sender check', () => {
  const r = cli(people.alex as Person, ['doctor'])
  assert.equal(r.code, 0, r.out)
  assert.match(r.out, /forged senders are caught/)
})

test('deploying again keeps people, mail and passwords', { timeout: 120_000 }, async () => {
  const out = execFileSync(process.execPath, [bundle, 'deploy', '--dir', dir, '--port', PORT], { env: composeEnv, encoding: 'utf8' })
  assert.match(out, /were kept/)
  const p = people.alex as Person
  const updated = cli(p, ['update'])
  assert.match(updated.out, /AI tools set up:[^]*✓ Cursor/, updated.out)
  assert.equal(cli(p, ['inbox']).code, 0)
  assert.match(await renyi('team'), /^Rocket\n/)
  assert.match(await dana('project', { name: 'checkout-v2' }), /version 2, final/)
})

test('leaving puts this computer back as it was', () => {
  const p = people.dana as Person
  assert.equal(cli(p, ['leave', '--yes']).code, 0)
  assert.ok(!existsSync(join(p.home, '.baton')))
  assert.equal(readFileSync(join(p.home, '.codex', 'config.toml'), 'utf8'), 'model = "keep-me"\n')
  assert.ok(!readFileSync(join(p.home, '.cursor', 'mcp.json'), 'utf8').includes('baton'))
  assert.ok(!readdirSync(join(p.home, '.cursor', 'skills')).includes('baton'))
  assert.deepEqual(JSON.parse(readFileSync(join(p.home, '.claude', 'settings.json'), 'utf8')), { hooks: { UserPromptSubmit: [{ hooks: [{ type: 'command', command: 'keep-me' }] }] } })
})

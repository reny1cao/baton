// `baton deploy`: writes a small folder, starts it with Docker Compose and sets
// the mail server up. Safe to run again: it keeps secrets, people and mail.

import { execFileSync, spawnSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'

import { writePrivate, shellCommand } from './config.ts'
import { Hub, usernameProblem } from './hub.ts'
import { Stalwart } from './stalwart.ts'

const STALWART = 'stalwartlabs/stalwart:v1.3.2'
const NODE = 'node:24-alpine'
const CADDY = 'caddy:2-alpine'

export interface DeployOptions {
  dir: string; team?: string; port: number
  /** Public domain: Caddy gets a certificate for it. */
  domain?: string
  /** Address people use when your own proxy, VPN or tunnel provides HTTPS. */
  url?: string
  mailDomain?: string
  /** Gets an admin invite. Without it, only a new team's first person does. */
  owner?: string; ownerName?: string
}

/** "Alex Kim" and "Alex@…" become usable usernames. */
export const toUsername = (s: string): string => s.toLowerCase().normalize('NFKD').replace(/@.*$/, '').replace(/\s+/g, '.').replace(/[^a-z0-9._-]/g, '').replace(/^[^a-z]+/, '').slice(0, 31)

export const isLoopback = (url: string): boolean => /^https?:\/\/(?:localhost|127(?:\.\d+){3}|\[::1\])(?::\d+)?(?:\/|$)/.test(url)

export const composeFile = (o: Pick<DeployOptions, 'domain'>): string => `# Written by baton deploy. Settings and secrets are in .env beside this file.
name: baton
services:
  stalwart:
    image: \${STALWART_IMAGE:-${STALWART}}
    restart: unless-stopped
    # No ports: only the hub can reach it.
    environment:
      STALWART_RECOVERY_ADMIN: "admin:\${ADMIN_PASSWORD}"
      STALWART_HOSTNAME: "\${MAIL_HOSTNAME}"
      STALWART_PUBLIC_URL: "\${PUBLIC_URL}"
    volumes:
      - stalwart-config:/etc/stalwart
      - stalwart-data:/var/lib/stalwart
    networks: [inside]

  hub:
    image: \${NODE_IMAGE:-${NODE}}
    restart: unless-stopped
    command: ["node", "/app/baton.mjs", "hub"]
    user: "\${RUN_AS}"
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    environment:
      STALWART_URL: "http://stalwart:8080"
      ADMIN_PASSWORD: "\${ADMIN_PASSWORD}"
      MAIL_DOMAIN: "\${MAIL_DOMAIN}"
      MAIL_HOSTNAME: "\${MAIL_HOSTNAME}"
      PUBLIC_URL: "\${PUBLIC_URL}"
      TEAM: "\${TEAM}"
      TRUST_PROXY: "${o.domain ? '1' : '\${TRUST_PROXY}'}"
    volumes:
      - ./app:/app:ro
      - ./hub:/data
    healthcheck:
      test: ["CMD", "node", "-e", "fetch('http://127.0.0.1:8080/healthz').then(r => process.exit(r.ok ? 0 : 1), () => process.exit(1))"]
      interval: 10s
      start_period: 60s
      start_interval: 1s
    depends_on: [stalwart]
    networks: [inside${o.domain ? '' : ', outside'}]
${o.domain ? '' : `    ports:
      - "127.0.0.1:\${PORT}:8080"
`}${o.domain ? `
  caddy:
    image: \${CADDY_IMAGE:-${CADDY}}
    restart: unless-stopped
    command: ["caddy", "reverse-proxy", "--from", "\${PUBLIC_DOMAIN}", "--to", "hub:8080"]
    ports: ["80:80", "443:443", "443:443/udp"]
    volumes:
      - caddy-data:/data
    depends_on: [hub]
    networks: [inside, outside]
` : ''}
networks:
  # No route out: the mail server cannot reach the internet, or be reached from it.
  inside:
    internal: true
  outside: {}
volumes:
  stalwart-config: {}
  stalwart-data: {}
${o.domain ? '  caddy-data: {}\n' : ''}`

const readEnv = (path: string): Record<string, string> =>
  existsSync(path) ? Object.fromEntries(readFileSync(path, 'utf8').split('\n').filter((l) => /^\w+=/.test(l)).map((l) => {
    const i = l.indexOf('=')
    return [l.slice(0, i), l.slice(i + 1).replace(/^'(.*)'$/, '$1')]
  })) : {}

/** The folder this program was installed from: package.json, dist and skill. */
export const packageRoot = (): string => {
  for (let d = import.meta.dirname; d !== dirname(d); d = dirname(d)) if (existsSync(join(d, 'package.json')) && existsSync(join(d, 'skill'))) return d
  throw new Error('This copy of Baton is incomplete. Install it again.')
}

const packSelf = (to: string): void => {
  const tmp = mkdtempSync(join(tmpdir(), 'baton-'))
  try {
    const [cmd, args, shell] = shellCommand('npm', ['pack', '--ignore-scripts', '--silent', '--pack-destination', tmp])
    execFileSync(cmd, args, { cwd: packageRoot(), stdio: ['ignore', 'ignore', 'inherit'], ...shell })
    copyFileSync(join(tmp, readdirSync(tmp).find((f) => f.endsWith('.tgz')) as string), to)
  } finally {
    rmSync(tmp, { recursive: true, force: true })
  }
}

export const deploy = async (o: DeployOptions, log: (s: string) => void): Promise<string | null> => {
  if (o.domain && !/^(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$/i.test(o.domain)) throw new Error(`"${o.domain}" is not a domain name.`)
  if (o.url && !/^https:\/\//.test(o.url) && !isLoopback(o.url)) throw new Error('--url must start with https://, because passwords travel over it. Put a proxy, Tailscale Serve or a tunnel in front.')
  if (o.owner && usernameProblem(o.owner)) throw new Error(`--owner: ${usernameProblem(o.owner)}`)
  if (spawnSync('docker', ['compose', 'version'], { stdio: 'ignore' }).status !== 0) throw new Error('Docker with Compose is needed, and it is not installed.')
  if (spawnSync('docker', ['info'], { stdio: 'ignore' }).status !== 0) throw new Error('Docker is installed but not running, or you are not allowed to use it.')

  const dir = resolve(o.dir)
  mkdirSync(join(dir, 'app'), { recursive: true })
  mkdirSync(join(dir, 'hub'), { recursive: true, mode: 0o700 })
  const envPath = join(dir, '.env')
  const old = readEnv(envPath)
  const publicUrl = (o.domain ? `https://${o.domain}` : (o.url ?? old.PUBLIC_URL ?? `http://localhost:${o.port}`)).replace(/\/+$/, '')
  const mailDomain = old.MAIL_DOMAIN ?? o.mailDomain ?? o.domain ?? 'team.internal'
  if (o.mailDomain && o.mailDomain !== mailDomain) throw new Error(`This team already uses ${mailDomain}. The mail domain cannot change after the first deploy.`)
  const env: Record<string, string> = {
    // Values set by hand, such as another image, stay.
    ...old,
    TEAM: (o.team ?? old.TEAM ?? 'Our team').replace(/['\n$]/g, ''), PUBLIC_URL: publicUrl, PORT: String(o.port), MAIL_DOMAIN: mailDomain, MAIL_HOSTNAME: `mail.${mailDomain}`,
    ADMIN_PASSWORD: old.ADMIN_PASSWORD ?? randomBytes(32).toString('base64url'),
    RUN_AS: `${process.getuid?.() ?? 1000}:${process.getgid?.() ?? 1000}`, TRUST_PROXY: o.url && !isLoopback(o.url) ? '1' : '0',
    ...(o.domain ? { PUBLIC_DOMAIN: o.domain } : {}),
  }
  writePrivate(envPath, `# Secrets for this team server. Keep private and back up with the volumes.\n${Object.entries(env).map(([k, v]) => `${k}='${v}'`).join('\n')}\n`)
  writeFileSync(join(dir, 'compose.yaml'), composeFile(o))
  copyFileSync(join(packageRoot(), 'dist', 'baton.mjs'), join(dir, 'app', 'baton.mjs'))
  packSelf(join(dir, 'app', 'baton.tgz'))

  const compose = (...args: string[]): void => {
    const r = spawnSync('docker', ['compose', ...args], { cwd: dir, encoding: 'utf8' })
    if (r.status !== 0) throw new Error(`docker compose ${args[0]} failed:\n${(r.stderr || r.stdout).trim().split('\n').slice(-8).join('\n')}`)
  }
  const inHub = (...args: string[]): string => execFileSync('docker', ['compose', '--progress', 'quiet', 'run', '--rm', '-T', '--no-deps', 'hub', 'node', '/app/baton.mjs', ...args], { cwd: dir, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] }).trim()

  log('Starting the mail server')
  compose('up', '-d', 'stalwart')
  log('Setting it up')
  if (inHub('hub-setup', 'first') === 'restart') compose('restart', 'stalwart')
  inHub('hub-setup', 'configure')
  compose('restart', 'stalwart')
  // Stopped first, so its state file has one writer.
  compose('rm', '--stop', '--force', 'hub')
  const owner = o.owner ?? defaultOwner()
  const command = inHub('hub-setup', o.owner ? 'invite' : 'first-invite', owner, o.ownerName ?? '')
  log('Starting the hub')
  compose('up', '-d', '--wait', '--wait-timeout', '120', 'hub')
  if (o.domain) {
    compose('up', '-d', 'caddy')
    log(`Waiting for a certificate for ${o.domain}`)
    let ok = false
    for (const end = Date.now() + 90_000; !ok && Date.now() < end; ) {
      ok = await fetch(`${publicUrl}/healthz`, { signal: AbortSignal.timeout(5_000) }).then((r) => r.ok, () => false)
      if (!ok) await new Promise((r) => setTimeout(r, 2_000))
    }
    if (!ok) log(`${publicUrl} does not answer yet. Check that ${o.domain} points to this server and that ports 80 and 443 are open. Logs: cd ${dir} && docker compose logs caddy`)
  }
  return command || null
}

const defaultOwner = (): string => {
  const u = toUsername(process.env.USER ?? process.env.USERNAME ?? '')
  return usernameProblem(u) ? 'owner' : u
}

// ---- Inside the container ---------------------------------------------------

const need = (k: string): string => {
  const v = process.env[k]
  if (!v) throw new Error(`${k} is not set.`)
  return v
}
const hubFromEnv = (): Hub => new Hub({
  stalwartUrl: need('STALWART_URL'), adminUser: 'admin', adminPassword: need('ADMIN_PASSWORD'), domain: need('MAIL_DOMAIN'),
  publicUrl: need('PUBLIC_URL'), team: process.env.TEAM || 'Team', trustProxy: process.env.TRUST_PROXY === '1',
  statePath: join(process.env.DATA_DIR ?? '/data', 'hub.json'), tarballPath: join(import.meta.dirname, 'baton.tgz'),
})

export const runHub = async (): Promise<void> => {
  const server = await hubFromEnv().listen(Number(process.env.LISTEN_PORT ?? 8080), process.env.LISTEN_HOST ?? '0.0.0.0')
  console.error('Hub is ready.')
  for (const s of ['SIGTERM', 'SIGINT'] as const) process.on(s, () => { server.close(); server.closeAllConnections(); process.exit(0) })
}

export const hubSetup = async (step: string, ...args: string[]): Promise<void> => {
  if (step === 'invite' || step === 'first-invite') {
    const hub = hubFromEnv()
    if (step === 'invite' || hub.isEmpty) console.log(hub.joinCommand(hub.invite({ user: args[0] as string, ...(args[1] ? { name: args[1] } : {}), admin: true })))
    return
  }
  const mail = new Stalwart(need('STALWART_URL'), 'admin', need('ADMIN_PASSWORD'))
  await mail.waitReady(90_000)
  if (step === 'first') console.log((await mail.bootstrap({ hostname: need('MAIL_HOSTNAME'), domain: need('MAIL_DOMAIN') })) ? 'restart' : 'done')
  if (step === 'configure') await mail.configure()
}

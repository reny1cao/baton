// The only Stalwart-specific code: first-time setup, accounts and per-device
// passwords. Everything else speaks plain JMAP.

import { basic, type Call, Jmap, JmapError } from './jmap.ts'

const USING = ['urn:ietf:params:jmap:core', 'urn:stalwart:jmap']
const DEVICE = 'baton:'

// A device password can use mail and nothing else: it cannot change the
// account, make more passwords, or sign in to IMAP, calendars or files.
const DEVICE_PERMISSIONS = [
  'authenticate', 'jmapCoreEcho', 'jmapMailboxGet', 'jmapMailboxQuery', 'jmapMailboxChanges', 'jmapThreadGet', 'jmapThreadChanges',
  'jmapEmailGet', 'jmapEmailQuery', 'jmapEmailChanges', 'jmapEmailQueryChanges', 'jmapEmailCreate', 'jmapEmailUpdate', 'jmapEmailDestroy',
  'jmapIdentityGet', 'jmapIdentityChanges', 'jmapEmailSubmissionGet', 'jmapEmailSubmissionQuery', 'jmapEmailSubmissionCreate',
  'jmapBlobGet', 'jmapBlobUpload', 'jmapBlobLookup', 'emailSend', 'emailReceive',
]

export interface Device { id: string; name: string; createdAt: string }

export class Stalwart {
  #jmap: Jmap
  constructor(url: string, admin: string, password: string) {
    this.#jmap = new Jmap(url, basic(admin, password), USING)
  }

  async #one(method: string, args: Record<string, unknown>): Promise<Record<string, any>> {
    const [r] = await this.#jmap.call([[method, args, '0'] satisfies Call])
    return r as Record<string, any>
  }

  async #set(type: string, args: Record<string, unknown>): Promise<Record<string, any>> {
    const r = await this.#one(`${type}/set`, args)
    const failed = Object.values({ ...r.notCreated, ...r.notUpdated, ...r.notDestroyed })[0] as { type: string; description?: string; properties?: string[] } | undefined
    if (failed) throw new JmapError(failed.type, `${type}: ${failed.description ?? failed.type}${failed.properties ? ` (${failed.properties.join(', ')})` : ''}`)
    return r
  }

  async waitReady(ms: number): Promise<void> {
    for (const end = Date.now() + ms; ; ) {
      try {
        await this.#jmap.session()
        return
      } catch (e) {
        if ((e instanceof JmapError && e.type === 'auth') || Date.now() > end) throw e
        await new Promise((r) => setTimeout(r, 500))
      }
    }
  }

  /** Completes first-time setup. Returns true when it did, and the server must restart. */
  async bootstrap(p: { hostname: string; domain: string }): Promise<boolean> {
    try {
      await this.#set('x:Bootstrap', {
        update: {
          singleton: {
            defaultHostname: p.hostname, defaultDomain: p.domain, requestTlsCertificate: false, generateDkimKeys: false,
            tracer: { '@type': 'Stdout', enable: true, level: 'info', ansi: false, multiline: false },
          },
        },
      })
      return true
    } catch (e) {
      // Refused outside setup mode: already done.
      if (e instanceof JmapError && ['forbidden', 'unknownMethod', 'notFound', 'singleton', 'invalidPatch'].includes(e.type)) return false
      throw e
    }
  }

  /** Makes it a private team server. Safe to repeat; the server must restart after. */
  async configure(): Promise<void> {
    // Everyone reaches Stalwart through the hub, so take the client address from
    // the hub's header. Otherwise one person's typos would ban the whole team.
    await this.#set('x:Http', { update: { singleton: { clientIpSource: 'xForwardedFor', forwardedHops: 1, usePermissiveCors: false } } })
    // Always stamp the real sender on top. By default Stalwart skips this when a
    // message already carries a Return-Path, so a teammate could supply their own.
    await this.#set('x:MtaStageData', { update: { singleton: { addReturnPathHeader: { else: 'true' } } } })
    // One person may have several AI tools open at once.
    await this.#set('x:Jmap', { update: { singleton: { maxConcurrentRequests: 32 } } })
    // Refuse addresses outside the team, when a message is submitted.
    await this.#set('x:MtaStageRcpt', { update: { singleton: { allowRelaying: { else: 'false' } } } })
    // Only the web port is needed, and it is only reachable through the hub.
    const { list } = await this.#one('x:NetworkListener/get', { ids: null })
    const extra = (list as { id: string; name: string }[]).filter((l) => l.name !== 'http').map((l) => l.id)
    if (extra.length) await this.#set('x:NetworkListener', { destroy: extra })
  }

  async #domainId(domain: string): Promise<string> {
    const id = (await this.#one('x:Domain/query', { filter: { name: domain } })).ids?.[0]
    if (!id) throw new JmapError('domain', `The mail server does not serve ${domain}.`)
    return id as string
  }

  async #accountId(user: string, domain: string): Promise<string | undefined> {
    const ids = (await this.#one('x:Account/query', { filter: { name: user } })).ids as string[]
    if (!ids.length) return undefined
    const { list } = await this.#one('x:Account/get', { ids, properties: ['id', 'emailAddress'] })
    return (list as { id: string; emailAddress: string }[]).find((a) => a.emailAddress === `${user}@${domain}`)?.id
  }

  /** Creates the mailbox if needed, then a password for this one device. */
  async addDevice(p: { user: string; name: string; domain: string; device: string }): Promise<string> {
    let account = await this.#accountId(p.user, p.domain)
    if (!account) {
      const r = await this.#set('x:Account', {
        create: { a: { '@type': 'User', domainId: await this.#domainId(p.domain), name: p.user, description: p.name, roles: { '@type': 'User' } } },
      })
      account = r.created.a.id as string
    }
    const r = await this.#set('x:AppPassword', {
      accountId: account,
      create: {
        p: {
          description: DEVICE + p.device, allowedIps: {},
          permissions: { '@type': 'Replace', permissions: Object.fromEntries(DEVICE_PERMISSIONS.map((x) => [x, true])) },
        },
      },
    })
    return r.created.p.secret as string
  }

  async devices(user: string, domain: string): Promise<Device[]> {
    const accountId = await this.#accountId(user, domain)
    if (!accountId) return []
    const { list } = await this.#one('x:AppPassword/get', { accountId, ids: null })
    return (list as { id: string; description: string; createdAt: string }[])
      .filter((d) => d.description.startsWith(DEVICE))
      .map((d) => ({ id: d.id, name: d.description.slice(DEVICE.length), createdAt: d.createdAt }))
  }

  async revokeDevice(user: string, domain: string, id: string): Promise<void> {
    await this.#set('x:AppPassword', { accountId: await this.#accountId(user, domain), destroy: [id] })
  }
}

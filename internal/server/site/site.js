// What a browser has around the conversations (app.js): news from the hub and
// what goes to it (chat.go), what was written and is not sent yet, the address,
// and notifications.
'use strict'
;(async () => {
  const at = JSON.parse(document.getElementById('state').textContent), root = document.getElementById('app'), ua = navigator.userAgent
  const os = /iPhone|iPad|iPod/.test(ua) || /Mac/.test(ua) && navigator.maxTouchPoints > 1 ? 'ios' : /Android/.test(ua) ? 'android' : /Mac/.test(ua) ? 'mac' : 'win'
  const phone = os === 'ios' || os === 'android', shell = /BatonDesk/.test(ua)
  const old = 'kept' in document.documentElement.dataset // from the last time, because there is no connection now (sw.js)
  const skew = old ? 0 : at.now - Date.now()
  const t = (s, ...a) => { let i = 0; return (at.words[s] ?? s).replace(/%[sd]/g, () => a[i++]) }
  let app

  const ask = async (path, body) => {
    // Somebody else may have signed in with this browser since. What is done here is only ever done as who the page is for.
    const as = { 'Baton-Me': at.me }, data = JSON.stringify(body), away = path === '/api/seen' || document.visibilityState === 'hidden' && data?.length < 2e4
    const r = await fetch(path, body === undefined ? { cache: 'no-store', headers: as } : { method: 'POST', headers: { ...as, 'Content-Type': 'application/json' }, body: data, keepalive: away })
    if (r.status === 401) location.replace('/')
    const d = await r.json().catch(() => ({}))
    if (!r.ok) throw Object.assign(new Error(d.error || r.statusText), { status: r.status })
    return d
  }
  const why = (e) => app.tip(e.status ? e.message : t('Could not reach the team server.'))

  // ---- What is new
  const saw = new Set(), local = new Map() // what was looked at here, and pictures that are on this device anyway
  const took = (d) => {
    for (const c of d.chats ?? []) { for (const k of ['nw', 'hits', 'named']) c[k] = c[k].filter((id) => !saw.has(id)) }
    for (const m of d.msgs ?? []) m.files?.forEach((f, i) => { if (f.pic) f.url = local.get(m.id)?.[i] ?? f.url })
    return d
  }
  let es, beat = 0, last = 0, lost = 0, waiting = []
  function listen() {
    es?.close(); beat = Date.now()
    es = new EventSource(`/events?tab=${at.tab}&last=${last}`)
    const here = () => { beat = Date.now(); clearTimeout(lost); lost = 0; app.line(true) }
    es.onopen = () => { here(); flush(); look() }
    es.addEventListener('here', here)
    es.addEventListener('again', fresh)
    es.onmessage = (e) => { here(); last = +e.lastEventId; const d = JSON.parse(e.data); app.take(took(d)); remember(); if (d.msgs.some((m) => m.f !== at.me)) ask('/api/got', { tab: at.tab, n: last }).catch(() => {}); tidy(); waiting.splice(0).forEach((f) => f()) }
    es.onerror = () => {
      lost ||= setTimeout(() => app.line(false), 3000)
      if (es.readyState === 2) setTimeout(() => ask('/api/chat?id=@ai').then(listen, (e) => e.status || listen()), 4000)
    }
  }
  // The hub does not know this page any more. What is being written is kept, except for files.
  const fresh = async () => { es.close(); if (app.busy) return setTimeout(fresh, 2000); await tell(); location.reload() }
  const alive = () => { if (es && document.visibilityState === 'visible' && (es.readyState === 2 || Date.now() - beat > 40000)) listen() }
  setInterval(alive, 10000)
  addEventListener('online', () => listen()); addEventListener('offline', () => app.line(false))
  addEventListener('pageshow', (e) => { if (e.persisted) listen() })

  // ---- What was seen
  const seen = new Map()
  let soon = 0
  const tell = async () => { soon = 0; for (const [c, ids] of [...seen]) { seen.delete(c); await ask('/api/seen', { c, ids: [...ids] }).catch((e) => { if (!e.status) seen.set(c, new Set([...ids, ...seen.get(c) ?? []])) }) } }
  const look = () => { soon ||= setTimeout(tell, 150) }

  // ---- What was written. It is kept on the device until the hub has it, also when the page is closed.
  const db = new Promise((yes, no) => { const r = indexedDB.open('baton', 1); r.onupgradeneeded = () => r.result.createObjectStore('out', { keyPath: 'id' }); r.onsuccess = () => yes(r.result); r.onerror = () => no(r.error); setTimeout(no, 2000) })
  db.catch(() => {})
  // null: this browser keeps nothing, as in a private window
  const store = async (f) => { try { const s = (await db).transaction('out', 'readwrite').objectStore('out'), r = f(s); return await new Promise((yes) => { r.onsuccess = () => yes(r.result); r.onerror = () => yes(null) }) } catch { return null } }
  const keep = (m, more) => store((s) => s.put({ id: m.id, me: at.me, ...more, m: { ...m, files: m.files?.map(({ n, s, pic, raw, up }) => ({ n, s, pic, raw, up })) } }))
  const out = [], held = new Map() // what waits to be sent, and until when it can be called back without a trace
  let busy = false, wait = 1000, again = 0
  const upload = async (f) => {
    const r = await fetch('/api/upload?name=' + encodeURIComponent(f.n), { method: 'POST', headers: { 'Baton-Me': at.me }, body: f.raw }).catch(async (e) => {
      // Either there is no network, or the file is not what it was when it was chosen
      if (await f.raw.arrayBuffer().then(() => true, () => false)) throw e
      throw Object.assign(new Error(t('%s was changed or is gone. Add it again.', f.n)), { status: 1 })
    }), d = await r.json().catch(() => ({}))
    if (!r.ok) throw Object.assign(new Error(d.error || r.statusText), { status: r.status })
    return d
  }
  const gone = (m) => { const i = out.indexOf(m); if (i >= 0) out.splice(i, 1); held.delete(m.id) }
  async function flush() {
    if (busy) return
    busy = true; clearTimeout(again)
    for (let m; (m = out.find((m) => !(held.get(m.id) > Date.now())));) {
      try {
        // Another page of this browser may have sent it, or taken it back
        const kept = await store((s) => s.get(m.id))
        if (kept === undefined) { gone(m); if (app.msg(m.id)?.wait) app.take({ drop: [m.id] }); continue }
        if (kept?.off) m.off = true
        if (!m.off) {
          for (const f of m.files ?? []) if (!f.up) { f.up = await upload(f); if (out.includes(m)) keep(m) }
          if (!out.includes(m)) continue
          m.tried = true
          const d = await ask('/api/send', { id: m.id, c: m.c, x: m.x, re: m.re, at: m.at, files: m.files?.map((f) => f.up), takes: m.takes, picks: m.picks })
          wait = 1000
          if (!m.off) {
            gone(m); store((s) => s.delete(m.id)); app.take(took(d))
            if (d.msgs.length && d.msgs[0].id !== m.id) app.take({ drop: [m.id] }) // another device had pressed the same button
            continue
          }
        }
        await ask('/api/unsay', { id: m.id }).catch((e) => { if (!e.status) throw e }) // if it is not there, it never arrived
        gone(m); store((s) => s.delete(m.id))
      } catch (e) {
        if (e.status === 401) break // the page is on its way to where one signs in, and this goes out after that
        if (!e.status || e.status >= 502 && e.status <= 504) { again = setTimeout(flush, wait = Math.min(wait * 2, 30000)); break }
        gone(m)
        if (m.off) { store((s) => s.delete(m.id)); continue }
        app.take({ msgs: [{ ...app.msg(m.id), wait: undefined, fail: true }] }); why(e); keep(m, { fail: true })
      }
    }
    busy = false
    const next = Math.min(...held.values())
    if (next < Infinity && next > Date.now()) setTimeout(flush, next - Date.now() + 10)
  }
  // Whoever leaves does not call it back any more
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'hidden' && held.size) { held.clear(); flush() } })
  const pictures = (m) => local.set(m.id, m.files?.map((f) => f.pic && (f.url ??= URL.createObjectURL(f.raw))))

  // ---- What was said last can be read without a connection too
  const shelf = 'caches' in window && !shell && (() => caches.open('baton-kept'))
  let later = 0
  const remember = () => { if (shelf) later ||= setTimeout(() => { later = 0; shelf().then((c) => c.put('/messages', new Response(JSON.stringify({ me: at.me, ...app.known })))).catch(() => {}) }, 3000) }

  // ---- The address. The list is at the bottom of the history, a conversation on it, and what belongs to one on that.
  const where = (kind, arg) => kind === 'c' ? '/c/' + arg.split('/').map(encodeURIComponent).join('/') : location.pathname
  let deep = 0, mine = false, then = null
  function push(kind, arg, i) {
    const s = { n: deep + 1, kind, arg, i }
    if (kind !== 'c' || !deep) { deep++; return history.pushState(s, '', where(kind, arg)) }
    const put = () => { deep = s.n = 1; history.replaceState(s, '', where(kind, arg)) }
    if (deep === 1) return put()
    then = put; history.go(1 - deep)
  }
  addEventListener('popstate', (e) => {
    if (then) { const f = then; then = null; return f() }
    const s = e.state ?? { n: 0 }, still = os === 'ios' && !mine; mine = false
    if (s.n < deep && app.shut()) return history.pushState({ ...s, n: deep, ...app.at }, '', where(app.at.kind, app.at.arg))
    while (deep > s.n) { deep--; app.pop(still || deep > s.n) }
    if (s.n > deep) try { app.go(s.kind, s.arg, { i: s.i, still: true }); deep = s.n } catch { history.back() }
  })
  async function open(path) {
    const [, kind, name] = /^\/([cm])\/([^?]+)/.exec(path) ?? [], id = decodeURIComponent(name ?? '')
    if (!kind) return deep && history.go(-deep)
    const there = () => kind === 'c' ? app.has(id) : app.msg(id)
    if (!there()) await new Promise((yes) => { waiting.push(yes); setTimeout(yes, 1500); alive() })
    if (!there()) location.href = path
    else if (kind === 'c') app.go('c', id); else app.go('c', app.msg(id).c, { m: id })
  }

  // ---- Notifications
  const able = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window && at.push && !shell
  let told = able ? undefined : true
  const told2 = async () => { const reg = await navigator.serviceWorker.getRegistration(); told = Notification.permission === 'denied' || Notification.permission === 'granted' && !!await reg?.pushManager.getSubscription(); app.list() }
  const bytes = (s) => Uint8Array.from(atob(s.replaceAll('-', '+').replaceAll('_', '/')), (c) => c.charCodeAt(0))
  async function ring() {
    try {
      if (await Notification.requestPermission() !== 'granted') return told2()
      await navigator.serviceWorker.register('/sw.js')
      const reg = await navigator.serviceWorker.ready
      const sub = await reg.pushManager.getSubscription() ?? await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(at.push) })
      const r = await fetch('/push', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ endpoint: sub.endpoint, keys: sub.toJSON().keys }) })
      if (!r.ok) { await sub.unsubscribe(); throw Object.assign(new Error((await r.json().catch(() => ({}))).error), { status: r.status }) }
      told2()
    } catch (e) { why(e.status ? e : { status: 1, message: t('This browser could not turn them on. Its reason: ') + e.message }) }
  }
  // What was seen, here or elsewhere, need not lie among the notifications any more.
  let unseen = []
  const tidy = async (open = unseen) => { for (const n of await (await navigator.serviceWorker?.getRegistration())?.getNotifications() ?? []) if (n.data?.talk ? !open.includes(n.data.talk) : n.tag === 'many' && !open.length) n.close() }
  const hello = () => {
    if (os === 'ios' && !able && !shell && !navigator.standalone && !/MicroMessenger/.test(ua)) return { text: t('To get notifications, put Baton on the Home Screen first.'), button: t('Show me how'), go: () => app.go('install') }
    return told === false ? { text: t('Should it ring when somebody writes to you?'), button: t('Turn on notifications'), go: ring } : null
  }
  if ('serviceWorker' in navigator && !shell) {
    navigator.serviceWorker.register('/sw.js').catch(() => {})
    navigator.serviceWorker.addEventListener('message', (e) => { if (e.data.open) open(e.data.open) })
  }
  // On an iPhone the app on the Home Screen does not share this browser's sign-in, and gets one of its own.
  if ('standalone' in navigator) document.querySelector('link[rel=manifest]').href = '/app.webmanifest?own'

  // ---- What the conversations ask of the device
  const draft = (c) => `draft ${at.me} ${c}`
  const copy = async (text) => {
    try { await navigator.clipboard.writeText(text) } catch {
      // Without https a browser has only this old way.
      const x = Object.assign(document.createElement('textarea'), { value: text }), was = document.activeElement
      x.className = 'sr'; root.append(x); x.select(); document.execCommand('copy'); x.remove(); was?.focus()
    }
  }
  const links = { teammate: { open: true }, computer: { user: at.me, use: 'computer' }, phone: { user: at.me, use: 'phone' } }
  const say = (...what) => { window.webkit?.messageHandlers?.baton?.postMessage(what); window.chrome?.webview?.postMessage(what) }
  let asked = ''
  const host = {
    os, me: at.me, t, team: at.team, shell, lang: at.lang || navigator.language, computer: at.computer, invites: at.admin,
    now: () => Date.now() + skew, awake: () => document.visibilityState === 'visible' && (phone || shell || document.hasFocus()),
    id: () => 'n-' + Array.from(crypto.getRandomValues(new Uint8Array(10)), (x) => 'abcdefghijklmnopqrstuvwxyz234567'[x & 31]).join(''),
    hello, push, back: () => { mine = true; history.back() }, hide: () => say('hide'),
    count: (n, open) => { document.title = n ? `(${n}) Baton` : 'Baton'; navigator[n ? 'setAppBadge' : 'clearAppBadge']?.(n).catch(() => {}); say('count', n); unseen = open },
    keep: (c, { x, re }) => { try { if (x || re) localStorage.setItem(draft(c), JSON.stringify({ x, re })); else localStorage.removeItem(draft(c)) } catch { /* nothing is kept */ } }, kept: (c) => { try { return JSON.parse(localStorage.getItem(draft(c))) } catch { return null } },
    undo: true, send: (m, button) => { pictures(m); if (button && !m.fail) held.set(m.id, Date.now() + 5000); if (!out.some((x) => x.id === m.id)) out.push(m); keep(m); flush() },
    drop: (id) => {
      const m = out.find((m) => m.id === id)
      if (m?.tried) { m.off = true; keep(m, { off: true }); return flush() } // it may have arrived
      if (m) gone(m)
      store((s) => s.delete(id))
    },
    unsay: (m) => ask('/api/unsay', { id: m.id }).catch((e) => { app.take({ msgs: [m] }); why(e) }),
    seen: (c, ids) => { const all = seen.get(c) ?? new Set(); seen.set(c, all); ids.forEach((id) => { all.add(id); saw.add(id) }); look(); tidy(unseen.filter((id) => id !== c)) },
    older: async (id, before, to) => { const d = took(await ask('/api/chat?' + new URLSearchParams({ id, before: before ?? '', to: to ?? '' }))); remember(); return d },
    files: async (id) => (await ask('/api/files?' + new URLSearchParams({ id }))).msgs,
    find: async (q) => { asked = q; await new Promise((yes) => setTimeout(yes, 140)); return asked === q ? (await ask('/api/find?' + new URLSearchParams({ q }))).msgs : [] },
    who: async (id) => (await ask('/api/who?' + new URLSearchParams({ id }))).who,
    link: (kind) => ask('/api/invites', links[kind]),
    share: async (l) => { if (phone && navigator.share) try { return void await navigator.share({ url: l.link }) } catch (e) { if (e.name === 'AbortError') return } await copy(l.link); return 'copied' },
    copy, file: (f) => { const a = Object.assign(document.createElement('a'), { href: f.url, download: f.n }); a.click() },
    project: async (name, who) => { const d = await ask('/api/project', { name, who }); app.take(took({ chats: d.chats })); return d.id },
    start: () => { location.href = '/start' }, team2: () => { location.href = '/team' },
  }

  // ---- Start
  if (shell) addEventListener('contextmenu', (e) => { if (!e.target.closest('input,textarea') && getSelection().isCollapsed) e.preventDefault() }) // it says “Reload”
  app = window.baton = Object.assign(Baton(root, host), { open })
  app.take(took(at.news))
  if (old) {
    const d = await shelf().then((c) => c.match('/messages')).then((r) => r?.json()).catch(() => null)
    if (d?.me === at.me) app.take(d)
    const [, kind, id] = /^\/([cm])\/(.+)/.exec(location.pathname) ?? [], what = id && decodeURIComponent(id)
    at.open = kind === 'c' && app.has(what) ? { c: what } : kind === 'm' && app.msg(what) ? { c: app.msg(what).c, m: what } : {}
    app.line(false)
  }
  if (location.pathname !== '/') history.replaceState(null, '', '/')
  if (at.open.c) { app.go('c', at.open.c, { m: at.open.m, still: true }); push('c', at.open.c) }
  store((s) => s.getAll()).then((all) => {
    for (const { m, me, fail, off } of (all ?? []).sort((a, b) => a.m.t - b.m.t)) {
      if (me !== at.me || out.some((x) => x.id === m.id) || app.msg(m.id)) continue
      if (!fail) out.push(Object.assign(m, { tried: true, off }))
      if (!off) { pictures(m); app.take({ msgs: [{ ...m, wait: fail ? undefined : true, fail }] }) }
    }
    flush()
  })
  listen(); app.ready(); tidy(); if (able) told2()
  for (const e of ['visibilitychange', 'focus']) (e === 'focus' ? window : document).addEventListener(e, () => { if (host.awake()) { app.see(); alive() } })
  // A window that opens gives the keyboard to the first field there is. It belongs to the conversation, or to nobody.
  if (shell) addEventListener('focus', () => setTimeout(() => { const f = root.querySelector('.say textarea'), on = document.activeElement; if (f) { if (on === document.body || on?.type === 'search') f.focus() } else if (on?.type === 'search' && !on.value) on.blur() }))
  // Safari lays its keyboard over the page
  const seenPart = window.visualViewport
  if (os === 'ios' && seenPart) {
    const fit = () => { root.style.setProperty('--tall', seenPart.height + 'px'); root.classList.toggle('typing', innerHeight - seenPart.height > 120); scrollTo(0, 0) }
    seenPart.addEventListener('resize', fit); seenPart.addEventListener('scroll', fit)
  }
})()

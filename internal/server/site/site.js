// What a browser has around the conversations (app.js): news from the hub and
// what goes to it (chat.go), what was written and is not sent yet, the address,
// and notifications. What it shares with the other pages is in baton.js.
'use strict'
;(async () => {
  const at = JSON.parse(document.getElementById('state').textContent), root = document.getElementById('app'), ua = navigator.userAgent
  const os = /iPhone|iPad|iPod/.test(ua) || /Mac/.test(ua) && navigator.maxTouchPoints > 1 ? 'ios' : /Android/.test(ua) ? 'android' : /Mac/.test(ua) ? 'mac' : 'win'
  const phone = os === 'ios' || os === 'android', shell = /BatonDesk/.test(ua)
  const old = 'kept' in document.documentElement.dataset // from the last time, because there is no connection now (sw.js)
  let app, skew = old ? 0 : at.now - Date.now()
  const t = (s, ...a) => put(at.words[s] ?? s, / ?%[sd] ?/, a)
  const failed = async (r) => { const d = await r.json().catch(() => ({})); if (!r.ok) throw Object.assign(new Error(d.error || t('Something went wrong on the server.')), { status: r.status }); return d }

  // An answer may be older than what the stream said while it was on its way. Then the stream is right.
  const heard = new Map()
  let asking = 0
  const newer = (id, since) => { const h = heard.get(id); return h?.at >= since && h.x }
  const sift = (d, since) => {
    if (d.msgs) d.msgs = d.msgs.map((m) => { const x = newer(m.id, since); return x ? { ...x, old: undefined } : m })
    if (d.chats) d.chats = d.chats.map((c) => { const x = newer('c ' + c.id, since); return x ? { ...x, more: c.more, asked: c.asked } : c })
    return d
  }
  // Somebody else may have signed in with this browser since. What is done here is only ever done as who the page is for.
  const as = { 'Baton-Me': at.me }, json = { ...as, 'Content-Type': 'application/json' }
  const ask = async (path, body) => {
    const since = performance.now(), data = JSON.stringify(body)
    asking++
    try {
      // A connection that says nothing any more is given up, and the next one tried
      const r = await fetch(path, { signal: AbortSignal.timeout(20000), ...body === undefined ? { cache: 'no-store', headers: as } : { method: 'POST', headers: json, body: data, keepalive: path === '/api/seen' } })
      if (r.status === 401) location.replace('/')
      return sift(await failed(r), since)
    } finally { if (!--asking) heard.clear() }
  }
  const why = (e) => app.tip(e.status ? e.message : t('Could not reach the server.'))

  // ---- What is new
  const saw = new Set(), local = new Map() // what was looked at here, and pictures that are on this device anyway
  const took = (d) => {
    for (const c of d.chats ?? []) { for (const k of ['nw', 'hits', 'named']) c[k] = c[k].filter((id) => !saw.has(id)) }
    for (const m of d.msgs ?? []) m.files?.forEach((f, i) => { if (f.pic) f.url = local.get(m.id)?.[i] ?? f.url })
    return d
  }
  let es, beat = 0, last = 0, lost = 0, waiting = []
  function listen() {
    if (!at.tab) return renew()
    es?.close(); beat = Date.now(); lost ||= setTimeout(() => app.line(false), 5000)
    es = new EventSource(`/events?tab=${at.tab}&last=${last}`)
    const here = () => { beat = Date.now(); clearTimeout(lost); lost = 0; app.line(true) }
    es.onopen = () => { here(); flush(); look(); adopt(true); setTimeout(adopt, 5000) }
    es.addEventListener('here', here)
    es.addEventListener('again', fresh)
    es.onmessage = (e) => { here(); last = +e.lastEventId; const d = took(JSON.parse(e.data))
      if (asking) { const at = performance.now(); d.msgs.forEach((x) => heard.set(x.id, { at, x })); d.chats?.forEach((x) => heard.set('c ' + x.id, { at, x })) }
      app.take(d); remember(); if (d.msgs.some((m) => m.f !== at.me)) ask('/api/got', { tab: at.tab, n: last }).catch(() => {}); tidy(); waiting.splice(0).forEach((f) => f()) }
    es.onerror = () => {
      lost ||= setTimeout(() => app.line(false), 3000)
      if (es.readyState === 2) setTimeout(() => ask('/api/got', { tab: at.tab, n: last }).then(listen, (e) => e.status === 401 || listen()), 4000)
    }
  }
  // The hub does not know this page any more, or the page is one that was kept. It goes on with what there is now.
  let renewing = false, late = false
  const fresh = () => { at.tab = ''; listen() }
  async function renew() {
    if (renewing) return
    renewing = true; es?.close(); es = null
    try {
      await tell()
      const d = await ask('/api/open?' + new URLSearchParams(app.place))
      late = d.version !== at.version; skew = d.now - Date.now()
      await app.anew(took(d.news)); at.tab = d.tab; last = 0; remember()
    } catch (e) { app.line(false); if (e.status !== 401) setTimeout(listen, 4000) }
    renewing = false
    if (at.tab) listen()
  }
  // Baton itself is newer now. What is being written is kept, except for files.
  setInterval(() => { if (late && !app.busy && !out.length) location.reload() }, 3000)
  const alive = () => { if (es && document.visibilityState === 'visible' && (es.readyState === 2 || Date.now() - beat > 22000)) listen() }
  setInterval(alive, 5000)
  addEventListener('online', () => listen()); addEventListener('offline', () => app.line(false))
  addEventListener('pageshow', (e) => { if (e.persisted) listen() })

  // ---- What was seen
  const seen = new Map()
  let soon = 0
  const tell = async () => { soon = 0; for (const [c, ids] of [...seen]) { seen.delete(c); await ask('/api/seen', { c, ids: [...ids] }).catch((e) => { if (!e.status || e.status >= 500) { seen.set(c, new Set([...ids, ...seen.get(c) ?? []])); soon ||= setTimeout(tell, 8000) } }) } }
  const look = () => { soon ||= setTimeout(tell, 150) }

  // ---- What was written. It is kept on the device until the hub has it, also when the page is closed.
  const keep = async (m, more) => { m.kept = !!await store((s) => s.put({ id: m.id, me: at.me, ...more, m: { ...m, files: m.files?.map(({ n, s, pic, raw, up }) => ({ n, s, pic, raw, up })) } })) || m.kept }
  const out = [] // what waits to be sent
  const busy = new Set() // the conversations in which something is on its way
  let wait = 1000, again = 0
  const upload = async (f) => {
    const r = await fetch('/api/upload?name=' + encodeURIComponent(f.n), { method: 'POST', headers: as, body: f.raw, signal: AbortSignal.timeout(30000 + f.s / 20) }).catch(async (e) => {
      // Either there is no network, or the file is not what it was when it was chosen
      if (await f.raw.arrayBuffer().then(() => true, () => false)) throw e
      throw Object.assign(new Error(t('%s was changed or is gone. Add it again.', f.n)), { status: 1 })
    })
    return failed(r)
  }
  const parcel = (m) => ({ id: m.id, c: m.c, x: m.x, re: m.re, at: m.at, files: m.files?.map((f) => f.up) })
  const gone = (m) => { const i = out.indexOf(m); if (i >= 0) out.splice(i, 1) }
  // One after the other in each conversation. A file that takes long holds up only what comes after it there.
  const flush = () => { clearTimeout(again); for (const c of new Set(out.map((m) => m.c))) carry(c) }
  async function carry(c) {
    if (busy.has(c)) return
    busy.add(c)
    for (let m; (m = out.find((m) => m.c === c));) {
      try {
        const kept = await store((s) => s.get(m.id))
        // Another page of this browser may have sent it, or taken it back. Not so on a device that is
        // full: that keeps nothing, and this page has it alone.
        if (kept === undefined && m.kept) { gone(m); if (app.msg(m.id)?.wait) app.take({ drop: [m.id] }); continue }
        if (kept?.off) m.off = true
        if (!m.off) {
          for (const f of m.files ?? []) if (!f.up) { f.up = await upload(f); if (out.includes(m)) keep(m) }
          if (!out.includes(m)) continue
          m.tried = true
          const d = await ask('/api/send', parcel(m))
          wait = 1000
          if (!m.off) {
            gone(m); store((s) => s.delete(m.id)); app.take(took(d)); if (d.missed) app.tip(t('%s did not get this message.', d.missed))
            continue
          }
        }
        // Also when it did not arrive: the hub sees to it that it does not arrive later
        await ask('/api/unsay', { id: m.id })
        gone(m); store((s) => s.delete(m.id)); if (m.sent) app.take({ msgs: [{ ...m, gone: true, off: undefined }] })
      } catch (e) {
        if (e.status === 401) break // the page is on its way to where one signs in, and this goes out after that
        if (!e.status || e.status === 429 || m.off && e.status >= 500 || e.status >= 502 && e.status <= 504) { again = setTimeout(flush, wait = Math.min(wait * 2, 30000)); break }
        gone(m)
        if (e.status === 410) { store((s) => s.delete(m.id)); app.take({ drop: [m.id] }); continue } // taken back in another window
        // It cannot be taken back any more, because somebody works on it already. Then it stands
        if (m.off) { store((s) => s.delete(m.id)); why(e); await ask('/api/chat?' + new URLSearchParams({ id: m.c, to: m.id })).then((d) => app.take(took({ msgs: d.msgs.filter((x) => x.id === m.id) }))).catch(() => {}); continue }
        app.take({ msgs: [{ ...app.msg(m.id), wait: undefined, fail: true }] }); why(e); keep(m, { fail: true })
      }
    }
    busy.delete(c)
  }
  // The page may end here, so all that can go goes at once. If it is there again, it asks whether that arrived.
  let left = ''
  const leave = () => {
    tell()
    const all = out.filter((m) => !m.off && (m.files ?? []).every((f) => f.up)), which = all.map((m) => m.id).join()
    if (left === which) return // it is told twice that the page ends
    left = which; setTimeout(() => { left = '' }, 2000)
    all.forEach((m) => { m.tried = true })
    fetch('/api/send', { method: 'POST', headers: json, body: JSON.stringify({ all: all.map(parcel) }), keepalive: true }).catch(() => {}); flush()
  }
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'hidden') leave() })
  addEventListener('pagehide', leave)
  const pictures = (m) => local.set(m.id, m.files?.map((f) => f.pic && (f.url ??= URL.createObjectURL(f.raw))))

  // What was written here before, or in another window that is closed by now, goes out from this one.
  // What was answered in a notification (sw.js) has no window, and goes out at once.
  const adopt = (now) => store((s) => s.getAll()).then((all) => {
    for (let { m, me, fail, off, rung } of (all ?? []).sort((a, b) => a.m.t - b.m.t)) {
      if (me !== at.me || now && !rung || out.some((x) => x.id === m.id)) continue
      const had = app.msg(m.id)
      if (had?.fail && !off) continue
      if (had && !off) { store((s) => s.delete(m.id)); continue } // it did arrive
      // What was answered so long ago may not be meant any more. It is there to be sent with a tap.
      const old = rung && Date.now() - m.t > 432e5; fail ||= old
      if (old) keep(m, { fail })
      if (!fail) out.push(Object.assign(m, { tried: true, off, kept: true }))
      if (off) app.take(m.sent ? { msgs: [{ ...m, gone: true }] } : { drop: [m.id] })
      else { pictures(m); app.take({ msgs: [{ ...m, wait: fail ? undefined : true, fail }] }) }
    }
    flush()
  })

  // ---- What was said last can be read without a connection too
  const shelf = 'caches' in window && !shell && (() => caches.open('baton-kept'))
  let later = 0
  const remember = (soon) => { if (shelf) later ||= setTimeout(() => { later = 0; shelf().then((c) => c.put('/messages', new Response(JSON.stringify({ me: at.me, ...app.known })))).catch(() => {}) }, soon ? 200 : 3000) }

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
  async function ring() {
    try {
      if (await Notification.requestPermission() !== 'granted') return told2()
      await enroll(at.push, as); told2()
    } catch (e) { why(e.status ? e : { status: 1, message: t('This browser could not turn them on. Its reason: ') + e.message }) }
  }
  // What was seen, here or elsewhere, need not lie among the notifications any more.
  let unseen = []
  const tidy = async (open = unseen) => { for (const n of await (await navigator.serviceWorker?.getRegistration())?.getNotifications() ?? []) if (n.data?.talk ? !open.includes(n.data.talk) : n.tag === 'many' && !open.length) n.close() }
  // Who does not want them now is not asked again. They stay among the devices, on the page with the people.
  const hello = () => {
    try { if (localStorage.getItem(`later ${at.me}`)) return null } catch { /* nothing is kept */ }
    const later = () => { try { localStorage.setItem(`later ${at.me}`, '1') } catch { told = true } }
    if (os === 'ios' && !able && !shell && !navigator.standalone && !/MicroMessenger/.test(ua)) return { text: t('To get notifications, put Baton on the Home Screen first.'), button: t('Show me how'), go: () => app.go('install'), later }
    return told === false ? { text: t('Do you want a notification when somebody writes to you?'), button: t('Turn on notifications'), go: ring, later } : null
  }
  if ('serviceWorker' in navigator && !shell) {
    navigator.serviceWorker.register('/sw.js').catch(() => {})
    navigator.serviceWorker.addEventListener('message', (e) => { if (e.data.open) open(e.data.open); adopt(true) })
  }
  // On an iPhone the app on the Home Screen does not share this browser's sign-in, and gets one of its own.
  if ('standalone' in navigator) document.querySelector('link[rel=manifest]').href = '/app.webmanifest?own'

  // ---- What the conversations ask of the device
  const draft = (c) => `draft ${at.me} ${c}`, parse = (s) => { try { return JSON.parse(s) } catch { return null } }
  addEventListener('storage', (e) => { if (e.key?.startsWith(draft(''))) app.drafted(e.key.slice(draft('').length), parse(e.oldValue), parse(e.newValue)) })
  const copy = async (text) => {
    try { await navigator.clipboard.writeText(text) } catch {
      // Without https a browser has only this old way.
      const x = Object.assign(document.createElement('textarea'), { value: text }), was = document.activeElement
      x.className = 'sr'; root.append(x); x.select(); document.execCommand('copy'); x.remove(); was?.focus()
    }
  }
  // The people and devices come from the hub as it is (team.html), and stands here like any other page.
  const team = async (el, form) => {
    try {
      const r = await fetch(form?.getAttribute('action') ?? '/team', { method: form ? 'POST' : 'GET', headers: { ...as, Accept: 'text/html', 'Baton-Part': '1' }, body: form && new URLSearchParams(new FormData(form)), signal: AbortSignal.timeout(20000) })
      const d = new DOMParser().parseFromString(await r.text(), 'text/html'), info = $('.info', d), box = $('.info', el)
      if (r.status === 401 || r.ok && !info) return location.replace('/')
      if (!r.ok) throw Object.assign(new Error($('.sheet p', d)?.textContent || t('Something went wrong on the server.')), { status: r.status })
      box.replaceChildren(...info.children)
      const bells = $('#alerts', box), save = $('.btn', box), was = save.textContent; if (bells) bell(bells, told2)
      save.form.addEventListener('input', () => { save.disabled = false; save.textContent = was })
      if (form?.getAttribute('action') === '/team/me') { save.textContent = t('Saved'); setTimeout(() => { save.textContent = was }, 1600) }
    } catch (e) { if (!form && !e.status) throw e; why(e) }
  }
  root.addEventListener('submit', (e) => {
    const f = e.target, to = f.getAttribute('action') ?? ''
    if (to !== '/out' && !to.startsWith('/team/')) return
    e.preventDefault(); e.stopPropagation()
    if (to === '/out') return store((s) => s.getAll()).then((all) => {
      // Also what was written in another window of this browser
      const n = all?.filter((x) => x.me === at.me).length ?? app.unsent.length
      if (confirm(n ? t('Not sent yet: %d. Whoever signs out here loses that. Sign out?', n) : f.dataset.sure)) f.submit()
    })
    if (!f.dataset.sure || confirm(f.dataset.sure)) team(f.closest('.page'), f)
  })
  const links = { somebody: { open: true, shown: true }, computer: { user: at.me, use: 'computer' }, phone: { user: at.me, use: 'phone' } }
  const say = (...what) => { window.webkit?.messageHandlers?.baton?.postMessage(what); window.chrome?.webview?.postMessage(what) }
  let asked = ''
  const host = {
    os, me: at.me, t, shell, lang: at.lang || navigator.language, invites: true,
    now: () => Date.now() + skew, awake: () => document.visibilityState === 'visible' && (phone || shell || document.hasFocus()),
    id: () => 'n-' + Array.from(crypto.getRandomValues(new Uint8Array(10)), (x) => 'abcdefghijklmnopqrstuvwxyz234567'[x & 31]).join(''),
    hello, push, back: () => { mine = true; history.back() }, hide: () => say('hide'),
    count: (n, open) => { document.title = n ? `(${n}) Baton` : 'Baton'; navigator[n ? 'setAppBadge' : 'clearAppBadge']?.(n).catch(() => {}); say('count', n); unseen = open },
    keep: (c, { x, re, q }) => { try { if (x || re) localStorage.setItem(draft(c), JSON.stringify({ x, re, q })); else localStorage.removeItem(draft(c)) } catch { /* nothing is kept */ } }, kept: (c) => { try { return parse(localStorage.getItem(draft(c))) } catch { return null } },
    send: (m) => { pictures(m); if (!out.some((x) => x.id === m.id)) out.push(m); keep(m); flush() },
    drop: (id) => {
      const m = out.find((m) => m.id === id)
      if (m?.tried) { m.off = true; keep(m, { off: true }); return flush() } // it may have arrived
      if (m) gone(m)
      store((s) => s.delete(id))
    },
    unsay: (m) => {
      const x = out.find((x) => x.id === m.id) ?? { ...m }; Object.assign(x, { off: true, sent: true }) // the answer to sending it may still be on its way
      if (!out.includes(x)) out.push(x); keep(x, { off: true }); flush()
    },
    seen: (c, ids) => { const all = seen.get(c) ?? new Set(); seen.set(c, all); ids.forEach((id) => { all.add(id); saw.add(id) }); look(); tidy(unseen.filter((id) => id !== c)) },
    older: async (id, before, to) => { const d = took(await ask('/api/chat?' + new URLSearchParams({ id, before: before ?? '', to: to ?? '' }))); remember(); return d },
    files: async (id) => (await ask('/api/files?' + new URLSearchParams({ id }))).msgs,
    find: async (q) => { asked = q; await new Promise((yes) => setTimeout(yes, 140)); return asked === q ? (await ask('/api/find?' + new URLSearchParams({ q }))).msgs : [] },
    who: async (id) => (await ask('/api/who?' + new URLSearchParams({ id }))).who,
    link: (kind, room) => ask('/api/invites', { ...links[kind], room }),
    // Until now an invite was only looked at, and nobody else sees it in the list
    share: async (l) => { ask('/api/invites/given', { link: l.link }).catch(() => {}); if (phone && navigator.share) try { return void await navigator.share({ url: l.link }) } catch (e) { if (e.name === 'AbortError') return } await copy(l.link); return 'copied' },
    copy, file: (f) => { const a = Object.assign(document.createElement('a'), { href: f.url, download: f.n }); a.click() },
    text: (f) => ask(f.url + '?text'),
    project: async (name, who) => { const d = await ask('/api/project', { name, who }); app.take(took({ chats: d.chats })); return d.id },
    added: async (id, who) => app.take(took({ chats: (await ask('/api/project/add', { id, who })).chats })),
    quit: async (id, name) => { if (!confirm(t('Leave “%s”? You no longer see what is written there, and come back only when somebody adds you.', name))) return; await ask('/api/project/leave', { id }); app.take({ gone: [id] }) },
    home: () => history.go(-deep),
    // On a phone, and in the app on a computer, there is nothing to connect here
    start: phone || shell ? null : () => { location.href = '/start?more=' + at.computers }, about: team,
  }

  // ---- Start
  if (shell) addEventListener('contextmenu', (e) => { if (!e.target.closest('input,textarea') && getSelection().isCollapsed) e.preventDefault() }) // it says “Reload”
  app = window.baton = Object.assign(Baton(root, host), { open })
  if (!old) app.take(took(at.news))
  else {
    // What was kept last is newer than the page
    const d = await shelf().then((c) => c.match('/messages')).then((r) => r?.json()).catch(() => null)
    app.take(d?.me === at.me ? d : took(at.news))
    const [, kind, id] = /^\/([cm])\/(.+)/.exec(location.pathname) ?? [], what = id && decodeURIComponent(id)
    at.open = kind === 'c' && app.has(what) ? { c: what } : kind === 'm' && app.msg(what) ? { c: app.msg(what).c, m: what } : {}
    at.tab = ''; app.line(false)
  }
  const again2 = history.state?.n === 1 && history.state.kind === 'c' && at.open.c === history.state.arg // loaded once more: the list lies under it already
  // So it does under any other page, which is not there any more
  if (history.state?.n && !again2) await new Promise((yes) => { then = yes; history.go(-history.state.n); setTimeout(() => { then = null; yes() }, 1000) })
  if (location.pathname !== '/' && !again2) history.replaceState(null, '', '/')
  if (at.open.p) { app.go(at.open.p, undefined, { still: true }); push(at.open.p) }
  if (at.open.c) { app.go('c', at.open.c, { m: at.open.m, still: true }); if (again2) deep = 1; else push('c', at.open.c) }
  adopt()
  // It is opened without a connection some day, perhaps the next time
  if (shelf && !old && 'serviceWorker' in navigator) { remember(true); shelf().then(async (c) => { if (!await c.match('/')) { const r = await fetch('/', { headers: { Accept: 'text/html' } }); if (r.headers.get('Baton-App')) await c.put('/', r) } }).catch(() => {}) }
  listen(); if (at.tab) app.ready(); tidy(); if (able) told2()
  if (!phone && document.activeElement === document.body) $('.home', root).focus({ preventScroll: true }) // so that the keys work from the start
  for (const e of ['visibilitychange', 'focus']) (e === 'focus' ? window : document).addEventListener(e, () => { if (host.awake()) { app.see(); alive() } })
  // A window that opens gives the keyboard to the first field there is. It belongs to the conversation, or to nobody.
  if (shell) addEventListener('focus', () => setTimeout(() => { const f = root.querySelector('.say textarea'), on = document.activeElement; if (f) { if (on === document.body || on?.type === 'search') f.focus() } else if (on?.type === 'search' && !on.value) on.blur() }))
  // Safari lays its keyboard over the page. An app on the Home Screen may also say that the window is smaller
  // then, so what counts is how much of it was seen before.
  const seenPart = window.visualViewport
  // An iPhone paints what is behind its clock like a wide box that is fixed at the top, and looks at it again only
  // when that is another one. So there is one, and a new one whenever light and dark change.
  if (root.classList.contains('iphone')) {
    const strip = () => { $('.strip', root)?.remove(); const e = document.createElement('div'); e.className = 'strip'; root.append(e) }
    strip(); matchMedia('(prefers-color-scheme:dark)').addEventListener('change', strip)
  }
  if (os === 'ios' && seenPart) {
    let wide = innerWidth, most = Math.max(innerHeight, seenPart.height)
    const fit = () => {
      if (seenPart.scale > 1.01) return // somebody looks at it from closer
      // Turned with the keyboard open: how much there is without it shows once it is closed
      if (wide !== innerWidth) { wide = innerWidth; most = root.classList.contains('typing') ? seenPart.height + 121 : 0 }
      most = Math.max(most, seenPart.height)
      root.style.setProperty('--tall', seenPart.height + 'px'); root.classList.toggle('typing', most - seenPart.height > 120 && !!document.activeElement?.matches('input,textarea')); scrollTo(0, 0)
    }
    seenPart.addEventListener('resize', fit); seenPart.addEventListener('scroll', fit)
  }
})()

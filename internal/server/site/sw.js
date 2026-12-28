// Runs when the page is closed: shows notifications, sends what is answered in one,
// and has the conversations as they were last, so that they are there before the network is.
const keep = 'baton-@S@', kept = 'baton-kept', out = 'baton-out'
self.addEventListener('install', (e) => e.waitUntil(caches.open(keep).then((c) => c.addAll(['/offline', '@S@/app.css', '@S@/app.js', '@S@/site.js', '@S@/baton.js', '@S@/pictures.js', '@S@/icon.svg'])).then(() => self.skipWaiting())))
self.addEventListener('activate', (e) => e.waitUntil(caches.keys().then((all) => Promise.all(all.filter((k) => ![keep, kept, out].includes(k)).map((k) => caches.delete(k)))).then(() => self.clients.claim())))
self.addEventListener('fetch', (e) => {
  const u = new URL(e.request.url)
  if (e.request.mode === 'navigate' && e.request.method === 'GET') e.respondWith(page(e, u))
  else if (e.request.mode === 'navigate' && u.pathname === '/out') e.respondWith(caches.open(out).then(forget).then(() => Response.redirect('/', 303)))
  // In another language: what was kept is not right any more
  else if (e.request.mode === 'navigate') e.respondWith(caches.open(kept).then((c) => c.delete('/')).then(() => fetch(e.request)).catch(() => caches.match('/offline')))
  else if (u.origin === location.origin && u.pathname.startsWith('@S@/')) e.respondWith(caches.match(e.request).then((r) => r ?? fetch(e.request)))
  else if (e.request.keepalive) e.respondWith(fetch(e.request)) // left to the browser, it is lost when the page ends just then
})
// The pages have the same (baton.js)
const forget = () => Promise.all([caches.delete(kept), new Promise((yes) => {
  const r = indexedDB.open('baton-last', 1), all = ['talks', 'pictures']; r.onerror = yes; r.onupgradeneeded = () => all.forEach((x) => r.result.createObjectStore(x))
  r.onsuccess = () => { const t = r.result.transaction(all, 'readwrite'); all.forEach((x) => t.objectStore(x).clear()); t.oncomplete = t.onabort = () => { r.result.close(); yes() } }
})])
// Whoever signs out may have no connection. Then nothing opens here before the hub has heard of it. It may not
// have been heard that it did, and then it does not know this browser any more.
const quit = () => fetch('/out', { method: 'POST', headers: { 'Baton-Kept': 'gone' }, redirect: 'manual', signal: AbortSignal.timeout(20000) }).then((r) => (r.type === 'opaqueredirect' || r.status < 500) && caches.delete(out).then(() => true)).catch(() => false)
const plain = (r) => { const h = new Headers(r.headers); h.delete('Content-Encoding'); h.delete('Content-Length'); return h }
// What was kept comes first, and the page itself asks what is new since (site.js: renew). Nobody waits for
// a network that may say nothing for minutes. An address that ends in ?now is asked of the server.
const page = async (e, u) => {
  if (await caches.has(out)) {
    const done = quit(); e.waitUntil(done)
    if (!await Promise.race([done, new Promise((yes) => setTimeout(yes, 5000))])) return caches.match('/offline')
  }
  const talks = /^\/(c\/.*|m\/[^/]+|team)?$/.test(u.pathname) && !u.search
  // An iPhone always opens the app on its Home Screen at the invite it was put there with
  const r = (talks || u.pathname === '/join' && u.search === '?app') && await Promise.race([caches.match('/', { cacheName: kept }), new Promise((yes) => setTimeout(yes, 1500))])
  if (r) {
    // It may be from before an update, and what belongs to it is here only as it is now
    return new Response((await r.text()).replace('<html ', '<html data-kept ').replace(/\/static\/[0-9a-f]{12}\//g, '@S@/'), { headers: plain(r) })
  }
  const stop = new AbortController(), slow = setTimeout(() => stop.abort(), 20000)
  try {
    const r = await fetch(e.request, { signal: stop.signal })
    if (r.headers.get('Baton-App')) { const copy = r.clone(); e.waitUntil(copy.text().then(async (x) => (await caches.open(kept)).put('/', new Response(x, { headers: plain(r) }))).catch(() => {})) }
    else if (u.pathname === '/' && r.ok || r.status === 401) e.waitUntil(forget()) // whoever is not signed in any more leaves nothing here
    return r
  } catch { return caches.match('/offline') } finally { clearTimeout(slow) }
}
self.addEventListener('push', (e) => {
  const d = e.data.json(), n = d.notification, x = n.data ?? {}
  // A notification takes the place of the last one about the same conversation, and still makes itself heard.
  const actions = x.reply ? [{ action: 'reply', type: 'text', title: x.reply, placeholder: x.reply }] : []
  e.waitUntil(Promise.all([
    self.registration.showNotification(n.title, { body: n.body, tag: n.tag, renotify: !!n.tag, lang: n.lang, icon: '@S@/icon-192.png', badge: '@S@/badge.png', data: { ...x, to: n.navigate }, actions }),
    // How one looks was shown when they were turned on, and is no message
    x.id && self.registration.getNotifications({ tag: 'on' }).then((all) => all.forEach((n) => n.close())),
    d.app_badge && self.navigator.setAppBadge?.(+d.app_badge).catch(() => {}),
    x.id && fetch('/api/got', { method: 'POST', headers: { 'Content-Type': 'application/json', 'Baton-Me': x.me }, body: JSON.stringify({ id: x.id }) }).catch(() => {}),
  ]))
})
const open = async (to) => {
  const all = await self.clients.matchAll({ type: 'window' }), c = all.find((c) => c.visibilityState === 'visible') ?? all[0]
  if (!c) return self.clients.openWindow(to)
  const at = new URL(to)
  if (/^\/($|[cm]\/)/.test(new URL(c.url).pathname)) c.postMessage({ open: at.pathname }); else await c.navigate(to)
  return c.focus()
}
// What is written in one, until the hub has it. The page has the same store (site.js).
const store = (f) => new Promise((yes) => {
  const r = indexedDB.open('baton', 1); r.onerror = yes; r.onupgradeneeded = () => r.result.createObjectStore('out', { keyPath: 'id' })
  r.onsuccess = () => { const s = r.result.transaction('out', 'readwrite'); f(s.objectStore('out')); s.oncomplete = s.onabort = () => { r.result.close(); yes() } }
})
const send = async (n, x) => {
  const id = 'n-' + Array.from(crypto.getRandomValues(new Uint8Array(10)), (x) => 'abcdefghijklmnopqrstuvwxyz234567'[x & 31]).join(''), d = n.data
  // First of all, because a browser may stop this at any time. It may also arrive although it looks as if
  // it did not. The page sends it again as the same message, when it is opened (site.js: adopt).
  await store((s) => s.put({ id, me: d.me, rung: true, m: { id, c: d.talk, f: d.me, t: Date.now(), x, wait: true } }))
  const no = await fetch('/api/send', { method: 'POST', headers: { 'Content-Type': 'application/json', 'Baton-Me': d.me }, body: JSON.stringify({ id, c: d.talk, x, seen: d.id }), signal: AbortSignal.timeout(20000) }).then((r) => r.ok ? 0 : r.status, () => 500)
  if (no < 500) await store((s) => s.delete(id))
  if (no) return self.registration.showNotification(n.title, { body: `${no < 500 ? d.failed : d.later ?? d.failed}\n${x}`, tag: n.tag, icon: n.icon, badge: n.badge, data: d })
}
self.addEventListener('notificationclick', (e) => {
  const n = e.notification, d = n.data
  n.close()
  if (e.action === 'reply' && e.reply) e.waitUntil(send(n, e.reply))
  else e.waitUntil(open(d.to))
})

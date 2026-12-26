// Runs when the page is closed: shows notifications, sends what is answered in one,
// and has the conversations as they were last when there is no connection.
const keep = 'baton-@S@', kept = 'baton-kept'
self.addEventListener('install', (e) => e.waitUntil(caches.open(keep).then((c) => c.addAll(['/offline', '@S@/app.css', '@S@/app.js', '@S@/site.js', '@S@/baton.js', '@S@/icon.svg'])).then(() => self.skipWaiting())))
self.addEventListener('activate', (e) => e.waitUntil(caches.keys().then((all) => Promise.all(all.filter((k) => k !== keep && k !== kept).map((k) => caches.delete(k)))).then(() => self.clients.claim())))
self.addEventListener('fetch', (e) => {
  const u = new URL(e.request.url)
  if (e.request.mode === 'navigate' && e.request.method === 'GET') e.respondWith(page(e, u.pathname))
  else if (u.origin === location.origin && u.pathname.startsWith('@S@/')) e.respondWith(caches.match(e.request).then((r) => r ?? fetch(e.request)))
  else if (e.request.keepalive) e.respondWith(fetch(e.request)) // left to the browser, it is lost when the page ends just then
})
const page = async (e, path) => {
  const talks = /^\/(c\/.*|m\/[^/]+|team)?$/.test(path)
  try {
    const r = await fetch(e.request)
    // Whoever is not signed in any more leaves nothing here.
    if (talks && r.headers.get('Baton-App')) { const copy = r.clone(); e.waitUntil(caches.open(kept).then((c) => c.put('/', copy))) } else if (path === '/') e.waitUntil(caches.delete(kept))
    return r
  } catch {
    const r = talks && await (await caches.open(kept)).match('/')
    if (!r) return caches.match('/offline')
    const head = new Headers(r.headers); head.delete('Content-Encoding'); head.delete('Content-Length')
    return new Response((await r.text()).replace('<html ', '<html data-kept '), { headers: head })
  }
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

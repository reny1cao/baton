// Runs when the page is closed: shows notifications, sends what is answered in one,
// and has a page of our own without a connection.
const keep = 'baton-@S@'
self.addEventListener('install', (e) => e.waitUntil(caches.open(keep).then((c) => c.addAll(['/offline', '@S@/app.css', '@S@/baton.js', '@S@/icon.svg'])).then(() => self.skipWaiting())))
self.addEventListener('activate', (e) => e.waitUntil(caches.keys().then((all) => Promise.all(all.filter((k) => k !== keep).map((k) => caches.delete(k)))).then(() => self.clients.claim())))
self.addEventListener('fetch', (e) => {
  const u = new URL(e.request.url)
  if (e.request.mode === 'navigate' && e.request.method === 'GET') e.respondWith(fetch(e.request).catch(() => caches.match('/offline')))
  else if (u.origin === location.origin && u.pathname.startsWith('@S@/')) e.respondWith(caches.match(e.request).then((r) => r ?? fetch(e.request)))
})
self.addEventListener('push', (e) => {
  const d = e.data.json(), n = d.notification, x = n.data ?? {}
  // A notification takes the place of the last one about the same conversation, and still makes itself heard.
  const actions = x.options?.length ? x.options.map((title, i) => ({ action: 'pick' + i, title })) : x.reply ? [{ action: 'reply', type: 'text', title: x.reply, placeholder: x.reply }] : []
  e.waitUntil(Promise.all([
    self.registration.showNotification(n.title, { body: n.body, tag: n.tag, renotify: !!n.tag, lang: n.lang, icon: '@S@/icon-192.png', badge: '@S@/badge.png', data: { ...x, to: n.navigate }, actions }),
    d.app_badge && self.navigator.setAppBadge?.(+d.app_badge).catch(() => {}),
  ]))
})
const open = async (to) => {
  const all = await self.clients.matchAll({ type: 'window' }), c = all.find((c) => c.visibilityState === 'visible') ?? all[0]
  if (!c) return self.clients.openWindow(to)
  const at = new URL(to)
  if (/^\/($|[cm]\/)/.test(new URL(c.url).pathname)) c.postMessage({ open: at.pathname }); else await c.navigate(to)
  return c.focus()
}
const send = async (n, x, picks) => {
  const id = 'n-' + Array.from(crypto.getRandomValues(new Uint8Array(10)), (x) => 'abcdefghijklmnopqrstuvwxyz234567'[x & 31]).join(''), d = n.data
  try {
    const r = await fetch('/api/send', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id, c: d.talk, x, picks, seen: d.id }) })
    if (!r.ok) throw r
  } catch { return self.registration.showNotification(n.title, { body: `${d.failed}\n${x}`, tag: n.tag, icon: n.icon, badge: n.badge, data: d }) }
}
self.addEventListener('notificationclick', (e) => {
  const n = e.notification, d = n.data
  n.close()
  if (e.action === 'reply' && e.reply) e.waitUntil(send(n, e.reply))
  else if (e.action.startsWith('pick')) e.waitUntil(send(n, d.options[+e.action.slice(4)], d.id))
  else e.waitUntil(open(d.to))
})

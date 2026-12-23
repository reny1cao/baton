// Runs when the page is closed: shows notifications, and a page of our own without a connection.
const keep = 'baton-@S@'
self.addEventListener('install', (e) => e.waitUntil(caches.open(keep).then((c) => c.addAll(['/offline', '@S@/baton.css', '@S@/baton.js', '@S@/icon.svg', '@S@/archivo.woff2'])).then(() => self.skipWaiting())))
self.addEventListener('activate', (e) => e.waitUntil(caches.keys().then((all) => Promise.all(all.filter((k) => k !== keep).map((k) => caches.delete(k)))).then(() => self.clients.claim())))
self.addEventListener('fetch', (e) => {
  const u = new URL(e.request.url)
  if (e.request.mode === 'navigate' && e.request.method === 'GET') e.respondWith(fetch(e.request).catch(() => caches.match('/offline')))
  else if (u.origin === location.origin && u.pathname.startsWith('@S@/')) e.respondWith(caches.match(e.request).then((r) => r ?? fetch(e.request)))
})
self.addEventListener('push', (e) => {
  const d = e.data.json(), n = d.notification
  e.waitUntil(Promise.all([
    self.registration.showNotification(n.title, { body: n.body, tag: n.tag, lang: n.lang, icon: '@S@/icon-192.png', data: n.navigate }),
    d.app_badge && self.navigator.setAppBadge?.(+d.app_badge).catch(() => {}),
  ]))
})
self.addEventListener('notificationclick', (e) => {
  e.notification.close()
  e.waitUntil(self.clients.matchAll({ type: 'window' }).then((open) => open[0] ? open[0].navigate(e.notification.data).then((c) => c.focus()) : self.clients.openWindow(e.notification.data)))
})

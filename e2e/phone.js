// What happens in the notifications of a phone while Baton is closed, or open on another conversation.
//
//	BATON_DEMO=7999 go test -timeout 0 -run TestDemo ./internal/server &
//	node e2e/phone.js
//
// It needs a demo that was just started, and Playwright with Chromium. The push
// comes from this script and not from Google: what is tried is Baton's own part.
const { chromium } = require('playwright')
const HOST = process.env.BATON_URL ?? 'http://localhost:7999'
const ANDROID = 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Mobile Safari/537.36'
let bad = 0
const ok = (what, yes, more = '') => { if (!yes) bad++; console.log(yes ? 'ok ' : 'NO ', what, yes ? '' : JSON.stringify(more)) }
const soon = async (f) => { for (let i = 0; i < 60; i++) { const x = await f(); if (x) return x; await new Promise((r) => setTimeout(r, 100)) } }

;(async () => {
  const browser = await chromium.launch({ channel: 'chromium' }) // the other one without a window has no notifications
  const phone = await browser.newContext({ userAgent: ANDROID, viewport: { width: 412, height: 915 }, isMobile: true, hasTouch: true, locale: 'zh-CN', permissions: ['notifications'] })
  const page = await phone.newPage()
  await page.goto(HOST + '/demo/as/lin')
  await page.waitForSelector('.row')
  // The browser stops the page's worker when it likes, and starts it again for a push.
  const worker = { evaluate: async (f, x) => { for (let i = 0; ; i++) try { return await (phone.serviceWorkers().at(-1) ?? await phone.waitForEvent('serviceworker')).evaluate(f, x) } catch (e) { if (i > 20 || !/restarted|closed|destroyed/.test(e.message)) throw e; await new Promise((r) => setTimeout(r, 200)) } } }
  await soon(() => worker.evaluate(() => self.registration.active?.state === 'activated'))
  const cdp = await phone.newCDPSession(page), known = new Promise((yes) => cdp.on('ServiceWorker.workerRegistrationUpdated', (e) => e.registrations[0] && yes(e.registrations[0].registrationId)))
  await cdp.send('ServiceWorker.enable')
  const registrationId = await known

  const api = (path) => page.evaluate((p) => fetch(p).then((r) => r.json()), path)
  // rung is the push that the hub would send, see push.go.
  const rung = async (more) => {
    const { count, rings } = await api('/api/now?lang=zh'), r = rings.at(-1)
    await cdp.send('ServiceWorker.deliverPushMessage', { origin: HOST, registrationId, data: JSON.stringify({ web_push: 8030, app_badge: String(count), notification: { title: r.title, body: r.body, navigate: HOST + '/c/' + encodeURIComponent(r.talk), tag: r.talk, lang: 'zh', data: { me: 'lin', talk: r.talk, id: r.id, reply: '回复', failed: '没发出去', later: '还没发出去。打开 Baton 时会发。' } } }) })
    return r
  }
  const shown = () => worker.evaluate(async () => (await self.registration.getNotifications()).map((n) => ({ title: n.title, body: n.body, tag: n.tag, actions: n.actions.map((a) => [a.action, a.type, a.title]) })))
  const press = (action, reply) => worker.evaluate(async ([action, reply]) => {
    const [n] = await self.registration.getNotifications(), e = new NotificationEvent('notificationclick', { notification: n, action, reply }), all = []
    e.waitUntil = (p) => all.push(p)
    self.clients.openWindow = async (to) => { self.opened = to } // a test may not open a window
    self.dispatchEvent(e); await Promise.allSettled(all)
  }, [action, reply])
  const at = () => page.evaluate(() => decodeURIComponent(location.pathname))

  await page.request.get(HOST + '/demo/more')
  let r = await rung(), n = await soon(async () => (await shown())[0])
  ok('it says who, and what', n?.title === 'Alex' && n.body === '今天下午能上线吗？', n)
  ok('it can be answered right there', n?.actions.length === 1 && n.actions[0][1] === 'text', n)
  await press('reply', '四点可以')
  ok('the answer arrived', await soon(async () => (await api('/api/chat?id=alex')).msgs?.some((m) => m.x === '四点可以')))
  ok('what was answered is seen', !(await api('/api/now?lang=zh')).rings.some((x) => x.id === r.id))
  ok('and the notification is gone', !(await shown()).length)

  await page.request.get(HOST + '/demo/more')
  await rung(); await soon(async () => (await shown()).length)
  await press('')
  ok('a press opens the conversation in the page that is there', await soon(async () => await at() === '/c/alex'), await at())
  ok('which is seen then, and the notification gone', await soon(async () => !(await shown()).length))

  // In a tunnel an answer is kept, and goes out once when Baton is opened. It may have arrived, only that was lost.
  for (const [there, x] of [[false, '隧道里写的'], [true, '到了，但没听到回音']]) {
    await page.goto('about:blank'); await page.request.get(HOST + '/demo/more'); await page.goto(HOST); await page.waitForSelector('.home .row'); await rung(); await soon(async () => (await shown()).length); await page.goto('about:blank')
    await worker.evaluate((there) => { const real = self.fetch; self.fetch = async (u, o) => { if (u !== '/api/send') return real(u, o); if (there) await real(u, o); self.fetch = real; throw new TypeError('Failed to fetch') } }, there)
    await press('reply', x)
    ok('it says that it did not go', (await shown())[0]?.body === '还没发出去。打开 Baton 时会发。\n' + x, await shown())
    await page.goto(HOST + '/c/alex')
    ok('opened, it goes', await soon(async () => (await api('/api/chat?id=alex')).msgs?.some((m) => m.x === x)))
    await page.waitForTimeout(800)
    ok('and only once', await page.locator('.log .m', { hasText: x }).count() === 1 && (await api('/api/chat?id=alex')).msgs.filter((m) => m.x === x).length === 1)
  }
  // The browser stops all this in the middle of it: the answer is kept by then
  await page.goto('about:blank'); await page.request.get(HOST + '/demo/more'); await page.goto(HOST); await page.waitForSelector('.home .row'); await rung(); await soon(async () => (await shown()).length); await page.goto('about:blank')
  await worker.evaluate(() => { const real = self.fetch; self.fetch = (u, o) => { if (u !== '/api/send') return real(u, o); self.fetch = real; return new Promise(() => {}) } })
  press('reply', '还没等到回音').catch(() => {}); await page.waitForTimeout(600); await page.goto(HOST + '/c/alex')
  ok('stopped in the middle, it goes all the same', await soon(async () => (await api('/api/chat?id=alex')).msgs?.some((m) => m.x === '还没等到回音')))
  // Of what was answered long ago somebody decides once more
  await page.evaluate(() => new Promise((yes) => { const r = indexedDB.open('baton', 1); r.onsuccess = () => { const s = r.result.transaction('out', 'readwrite'), id = 'n-old00001'; s.objectStore('out').put({ id, me: 'lin', rung: true, m: { id, c: 'alex', f: 'lin', t: Date.now() - 5e7, x: '马上到！', wait: true } }); s.oncomplete = yes } }))
  await page.goto('about:blank'); await page.goto(HOST + '/c/alex'); await page.waitForTimeout(1200)
  ok('an old one waits for a tap', await page.locator('.log .m', { hasText: '马上到！' }).locator('.bad').count() === 1 && !(await api('/api/chat?id=alex')).msgs.some((m) => m.x === '马上到！'))
  await page.locator('.log .m', { hasText: '马上到！' }).locator('.bad').click()
  ok('and then it goes', await soon(async () => (await api('/api/chat?id=alex')).msgs.some((m) => m.x === '马上到！')))
  await page.goto(HOST); await page.waitForSelector('.home .row'); await page.locator('.row', { hasText: 'Alex' }).last().click(); await page.waitForTimeout(500)

  // On another device it is read, and here it lies among the notifications.
  await page.goBack(); await page.waitForSelector('.home .row')
  await page.request.get(HOST + '/demo/more')
  r = await rung(); await soon(async () => (await shown()).length)
  await page.request.post(HOST + '/api/seen', { data: { c: 'alex', ids: [r.id] } })
  ok('read elsewhere, it goes away here', await soon(async () => !(await shown()).length))

  // Nothing is open.
  await page.request.get(HOST + '/demo/more')
  await rung(); await soon(async () => (await shown()).length)
  await page.goto('about:blank')
  await press('')
  ok('with Baton closed, a press opens it at the conversation', await worker.evaluate(() => self.opened) === HOST + '/c/alex', await worker.evaluate(() => self.opened))
  await page.goto(HOST + '/c/alex')
  ok('and there it is', await soon(() => page.evaluate(() => [...document.querySelectorAll('.log .m')].at(-1)?.textContent.includes('今天下午能上线吗？'))))

  // Turning them on. Google may not know the first address that it gave, and then the browser gets another one.
  await page.goto(HOST); await page.waitForSelector('.card .btn')
  await page.evaluate(() => {
    let n = 0, now = null
    PushManager.prototype.getSubscription = async () => now
    PushManager.prototype.subscribe = async () => { const endpoint = 'https://fcm.googleapis.com/fcm/send/' + ++n; return now = { endpoint, toJSON: () => ({ keys: {} }), unsubscribe: async () => { now = null } } }
  })
  const told = []; let knows = false
  await page.route('**/push', async (r) => { const { endpoint } = r.request().postDataJSON(); told.push(endpoint.at(-1)); await new Promise((y) => setTimeout(y, 400)); const good = knows && told.length > 3; await r.fulfill({ status: good ? 200 : 410, json: good ? { on: true } : { error: '这个浏览器已不再接收通知。' } }) })
  await page.locator('.card .btn').click(); await page.waitForTimeout(200)
  ok('the button shows that it is under way', await page.locator('.card .btn').isDisabled())
  ok('it says so when that does not work', await soon(() => page.locator('.tip', { hasText: '不再接收通知' }).isVisible()) && await page.locator('.card .btn').isEnabled(), told)
  knows = true; await page.locator('.card .btn').click()
  ok('another address is asked for by itself, and the question goes away', await soon(async () => !await page.locator('.card').count()) && told.join() === '1,2,3,4', told)

  // Whoever does not want them now closes the question, and it stays closed
  const calm = await (await browser.newContext({ userAgent: ANDROID, viewport: { width: 412, height: 850 }, hasTouch: true, isMobile: true, locale: 'zh-CN' })).newPage()
  await calm.goto(HOST + '/demo/as/mei'); await calm.locator('.card .ib').click(); await calm.reload(); await calm.waitForTimeout(600)
  ok('it is not asked again', await calm.locator('.row').count() > 0 && !await calm.locator('.card').count())

  await browser.close()
  console.log(bad ? bad + ' went wrong' : 'all is well'); process.exit(bad ? 1 : 0)
})()

// Baton on a bad connection: one that says nothing, one that breaks off in the middle, and none.
//
//	BATON_DEMO=7999 go test -timeout 0 -run TestDemo ./internal/server &
//	node e2e/weak.js
//
// What the browsers say goes through a line of our own that does all that.
const http = require('http')
const { HOST } = require('./people.js'), hub = new URL(HOST)
const line = { silent: false, breaks: () => 0, slow: () => 0, log: [] }, open = new Set()
const server = http.createServer((q, r) => {
  open.add(r); r.on('close', () => open.delete(r)); line.log.push({ m: q.method, u: q.url, range: q.headers.range })
  if (line.silent) return // and never an answer
  setTimeout(() => {
    const up = http.request({ host: hub.hostname, port: hub.port, path: q.url, method: q.method, headers: q.headers }, (a) => {
      r.writeHead(a.statusCode, a.headers)
      let left = line.breaks(q) || Infinity
      a.on('data', (d) => { if (line.silent) return; if (d.length < left) { left -= d.length; r.write(d) } else { r.write(d.subarray(0, left)); setTimeout(() => r.destroy(), 30); a.destroy() } }); a.on('end', () => line.silent || r.end())
    })
    up.on('error', () => r.destroy()); q.pipe(up)
  }, line.slow(q))
})
const silent = (yes) => { line.silent = yes; if (!yes) { open.forEach((r) => r.destroy()); open.clear() } }

server.listen(0, () => {
  process.env.BATON_URL = `http://localhost:${server.address().port}`
  delete require.cache[require.resolve('./people.js')]
  const { HOST, ok, person, row, last, until, say, run } = require('./people.js')
  run(async () => {
    const lin = await person('lin', 'ios', [393, 760]), dana = await person('dana', 'android', [400, 800]), quick = lin.context()
    // A photo of a size as a camera makes them
    const photo = Buffer.from(await dana.evaluate(async () => {
      const c = document.createElement('canvas'); c.width = 3000; c.height = 2000; const x = c.getContext('2d')
      for (let i = 0; i < 9000; i++) { x.fillStyle = `hsl(${i * 7 % 360} 70% ${30 + i % 50}%)`; x.fillRect(i * 131 % 3000, i * 77 % 2000, 60, 40) }
      const b = await new Promise((yes) => c.toBlob(yes, 'image/jpeg', .95)); return [...new Uint8Array(await b.arrayBuffer())]
    }))
    const file = { name: 'IMG_1.jpg', mimeType: 'image/jpeg', buffer: photo }
    const shown = (p) => p.evaluate(() => { const i = [...document.querySelectorAll('.log .pic img')].at(-1); return !!i && !i.hasAttribute('data-wait') && i.complete && i.naturalWidth > 0 })
    const sent = (p) => p.evaluate(() => !window.baton.unsent.length)
    const kept = (p, part) => p.evaluate((part) => new Promise((yes) => { const r = indexedDB.open('baton-last', 1); r.onupgradeneeded = () => ['talks', 'pictures'].forEach((x) => r.result.createObjectStore(x)); r.onsuccess = () => { const q = r.result.transaction(part).objectStore(part).getAllKeys(); q.onsuccess = () => { r.result.close(); yes(q.result) } } }), part)
    const anew = async (c, path) => { const p = await c.newPage(); const t = Date.now(); p.goto(HOST + path, { waitUntil: 'commit' }).catch(() => {}); return [p, t] }

    // ---- A picture that breaks off
    await row(dana, 'lin').click(); await row(lin, 'dana').click(); await dana.waitForTimeout(500)
    let times = 0; line.breaks = (q) => q.url.includes('?small') && times++ < 3 ? 15000 : 0
    await dana.locator('.log input[type=file]').setInputFiles(file); await dana.locator('.send').click()
    ok('one’s own picture is there at once', await shown(dana))
    await until('the other sees from afar what it is before it is here', () => lin.evaluate(() => [...document.querySelectorAll('.log .pic img')].at(-1)?.src.startsWith('data:image/jpeg')), 15000)
    await until('it comes by itself, whatever breaks off', () => shown(lin), 15000)
    const small = line.log.filter((x) => x.u.includes('?small'))
    ok('and goes on where it stopped', small.length === 4 && small[1].range === 'bytes=15000-' && small[3].range === 'bytes=45000-', small)
    ok('a photo leaves a phone smaller than the camera made it', (await dana.evaluate(async () => (await (await fetch('/api/files?id=lin')).json()).msgs.at(-1).files[0].s)) < photo.length * .8)
    ok('no picture is as wide as the page and grey', await lin.evaluate(() => { const r = document.querySelector('.log .pic img').getBoundingClientRect(); return Math.abs(r.width / r.height - 1.5) < .05 }))

    // ---- One that does not come says so, and a tap tries again
    line.breaks = (q) => q.url.includes('?small') ? 1 : 0
    await dana.locator('.log input[type=file]').setInputFiles({ ...file, name: 'zwei.jpg' }); await dana.locator('.send').click()
    await until('that it did not come can be seen', () => last(lin).locator('.st[data-state=lost]').isVisible(), 20000)
    if (process.env.SHOTS) await lin.screenshot({ path: process.env.SHOTS + '/lost.png' })
    line.breaks = () => 0; await last(lin).locator('.st').click(); await until('a tap tries again', () => shown(lin), 3000)
    ok('and does not open it', await lin.locator('.page.photo').count() === 0)
    await last(lin).locator('.pic').click(); await until('it opens, and is there as it was sent', () => lin.evaluate(() => document.querySelector('.photo img')?.naturalWidth === 2048)); await lin.goBack(); await lin.waitForTimeout(500)

    // ---- Words overtake a picture
    line.slow = (q) => q.url.startsWith('/api/upload') ? 2500 : 0
    await dana.locator('.log input[type=file]').setInputFiles({ ...file, name: 'drei.jpg' }); await dana.locator('.send').click(); await dana.waitForTimeout(300)
    let t = Date.now(); await say(dana, '图还在路上')
    await until('words do not wait for a picture', () => lin.locator('.log .m', { hasText: '图还在路上' }).isVisible(), 3000); console.log('    after', Date.now() - t, 'ms')
    ok('which is still on its way', !await sent(dana))
    // The page is closed in the middle of it, and the picture is sent all the same, once
    const before = line.log.length; await dana.waitForTimeout(1500); await dana.goto(HOST + '/c/lin')
    ok('one’s own is there after the page was closed', await until('it is seen again', () => dana.evaluate(() => [...document.querySelectorAll('.log .pic img')].length === 3 && [...document.querySelectorAll('.log .pic img')].every((i) => i.complete && i.naturalWidth > 0)), 5000) !== false)
    line.slow = () => 0; await until('it goes out', () => sent(dana), 20000)
    await until('it arrived once', async () => (await lin.locator('.log .m .pic').count()) === 3, 8000)
    const at = line.log.slice(before).filter((x) => x.u.startsWith('/api/upload')).map((x) => +new URL('http://x' + x.u).searchParams.get('at'))
    ok('and goes on where it was', at.length && at.length >= 1, at)
    await until('and all of them are here', () => lin.evaluate(() => { document.querySelector('.log .scroll').scrollTop = 0; return [...document.querySelectorAll('.log .pic img')].every((i) => !i.hasAttribute('data-wait')) }))

    // ---- A connection that says nothing
    await lin.waitForTimeout(3500); await dana.waitForTimeout(500); silent(true)
    const start = '/join?app#' + 'x'.repeat(43)
    for (const [where, path, what] of [['the list', '/', '.home .row'], ['the icon on the Home Screen', start, '.home .row'], ['a conversation', '/c/dana', '.log .m']]) {
      const [p, t] = await anew(quick, path); await p.waitForSelector(what, { timeout: 5000 }).catch(() => {})
      ok(where + ' is there although nothing answers', Date.now() - t < 1500, Date.now() - t)
      if (path.startsWith('/c/')) { await until('with the pictures that were seen', () => p.evaluate(() => { const l = [...document.querySelectorAll('.log .pic img')]; return l.length === 3 && l.every((i) => !i.hasAttribute('data-wait') && i.naturalWidth >= 700) })); await until('and it says that there is no connection', () => p.evaluate(() => !!document.querySelector('.log .who small')), 8000) }
      await p.close()
    }
    const [mine] = await anew(dana.context(), '/c/lin')
    await until('also what one sent oneself', () => mine.evaluate(() => { const l = [...document.querySelectorAll('.log .pic img')]; return l.length === 3 && l.every((i) => !i.hasAttribute('data-wait') && i.naturalWidth >= 700) }))
    // What is written meanwhile goes out when it is back, once and in its order
    for (const x of ['一', '二', '三']) await say(mine, '断网时写的' + x)
    await mine.waitForTimeout(1500); silent(false); await mine.evaluate(() => dispatchEvent(new Event('online')))
    await until('what was written meanwhile arrives', async () => (await lin.locator('.log .m', { hasText: '断网时写的' }).allInnerTexts()).map((x) => x.match(/的(.)/)[1]).join('') === '一二三', 20000)
    await mine.waitForTimeout(1500); ok('and only once', await lin.locator('.log .m', { hasText: '断网时写的' }).count() === 3, [await lin.locator('.log .m').allInnerTexts(), await mine.locator('.log .m').allInnerTexts(), line.log.slice(-40).map((x) => x.m + x.u.slice(0, 40))])

    // ---- A page that was kept, and what is new since
    await mine.close(); await lin.close()
    await dana.goto(HOST + '/c/lin'); await dana.waitForTimeout(800); for (let i = 0; i < 4; i++) await say(dana, '你不在的时候 ' + i)
    await until('it is sent', () => sent(dana))
    line.slow = (q) => q.url.startsWith('/api/open') ? 1500 : 0
    const [p2] = await anew(quick, '/c/dana'); await p2.waitForSelector('.log .m')
    ok('what was there last comes first', await p2.locator('.log .m', { hasText: '你不在的时候' }).count() === 0 && await p2.locator('.log .m', { hasText: '断网时写的' }).count() === 3)
    // Somebody reads further up meanwhile
    await p2.locator('.log .scroll').hover(); await p2.mouse.wheel(0, -500); await p2.waitForTimeout(400)
    const place = () => p2.evaluate(() => { const e = window.reads ??= [...document.querySelectorAll('.log .m')].find((e) => e.getBoundingClientRect().top > 120).dataset.id; return document.querySelector(`.log .m[data-id="${e}"]`).getBoundingClientRect().top })
    const y = await place(); await until('then what is new', async () => await p2.locator('.log .m', { hasText: '你不在的时候' }).count() === 4, 8000); await p2.waitForTimeout(400)
    ok('and nothing jumps', Math.abs(await place() - y) < 2, [y, await place()])
    line.slow = () => 0

    // ---- Where an address leads that this device does not know
    await dana.evaluate(() => fetch('/api/send', { method: 'POST', body: JSON.stringify({ id: 'n-weak000001', c: 'lin', x: '通知里的这一条' }) }))
    const [p3] = await anew(quick, '/m/n-weak000001'); await until('a message that is new here is found', () => p3.locator('.log .m.look, .log .m', { hasText: '通知里的这一条' }).first().isVisible())
    const [p4] = await anew(quick, '/m/n-nobodyhas1'); p4.fails = true; await until('and of one that is not there, it is said', async () => (await p4.locator('h1').first().innerText()).includes('页面不公开'), 8000); await p4.close(); await p3.close()

    // ---- An answer to a picture that is still on its way does not arrive before it, also when the app is left
    line.slow = (q) => q.url.startsWith('/api/upload') ? 1200 : 0
    await dana.locator('.log input[type=file]').setInputFiles({ ...file, name: 'vier.jpg' }); await dana.locator('.send').click(); await dana.waitForTimeout(200)
    const about = await last(dana).getAttribute('data-id');
    await dana.evaluate((id) => { const m = document.querySelector(`.log .m[data-id="${id}"] .mm`); m.click() }, about); await dana.locator('[data-a=reply]').first().click(); await say(dana, '这一张？')
    await dana.evaluate(() => { Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true }); document.dispatchEvent(new Event('visibilitychange')); delete document.visibilityState })
    await dana.waitForTimeout(600); line.slow = () => 0
    // Another window of the same browser sends the same picture meanwhile
    const [twin] = await anew(dana.context(), '/c/lin')
    await until('the picture and what is about it arrive', () => sent(dana), 20000)
    const said = await dana.evaluate(() => fetch('/api/chat?id=lin').then((r) => r.json()).then((d) => d.msgs.slice(-2).map((m) => [m.id, m.x, m.re, m.files?.length])))
    ok('in this order, and it still says what it is about', said[0][0] === about && said[1][1] === '这一张？' && said[1][2] === about, said)
    ok('nothing is said to have failed in either window', await dana.locator('.log .bad').count() + await twin.locator('.log .bad').count() === 0); await twin.close()

    // ---- To save a picture, an iPhone has a sheet, and one stays where one is
    const home = await quick.newPage(); await home.addInitScript(() => { Object.defineProperty(navigator, 'standalone', { value: true }); navigator.share = async (d) => { window.gave = d.files?.map((f) => [f.name, f.type, f.size]); throw new DOMException('', 'AbortError') } })
    await home.goto(HOST + '/c/dana'); await home.waitForSelector('.log .pic'); await home.locator('.log .pic').last().click(); await until('the picture is open', () => home.evaluate(() => document.querySelector('.photo img')?.naturalWidth === 2048)); await home.waitForTimeout(400)
    await home.locator('.photo [data-a=save]').click(); await until('the sheet gets the picture itself', () => home.evaluate(() => window.gave?.[0]?.[1] === 'image/jpeg' && window.gave[0][2] > 100000))
    ok('and it is still there', await home.locator('.photo').count() === 1); await home.locator('.photo [data-a=back]').first().click(); await until('with the conversation below it', async () => await home.locator('.photo').count() === 0 && await home.locator('.page.log').count() === 1)

    // ---- To the newest, over more than anybody reads
    await home.goto(HOST + '/team') // whoever looks at them here has seen them
    await dana.evaluate(async () => { for (let i = 0; i < 60; i++) await fetch('/api/send', { method: 'POST', body: JSON.stringify({ id: 'n-many' + String(i).padStart(6, 'a').replace(/[01]/g, 'b'), c: 'lin', x: '第 ' + i + ' 条' }) }) })
    const [far] = await anew(quick, '/c/dana'); await until('they begin where one was', () => far.locator('.fresh').isVisible(), 8000); await far.waitForTimeout(500)
    await far.locator('.low').click(); await until('one tap leads to the end', () => far.evaluate(() => { const s = document.querySelector('.log .scroll'); return s.scrollHeight - s.scrollTop - s.clientHeight < 3 }), 5000)
    await far.waitForTimeout(700); ok('and it stays there', await far.evaluate(() => { const s = document.querySelector('.log .scroll'); return s.scrollHeight - s.scrollTop - s.clientHeight < 3 }) && !await far.locator('.low').isVisible()); await far.close()

    // ---- A notification leads to its message, also where there is much from before it
    await dana.evaluate(async () => { for (let i = 2; i < 5; i++) await fetch('/api/send', { method: 'POST', body: JSON.stringify({ id: 'n-later0000' + 'abcde'[i] + 'a', c: 'lin', x: '后来的 ' + i }) }) })
    line.slow = () => 150; const [ring] = await anew(quick, '/m/n-later0000ca'), sees = (id) => ring.evaluate((id) => { const r = document.querySelector(`.log .m[data-id="${id}"]`)?.getBoundingClientRect(); return !!r && r.top > 60 && r.bottom < innerHeight }, id)
    await until('it is in sight', () => sees('n-later0000ca'), 8000); await ring.waitForTimeout(1500); ok('and stays there', await sees('n-later0000ca'))
    // Who goes on while older ones come stays where they are
    line.slow = (q) => q.url.startsWith('/api/chat') ? 900 : 0; const was = await ring.locator('.log .m').count(), rest = () => ring.evaluate(() => { const s = document.querySelector('.log .scroll'); return s.scrollHeight - s.scrollTop - s.clientHeight })
    await ring.evaluate(() => { document.querySelector('.log .scroll').scrollTop = 200 }); await ring.waitForTimeout(200); await ring.evaluate(() => { const s = document.querySelector('.log .scroll'); s.scrollTop = s.scrollHeight - s.clientHeight - 300 }); const stood = await rest()
    await until('older ones come', async () => await ring.locator('.log .m').count() > was, 5000); ok('and nobody is thrown back', Math.abs(await rest() - stood) < 3, [await rest(), stood]); await ring.close(); line.slow = () => 0

    // ---- What is taken back while it is on its way never arrives, whichever window sends it, also after it was opened again
    line.slow = (q) => q.url.startsWith('/api/upload') ? 3000 : 0
    const many = await dana.locator('.log .m').count()
    for (const again of [true, false]) {
      await dana.locator('.log input[type=file]').setInputFiles({ ...file, name: 'nein.jpg' }); await dana.locator('.log textarea').fill('doch nicht'); await dana.locator('.send').click(); await dana.waitForTimeout(500)
      const id = await last(dana).getAttribute('data-id'), [other] = again ? [null] : await anew(dana.context(), '/c/lin')
      if (again) await dana.reload(); else await other.waitForTimeout(6500)
      await dana.waitForSelector(`.log .m[data-id="${id}"]`); await dana.waitForTimeout(800)
      await dana.evaluate((id) => document.querySelector(`.log .m[data-id="${id}"] .mm`).click(), id); await dana.locator('[data-a=unsay]').first().click(); await dana.waitForTimeout(300); line.slow = () => 0
      await dana.waitForTimeout(3500); ok('it never arrived' + (again ? ' after a reload' : ' from the other window'), !(await dana.evaluate(() => fetch('/api/chat?id=lin').then((r) => r.json()))).msgs.some((m) => m.id === id), id)
      ok('and nobody still shows it', !await dana.locator(`.log .m[data-id="${id}"]`).count() && !(await other?.locator(`.log .m[data-id="${id}"]`).count())); await other?.close(); line.slow = (q) => q.url.startsWith('/api/upload') ? 3000 : 0
    }
    line.slow = () => 0
    // As many photos as a phone makes small enough
    const heavy = { ...file, buffer: Buffer.concat([photo, Buffer.alloc(Math.max(0, 4e6 - photo.length))]) }
    await dana.locator('.log input[type=file]').setInputFiles([1, 2, 3, 4, 5, 6].map((i) => ({ ...heavy, name: `foto${i}.jpg` }))); await dana.waitForTimeout(400); await dana.locator('.send').click()
    await until('six photos go into one message', async () => await sent(dana) && (await last(dana).locator('.pic').count()) === 6 && !await dana.locator('.log .bad').count(), 20000)

    // ---- Whoever signs out leaves nothing here
    ok('there is something to leave', (await kept(home, 'pictures')).length > 3 && (await kept(home, 'talks')).length === 1)
    home.on('dialog', (d) => d.accept()); await p2.close(); await home.goto(HOST + '/team'); await home.locator('form[action="/out"] button').waitFor(); silent(true); await home.locator('form[action="/out"] button').click()
    // Also when nothing answers just then
    await until('that there is no connection can be seen', () => home.locator('.sheet[data-again]').isVisible(), 9000); ok('and nothing of them', await home.locator('.row').count() === 0)
    const [early] = await anew(quick, '/c/dana'); await early.waitForTimeout(1500); ok('nor in another window', await early.locator('.row,.log .m').count() === 0); await early.close()
    silent(false); await until('they are out as soon as it is back', async () => await home.locator('h1').first().isVisible() && await home.locator('[data-again]').count() === 0, 40000)
    await home.waitForTimeout(1000)
    ok('no conversation and no picture is left', !(await kept(home, 'pictures')).length && !(await kept(home, 'talks')).length && await home.evaluate(async () => !await caches.match('/', { cacheName: 'baton-kept' }) && !Object.keys(localStorage).some((k) => k.startsWith('draft'))))
    const [p5] = await anew(quick, '/'); await p5.waitForTimeout(800); ok('and none is shown', await p5.locator('.row').count() === 0)
    server.closeAllConnections(); server.close()
  })
})

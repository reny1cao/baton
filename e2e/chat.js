// Several people use Baton at the same time, each in a browser of their own.
//
//	BATON_DEMO=7999 go test -timeout 0 -run TestDemo ./internal/server &
//	node e2e/chat.js
//
// It needs a demo that was just started, and Playwright with Chromium.
const { HOST, PAY, ok, person, row, last, until, say, back, run } = require('./people.js')

run(async () => {
  const lin = await person('lin', 'ios', [393, 760]), dana = await person('dana', 'mac', [400, 620])

  // ---- The list, and what is new
  ok('newest first', (await lin.locator('.row').first().getAttribute('data-id')) === PAY)
  ok('it says that somebody called', (await row(lin, PAY).innerText()).includes('[有人@我]'))
  ok('the number on the icon', (await lin.title()) === '(5) Baton', await lin.title())
  ok('on an iPhone the list begins at the top', (await lin.locator('.row').first().boundingBox()).y < 90) // with the card about notifications over it
  await lin.locator('.home input').tap(); await until('the way out of the search is there', () => lin.locator('[data-a=clear]').isVisible())
  await lin.locator('.home input').fill('导出'); await until('it finds', () => lin.locator('.rows mark').first().isVisible())
  await lin.locator('[data-a=clear]').tap(); await until('another word can be written at once', () => lin.evaluate(() => document.activeElement.type === 'search' && !document.activeElement.value))
  await lin.locator('[data-a=clear]').tap(); await until('and out of it all is as before', async () => await lin.locator('.rows .row').count() === 5 && await lin.locator('.home [data-a=more]').isVisible() && await lin.evaluate(() => document.activeElement.type !== 'search'))
  await lin.locator('.home input').fill('导出'); await lin.locator('.home input').blur(); await lin.locator('[data-a=clear]').tap(); await until('one who does not write is out of it at once', () => lin.locator('.home [data-a=more]').isVisible())
  await row(lin, PAY).click(); await lin.waitForTimeout(600)
  ok('it opens where the new begins', await lin.locator('.fresh').isVisible())
  ok('the address is the conversation', lin.url() === HOST + '/c/p/jie-zhang')
  await until('what was seen is no longer new', async () => (await lin.title()) === '(3) Baton')
  await lin.goBack(); await lin.waitForTimeout(500)
  ok('back is the list', await lin.locator('.page.log').count() === 0 && lin.url() === HOST + '/')
  await lin.goForward(); await lin.waitForTimeout(500)
  ok('forward is the conversation', await lin.locator('.page.log').count() === 1)
  await back(lin)
  await lin.reload()
  ok('also after loading it again', !(await row(lin, PAY).innerText()).includes('@'))

  // ---- Two people
  await row(dana, 'lin').click(); await dana.waitForTimeout(300)
  await until('Dana learns that Lin has not seen the question', async () => (await last(dana).locator('.tk').count()) === 1 && (await last(dana).locator('.tk.seen').count()) === 0)
  await row(lin, 'dana').click()
  await until('and then that Lin has', () => last(dana).locator('.tk.seen').isVisible())
  await say(lin, '含运费。')
  await until('Dana gets it', async () => (await last(dana).innerText()).includes('含运费。'))
  await until('and Lin sees that Dana has seen it', () => last(lin).locator('.tk.seen').isVisible())
  await dana.locator('[data-a=back]').click(); await dana.waitForTimeout(300)
  await say(lin, '我去改一下说明'); await until('delivered, not seen', async () => (await last(lin).locator('[title=已送达]').count()) === 1)
  ok('one new message for Dana', (await row(dana, 'lin').locator('.n').innerText()) === '1')
  await last(lin).locator('.b').dispatchEvent('pointerdown', { isPrimary: true, clientX: 300, clientY: 600, pointerType: 'touch' }); await lin.waitForTimeout(600)
  await lin.locator('.menu >> text=撤回').click()
  await until('taken back, and Dana sees no more of it', async () => { const x = await row(dana, 'lin').innerText(); return x.includes('撤回了一条消息') && !x.includes('说明') && await row(dana, 'lin').locator('.n').count() === 0 })

  // ---- Without a connection
  await lin.context().setOffline(true)
  await say(lin, '在地铁里写的'); await lin.waitForTimeout(300)
  ok('it waits', await last(lin).locator('.tk.wait').isVisible())
  await until('it says that there is no network, under the name', async () => (await lin.locator('.log .who small').innerText()) === '没有网络', 8000)
  await lin.context().setOffline(false)
  await until('and no more of that', async () => await lin.locator('.log .who small').count() === 0, 12000)
  await until('it goes by itself', async () => (await last(lin).locator('.tk.wait').count()) === 0, 12000)
  ok('once', (await lin.locator('.page.log .m', { hasText: '在地铁里写的' }).count()) === 1)
  await until('and arrives', async () => (await row(dana, 'lin').innerText()).includes('在地铁里写的'))
  await lin.context().setOffline(true); await say(lin, '关掉页面之前写的'); await lin.locator('.say textarea').pressSequentially('还没写完'); await lin.waitForTimeout(400)
  const c = lin.context(); await lin.close(); await c.setOffline(false)
  const lin2 = await c.newPage(); lin2.on('pageerror', (e) => ok('no error', false, e.stack)); await lin2.goto(HOST + '/c/dana')
  await until('what was written before the page was closed still goes', async () => (await row(dana, 'lin').innerText()).includes('关掉页面之前写的'), 8000)
  ok('and what was not finished is still there', (await lin2.locator('.say textarea').inputValue()) === '还没写完')
  await lin2.locator('.say textarea').fill(''); await back(lin2)

  // ---- Work that is handed over
  await row(lin2, 'alex').click(); await lin2.waitForTimeout(500)
  ok('it says what it is', (await lin2.locator('.kind').innerText()) === '交接')
  const alex = await person('alex', 'win', [400, 620])
  await last(lin2).locator('.b').click({ delay: 600 }); await lin2.locator('.menu [data-a=reply]').click(); await say(lin2, '我接了')
  await until('Alex hears what Lin says about it', async () => (await row(alex, 'lin').innerText()).includes('我接了'))
  await back(lin2)

  // ---- A project, a picture, and whom one means
  await lin2.click('[data-a=more]'); await lin2.click('text=新的项目'); await lin2.waitForTimeout(500)
  await lin2.fill('.line[name=project]', '年会'); for (const u of ['Dana', 'Mei']) await lin2.locator('.li', { hasText: u }).click(); await lin2.locator('[data-a=made]').click()
  await until('it opens', async () => (await lin2.locator('.log .who').innerText()).includes('年会'))
  await until('the address goes along', async () => /\/c\/n-/.test(lin2.url()))
  await lin2.locator('.say textarea').pressSequentially('@'); await lin2.waitForTimeout(150)
  ok('only who is in it can be called', await lin2.locator('.up [role=option]').count() === 2)
  await lin2.locator('.up [role=option]', { hasText: 'Dana' }).click(); await lin2.locator('.say textarea').pressSequentially('海报用哪张？')
  const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAoAAAAGCAIAAABSN5agAAAAEklEQVR42mNk+M9QzzCKRgEZAADp8gUBv0/2WQAAAABJRU5ErkJggg==', 'base64')
  await lin2.locator('input[type=file]').setInputFiles([{ name: '海报.png', mimeType: 'image/png', buffer: png }, { name: '预算.xlsx', mimeType: 'application/octet-stream', buffer: Buffer.from('x'.repeat(3000)) }])
  await lin2.locator('.send').click()
  await until('Dana is called', async () => (await dana.locator('.row', { hasText: '年会' }).innerText()).includes('[有人@我]'))
  await dana.locator('.row', { hasText: '年会' }).click(); await dana.waitForTimeout(400)
  ok('with a picture and a file', await dana.locator('.page.log .pic img').count() === 1 && await dana.locator('.page.log .fl').count() === 1)
  ok('Alex is not in it', await alex.locator('.row', { hasText: '年会' }).count() === 0)
  await lin2.goBack(); await lin2.waitForTimeout(600)
  ok('back from a new project is the list', await lin2.locator('.page').count() === 1)

  // ---- A long conversation
  await dana.evaluate(async () => { for (let i = 0; i < 130; i++) await fetch('/api/send', { method: 'POST', body: JSON.stringify({ id: 'n-long' + String(i).padStart(4, '0'), c: 'mei', x: i === 3 ? '螺丝刀在第二个抽屉' : 'Nr. ' + i }) }) })
  const mei = await person('mei', 'mac', [1000, 700])
  await row(mei, 'dana').click(); await mei.waitForTimeout(500)
  ok('all 130 are new, and it begins there', await mei.locator('.fresh').isVisible() && (await mei.locator('.page.log .m').first().innerText()).includes('Nr. 0'))
  await mei.keyboard.press('Control+f'); await mei.keyboard.type('螺丝刀'); await until('it is found', async () => (await mei.locator('.home .row').count()) === 1)
  const mei2 = await person('mei', 'mac', [400, 620]) // has not loaded the beginning
  await mei2.evaluate(() => fetch('/api/seen', { method: 'POST', body: JSON.stringify({ c: 'dana', ids: Array.from({ length: 130 }, (_, i) => 'n-long' + String(i).padStart(4, '0')) }) })); await mei2.reload()
  await row(mei2, 'dana').click(); await mei2.waitForTimeout(400)
  ok('only its end at first', (await mei2.locator('.page.log .m').count()) < 60, await mei2.locator('.page.log .m').count())
  const y = await mei2.evaluate(() => { const s = document.querySelector('.log .scroll'); s.scrollTop = 250; const m = [...s.querySelectorAll('.m')].find((e) => e.getBoundingClientRect().top > 100); window.kept = m.dataset.id; return m.getBoundingClientRect().top })
  await until('more comes when one goes up', async () => (await mei2.locator('.page.log .m').count()) > 60)
  ok('and nothing jumps', Math.abs(y - await mei2.evaluate(() => document.querySelector(`[data-id="${window.kept}"]`).getBoundingClientRect().top)) < 2)
  await back(mei2)
  await mei2.keyboard.press('Control+f'); await mei2.keyboard.type('螺丝刀'); await mei2.locator('.home .row').click()
  await until('a found message is opened where it was said', () => mei2.locator('.m.look', { hasText: '螺丝刀' }).isVisible())
  ok('with what came after it', await mei2.locator('.page.log .m').count() === 130)

  // ---- A picture that comes late, and one that is taller than any window
  await mei.evaluate(async () => {
    const say = (id, more) => fetch('/api/send', { method: 'POST', body: JSON.stringify({ id, c: 'alex', ...more }) })
    const c = Object.assign(document.createElement('canvas'), { width: 600, height: 2400 }), g = c.getContext('2d'); g.fillStyle = '#ddd'; g.fillRect(0, 0, 600, 2400)
    const up = await (await fetch('/api/upload?name=' + encodeURIComponent('长截图.png'), { method: 'POST', body: await new Promise((yes) => c.toBlob(yes)) })).json()
    await say('n-late0001', { x: '停机公告谁来发？' }); await say('n-late0002', { x: '最下面的按钮对吗？', files: [up] }); await say('n-late0003', { x: '今晚八点前要定。' }); await say('n-late0004', { x: '急。' })
  })
  // What an AI sent has a size that nobody knows until somebody looks at it
  const unknown = (c) => c.addInitScript(() => {
    const strip = (d) => { JSON.stringify(d, (k, v) => { if (v?.files) for (const f of v.files) { delete f.w; delete f.h } return v }); return d }, text = JSON.parse, json = Response.prototype.json
    JSON.parse = (...a) => strip(text(...a)); Response.prototype.json = async function () { return strip(await json.call(this)) }
  })
  const alex2 = await person(null, 'win', [400, 620]); await unknown(alex2)
  let come; const comes = new Promise((yes) => { come = yes }); await alex2.route('**/m/**', async (r) => { await comes; await r.continue() })
  await alex2.goto(HOST + '/demo/as/alex'); await row(alex2, 'mei').click(); await alex2.waitForTimeout(600)
  ok('what stands below a picture on its way was not seen', (await alex2.evaluate(async () => (await (await fetch('/api/open')).json()).news.chats.find((c) => c.id === 'mei').nw)).includes('n-late0004'))
  come(); await until('the picture is there', () => alex2.evaluate(() => document.querySelector('.log .pic img').naturalHeight > 2000))
  await alex2.waitForTimeout(300)
  ok('it still begins with what is new', await alex2.evaluate(() => { const t = (e) => document.querySelector(e).getBoundingClientRect().top, y = t('.log .fresh') - t('.log .scroll'); return y >= 0 && y < 40 }))
  await alex2.locator('.log .pic').click(); await alex2.waitForTimeout(500)
  ok('and all of a tall picture is to be seen', await alex2.evaluate(() => { const r = document.querySelector('.photo img').getBoundingClientRect(); return r.top >= 0 && r.bottom <= innerHeight && r.height > 300 && Math.abs(r.width / r.height - .25) < .01 }))

  // ---- Loaded again on another page than a conversation
  await back(alex2); await back(alex2); await alex2.click('[data-a=more]'); await alex2.click('text=联系人和设备'); await alex2.waitForTimeout(500)
  await alex2.reload(); await alex2.waitForSelector('.home .row'); await alex2.waitForTimeout(300); await row(alex2, 'mei').click(); await alex2.waitForTimeout(500); await alex2.goBack(); await alex2.waitForTimeout(500)
  ok('back is the list at once', await alex2.locator('.page').count() === 1)

  // ---- What used to go wrong
  // A page that was away for long has no gap when it is back
  await row(mei2, 'alex').or(mei2.locator('.home [data-a=clear]')).first().click().catch(() => {})
  await mei2.goto(HOST + '/c/alex'); await mei2.waitForTimeout(600)
  await mei2.context().setOffline(true); await mei2.waitForTimeout(300)
  await alex.evaluate(async () => { for (let i = 0; i < 120; i++) await fetch('/api/send', { method: 'POST', body: JSON.stringify({ id: 'n-away' + String(i).padStart(4, '0'), c: 'mei', x: 'Weg ' + i }) }) })
  await mei2.context().setOffline(false)
  await until('all that was said while it was away is there', async () => (await mei2.locator('.page.log .m', { hasText: 'Weg' }).count()) === 120, 15000)
  // A file that changed on the disk does not hold up what comes after it
  const fs = require('fs'), tmp = require('os').tmpdir() + '/baton-chat.txt'
  fs.writeFileSync(tmp, 'one'); await back(dana); await row(dana, 'alex').click(); await dana.waitForTimeout(300)
  await dana.locator('input[type=file]').setInputFiles(tmp); await dana.waitForTimeout(200); fs.writeFileSync(tmp, 'something else'); fs.utimesSync(tmp, 1, 1)
  await dana.locator('.send').click(); await say(dana, '后面这句')
  await until('what follows a file that is gone is sent', async () => (await row(alex, 'dana').innerText()).includes('后面这句'), 8000)
  ok('and the file is marked', await dana.locator('.page.log .m .bad').count() === 1)
  fs.rmSync(tmp)
  // Taken back while it is on its way, and the next one still goes
  await dana.route('**/api/send', async (r) => { await new Promise((f) => setTimeout(f, 700)); await r.continue() })
  await say(dana, '发错了'); await say(dana, '这句是对的'); await dana.locator('.page.log .m', { hasText: '发错了' }).locator('.b').click({ button: 'right' }); await dana.click('.menu >> text=撤回')
  await until('the one after it arrives', async () => (await row(alex, 'dana').innerText()).includes('这句是对的'), 8000)
  await dana.unroute('**/api/send'); await dana.waitForTimeout(800)
  ok('what was taken back stays away', !(await dana.locator('.msgs').innerText()).includes('发错了'))
  await row(alex, 'dana').click(); await alex.waitForTimeout(400)
  ok('for the other as well', !(await alex.locator('.msgs').innerText()).includes('发错了'))
  // Names and addresses in a text
  await alex.goto(HOST + '/c/p/jie-zhang'); await alex.waitForTimeout(500)
  await say(alex, '看 https://example.com/a?x=1&y=2，还有“https://example.com/b”和 https://example.com/@Dana 吧  a@Dana')
  await until('it is there', async () => (await last(alex).innerText()).includes('还有'))
  ok('addresses end where they end', JSON.stringify(await last(alex).locator('a').evaluateAll((l) => l.map((a) => a.getAttribute('href')))) === '["https://example.com/a?x=1&y=2","https://example.com/b","https://example.com/@Dana"]', await last(alex).innerHTML())
  ok('and call nobody', await last(alex).locator('.at').count() === 0)
  // Without a connection there is what was said before
  await mei2.goto(HOST + '/c/dana'); await mei2.waitForTimeout(500); await say(mei2, 'Mei hier'); await mei2.waitForTimeout(400)
  await mei2.waitForTimeout(3500); await mei2.reload(); await mei2.waitForTimeout(3500); await mei2.context().setOffline(true); await mei2.goto(HOST + '/')
  ok('the list is there without a network', (await mei2.locator('.row').count()) >= 5 && await mei2.locator('.home .net').isVisible())
  await row(mei2, 'alex').click(); await mei2.waitForTimeout(400)
  ok('and what was said', (await last(mei2).innerText()).includes('Weg 119'))
  await back(mei2); await row(mei2, 'dana').click(); ok('by oneself as well', (await last(mei2).innerText()).includes('Mei hier')); await back(mei2); await row(mei2, 'alex').click()
  await mei2.locator('.say textarea').pressSequentially('没有网的时候写的'); await mei2.locator('.send').click()
  await mei2.context().setOffline(false)
  await until('it goes on by itself', async () => await mei2.locator('.net:visible').count() === 0, 20000)
  await alex.evaluate(() => fetch('/api/send', { method: 'POST', body: JSON.stringify({ id: 'n-awaylast', c: 'mei', x: 'Zurück' }) }))
  await until('with what is new', async () => (await last(mei2).innerText()).includes('Zurück'))
  await until('and what was written then', async () => (await row(alex, 'mei').innerText(), await alex.evaluate(async () => (await (await fetch('/api/chat?id=mei')).json()).msgs.some((m) => m.x === '没有网的时候写的'))))
  await until('and what was said long before', async () => { await mei2.evaluate(() => { document.querySelector('.log .scroll').scrollTop = 0 }); return await mei2.locator('.page.log .m', { hasText: 'Weg' }).count() === 120 })

  // ---- When the connection is slow or the hub stumbles
  await back(dana); const slow = (p, path, ms) => p.route(path, async (r) => { const x = await r.fetch(); await new Promise((f) => setTimeout(f, ms)); await r.fulfill({ response: x }).catch(() => {}) })
  // Somebody makes a project, does not wait for it, and is not pulled out of where they went
  await slow(dana, '**/api/project', 1200)
  await dana.click('[data-a=more]'); await dana.click('text=新的项目'); await dana.waitForTimeout(400); await dana.fill('.line[name=project]', '慢项目'); await dana.locator('.li', { hasText: 'Mei' }).click(); await dana.locator('[data-a=made]').click()
  await dana.waitForTimeout(200); await back(dana); await row(dana, 'alex').click()
  await until('the project is there', async () => (await dana.evaluate(() => [...document.querySelectorAll('.row')].some((e) => e.textContent.includes('慢项目')))))
  await dana.waitForTimeout(1300)
  ok('and Dana is still where Dana went', (await dana.locator('.log .who').innerText()).includes('Alex'))
  await dana.unroute('**/api/project', { behavior: 'wait' }); await back(dana)
  // An answer that was under way while something new was said does not undo that
  const lin3 = await person('lin', 'mac', [400, 620]); await lin3.goto(HOST + '/'); await slow(lin3, '**/api/chat?*', 1200)
  await row(lin3, 'dana').click(); await lin3.waitForTimeout(300)
  await dana.evaluate(() => fetch('/api/send', { method: 'POST', body: JSON.stringify({ id: 'n-meanwhile', c: 'lin', x: '在这期间说的' }) }))
  await lin3.waitForTimeout(2500)
  ok('what was said meanwhile stays', (await last(lin3).innerText()).includes('在这期间说的') && (await lin3.evaluate(() => document.querySelector('.row[data-id=dana]').textContent)).includes('在这期间说的'))
  await lin3.unroute('**/api/chat?*')
  // The hub fails when something is taken back
  let fails = 2; lin3.fails = true
  await lin3.route('**/api/unsay', (r) => fails-- > 0 ? r.fulfill({ status: 502, body: '' }) : r.continue())
  await say(lin3, '不该说的'); await until('it arrived', () => dana.evaluate(() => document.querySelector('.row[data-id=lin]').textContent.includes('不该说的')))
  await last(lin3).locator('.b').click({ button: 'right' }); await lin3.click('.menu >> text=撤回')
  await until('taken back all the same', () => dana.evaluate(() => { const x = document.querySelector('.row[data-id=lin]').textContent; return x.includes('撤回了一条消息') && !x.includes('不该说的') }), 15000)
  ok('and not there again', !(await lin3.locator('.msgs').innerText()).includes('不该说的'))
  // The hub was started again and does not know the page any more
  let again = 1
  await lin3.route('**/events?*', (r) => again-- > 0 ? r.fulfill({ contentType: 'text/event-stream', body: 'event: again\ndata: 1\n\n' }) : r.continue())
  await lin3.locator('.log input[type=file]').setInputFiles({ name: '说明.png', mimeType: 'image/png', buffer: png }); await lin3.locator('.say textarea').pressSequentially('图在这里')
  await lin3.evaluate(() => dispatchEvent(new Event('online'))); await lin3.waitForTimeout(800)
  await dana.evaluate(() => fetch('/api/send', { method: 'POST', body: JSON.stringify({ id: 'n-afterwards', c: 'lin', x: '重启之后说的' }) }))
  await until('the page goes on', async () => (await last(lin3).innerText()).includes('重启之后说的'))
  ok('and what was being written is there, with its picture', again < 0 && await lin3.locator('.with .pc').count() === 1 && await lin3.locator('.say textarea').inputValue() === '图在这里')
  await lin3.locator('.send').click(); await until('it can be sent', async () => await last(lin3).locator('.pic img').count() === 1 && await last(lin3).locator('.tk.wait').count() === 0)
  await lin3.goto(HOST + '/'); await lin3.waitForSelector('.home .row'); await lin3.keyboard.press('Control+k'); await lin3.keyboard.type('海报.png')
  await until('a file is found by its name', async () => (await lin3.locator('.home .row').count()) === 1)
  // Somebody else signs in with the same browser
  const both = await mei2.context().newPage(); await both.goto(HOST + '/demo/as/dana')
  await mei2.locator('.say textarea').fill('谁写的？', { timeout: 1500 }).catch(() => {}); await mei2.locator('.send').click({ timeout: 1500 }).catch(() => {})
  await until('nothing is said in another’s name', async () => (await mei2.locator('.row[data-id="mei"]').count()) === 1, 8000)
  ok('and it was not', !(await row(alex, 'dana').innerText()).includes('谁写的'))

  // ---- Whoever was away with a conversation open
  const talk = 'p/jie-zhang', fill = (p, from, n, c, first) => p.evaluate(async ([from, n, c, first]) => { for (let i = 0; i < n; i++) await fetch('/api/send', { method: 'POST', body: JSON.stringify({ id: from + String(i).padStart(4, '0'), c, x: i ? 'Und ' + i : first, at: i ? [] : ['lin'] }) }) }, [from, n, c, first])
  await lin3.goto(HOST + '/c/' + talk); await lin3.waitForTimeout(600)
  await lin3.evaluate(() => { document.hasFocus = () => false })
  await fill(dana, 'n-gone', 30, talk, '@林一 中午前能给银行打个电话吗？'); await lin3.waitForTimeout(800)
  ok('nothing is seen by nobody', (await lin3.evaluate(() => document.querySelector('.log .low .n').textContent)) === '@')
  await lin3.evaluate(() => { document.hasFocus = () => true; dispatchEvent(new Event('focus')) }); await lin3.waitForTimeout(400)
  ok('the place is where it began, and the call is on the screen', await lin3.locator('.fresh').isVisible() && await lin3.locator('.m', { hasText: '给银行打个电话' }).evaluate((e) => { const r = e.getBoundingClientRect(); return r.top > 40 && r.bottom < innerHeight }))
  await lin3.waitForTimeout(500); const left = await lin3.evaluate(async () => (await (await fetch('/api/chat?id=p/jie-zhang')).json()).chats.find((c) => c.id === 'p/jie-zhang').nw.length)
  ok('only what is on the screen was seen', left > 10 && left < 27, left)
  // The same after the line was dead
  await lin3.locator('.log .low').click(); await lin3.waitForTimeout(900); const online = () => lin3.evaluate(() => dispatchEvent(new Event('online')))
  await lin3.route('**/events?*', (r) => r.abort()); await online(); await lin3.waitForTimeout(300)
  await fill(dana, 'n-dead', 30, talk, '@林一 还有一件'); await lin3.unroute('**/events?*'); await online()
  await until('and after the line was dead', async () => await lin3.locator('.m', { hasText: '还有一件' }).evaluate((e) => { const r = e.getBoundingClientRect(); return r.top > 40 && r.bottom < innerHeight }), 15000)
  ok('where the rest is still new', +(await lin3.locator('.log .low .n').textContent()) > 10)

  // ---- The keyboard of an iPhone
  const pam = await person('lin', 'ios', [393, 760]); await pam.goto(HOST + '/c/dana'); await (await pam.context().newCDPSession(pam)).send('Emulation.setSafeAreaInsetsOverride', { insets: { bottom: 34 } }) // where the bar to go home is
  await pam.waitForTimeout(400); const under = () => pam.evaluate(() => { const y = (q) => [...document.querySelectorAll(q)].at(-1).getBoundingClientRect(); return [Math.round(y('.log .tx').top - y('.log .m .b').bottom), Math.round(innerHeight - y('.log .tx').bottom)] })
  const rest = await under(); await pam.locator('.say textarea').focus(); await pam.setViewportSize({ width: 393, height: 424 }); await until('the field stands right on the keyboard', async () => (await under())[1] === 10 && rest[1] === 36)
  await say(pam, '键盘开着的时候写的'); await pam.waitForTimeout(400); ok('what was just written stands over the field', (await under())[0] >= 4, await under())
  await pam.setViewportSize({ width: 393, height: 760 }); await until('also when the keyboard is gone', async () => (await under()).join() === rest.join())
  await pam.context().close()

  // ---- A field that grows does not cover what was said last
  const bo = await person('alex', 'mac', [400, 620]); await bo.goto(HOST + '/c/p/jie-zhang'); await bo.waitForTimeout(500)
  const above = () => bo.evaluate(() => { const y = (q) => [...document.querySelectorAll(q)].at(-1)?.getBoundingClientRect(); return (y('.log .up') ?? y('.log .say')).top - y('.log .m .b').bottom >= 0 })
  const field = bo.locator('.say textarea')
  await field.fill('一\n二\n三\n四'); await bo.locator('.send').click(); await bo.waitForTimeout(500)
  await field.pressSequentially('@'); await bo.waitForTimeout(200); ok('nor does the list of who can be called', await bo.locator('.log .up').isVisible() && await above())
  await field.fill('一\n二\n三\n四\n五'); await bo.waitForTimeout(200); ok('nor much that is being written', await above()); await field.fill('')

  // ---- Whom one knows, and leaving
  await back(bo); await bo.click('[data-a=more]'); await bo.click('text=新的项目'); await bo.waitForTimeout(300)
  ok('nobody is chosen before one chooses', await bo.locator('.page input:checked').count() === 0)
  await bo.fill('.line[name=project]', '没有人'); ok('and a project needs somebody', await bo.locator('[data-a=made]').isDisabled()); await bo.goBack(); await bo.waitForTimeout(300)
  // A page that needs the hub says when it cannot reach it, and goes on by itself
  await bo.context().setOffline(true); await bo.click('[data-a=more]'); await bo.click('text=联系人和设备')
  await until('without a network the people are not there, and it says so', () => bo.locator('.lost', { hasText: '没有网络' }).isVisible()); await bo.waitForTimeout(5500)
  await bo.context().setOffline(false); await until('with one it is', async () => await bo.locator('.info .li', { hasText: 'Mei' }).isVisible() && !await bo.locator('.lost').count(), 12000); await bo.goBack(); await bo.waitForTimeout(400)
  await bo.click('[data-a=more]'); await bo.click('text=联系人和设备'); await until('the way out is there in full', () => bo.locator('.last .red').evaluate((e) => { const r = document.createRange(); r.selectNodeContents(e); return r.getBoundingClientRect().right <= innerWidth && e.textContent === '退出登录' }))
  ok('there is nothing to save yet', await bo.locator('.info .btn').isDisabled()); await bo.fill('[name=role]', '后端'); ok('and now there is', await bo.locator('.info .btn').isEnabled())
  await bo.locator('.info button.li', { hasText: 'Mei' }).click(); await until('from the list to the person', async () => (await bo.locator('.log .who').innerText()).includes('Mei'))

  // ---- What was written without a network in a window that is closed goes out from another one
  await bo.waitForTimeout(500); const two = await bo.context().newPage(); await two.goto(HOST + '/c/mei'); await two.waitForTimeout(500)
  await bo.context().setOffline(true); await two.locator('.say textarea').fill('关掉的窗口里写的'); await two.locator('.send').click(); await two.waitForTimeout(400); await two.close(); await bo.context().setOffline(false)
  await until('it goes', async () => await last(bo).innerText().then((x) => x.includes('关掉的窗口里写的')) && await last(bo).locator('.tk.wait').count() === 0, 25000)

  // ---- In English
  const en = await person('mei', 'mac', [400, 620], { locale: 'en-US' }); await en.goto(HOST + '/c/p/jie-zhang'); await en.locator('.log .who').click()
  await until('a number stands apart from its word', async () => (await en.locator('.info').innerText()).includes('4 people'))

  // ---- Somebody new
  await lin2.click('[data-a=more]'); await lin2.click('text=请人来用'); await lin2.waitForTimeout(700)
  const link = await lin2.locator('[data-a=share]').evaluate((b) => b.link.link)
  ok('there is a link', link.startsWith(HOST + '/join#'), link)
  ok('and what it is for', (await lin2.locator('.info .txt').first().innerText()).includes('先和你聊'))
  await lin2.goto(link.replace('/join', '/join?')); await until('one’s own link does not make a second person', async () => lin2.url() === HOST + '/')
  const noor = await person(null, 'android', [400, 800]); await noor.goto(link)
  await until('it says who invites', async () => (await noor.locator('h1:visible').innerText()).includes('林一请你用 Baton 聊'))
  await noor.fill('[name=name]', '许诺'); await noor.locator('.btn:visible').click()
  await until('and then the conversation with who invited is there', async () => (await noor.locator('.log .who').innerText()).includes('林一')); await back(noor)
  ok('and no other', (await noor.locator('.row').count()) === 1)
  await until('and sees who came', async () => (await row(lin2, 'member2').count()) === 1)
  ok('a stranger sees nothing of before', !(await noor.locator('.rows').innerText()).includes('螺丝刀'))
  const late = await person(null, 'ios', [393, 760]); await late.goto(link)
  await until('it works once', async () => (await late.locator('h1:visible').innerText()).includes('用过了'))

  // ---- People and devices
  await lin2.click('[data-a=more]'); await lin2.click('text=联系人和设备')
  await until('people and devices', async () => await lin2.locator('.li', { hasText: '许诺' }).count() === 1 && await lin2.locator('.li', { hasText: 'MacBook' }).count() === 1)
  lin2.fails = true; await lin2.locator('[name=name]').fill('Dana'); await lin2.locator('.info .btn').click()
  await until('no two have the same name', () => lin2.locator('.tip', { hasText: '已经有一位 Dana' }).isVisible())
  await lin2.locator('[name=name]').fill('林一'); await lin2.locator('[name=role]').fill('增长'); await lin2.locator('.info .btn').click()
  await until('others see what one does', async () => (await dana.evaluate(async () => (await (await fetch('/team', { headers: { 'Baton-Part': '1' } })).text()).includes('增长'))))
  // ---- One's own picture
  const look = (p, at) => p.locator(at).first().innerHTML()
  await until('Dana sees Lin', () => dana.locator('.row[data-id="lin"] .av').count())
  const old = await look(dana, '.row[data-id="lin"] .av')
  await lin2.click('[data-a=page][data-id=face]'); await until('all shapes and colours are there', async () => (await lin2.locator('.pick button').count()) === 36)
  ok('nothing is chosen yet', await lin2.locator('[data-a=wear]').isDisabled())
  await lin2.locator('.pick').last().locator('button').first().click()
  ok('what Alex has cannot be taken', await lin2.locator('.pick').first().locator('button').first().isDisabled())
  await lin2.locator('.pick').first().locator('button:not([disabled])').nth(9).click(); await lin2.locator('.pick').last().locator('button:not([disabled])').nth(4).click()
  const chosen = await look(lin2, '.head .av'); await lin2.click('[data-a=wear]')
  await until('it is on the page before', async () => (await look(lin2, '[data-id=face] .av')) === chosen)
  await until('and Dana sees it at once', async () => { const now = await look(dana, '.row[data-id="lin"] .av'); return now !== old && now === chosen })
  await noor.route('**/api/send', (r) => r.abort()); await row(noor, 'lin').click(); await noor.waitForTimeout(500); await say(noor, '还没发出去'); await back(noor)
  await noor.click('[data-a=more]'); await noor.click('text=联系人和设备'); let asks = ''
  noor.on('dialog', (d) => { asks = d.message(); d.accept() }); await noor.click('text=退出登录')
  await until('it warns of what would be lost', async () => asks.includes('还有 1 条消息没发出去'))
  await until('signed out', async () => new URL(noor.url()).pathname === '/' && await noor.locator('.row').count() === 0 && (await noor.locator('h1').innerText()).includes('Baton'))
})

// Several people use Baton at the same time, each in a browser of their own.
//
//	BATON_DEMO=7999 go test -timeout 0 -run TestDemo ./internal/server &
//	node e2e/chat.js
//
// It needs a demo that was just started, and Playwright with Chromium.
const { chromium } = require('playwright')
const HOST = process.env.BATON_URL ?? 'http://localhost:7999'
const agent = {
  ios: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1',
  android: 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Mobile Safari/537.36',
  mac: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36',
  win: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36',
}
const PAY = 'p/jie-zhang'
let bad = 0
const ok = (what, yes, more = '') => { if (!yes) bad++; console.log(yes ? 'ok ' : 'NO ', what, yes ? '' : more) }

;(async () => {
  const browser = await chromium.launch()
  const person = async (user, os, size, o = {}) => {
    const phone = os === 'ios' || os === 'android'
    const c = await browser.newContext({ userAgent: agent[os], viewport: { width: size[0], height: size[1] }, hasTouch: phone, isMobile: phone, locale: 'zh-CN', timezoneId: 'Asia/Shanghai', permissions: ['clipboard-read', 'clipboard-write'], ...o })
    const p = await c.newPage()
    p.on('pageerror', (e) => ok(`${user}: no error`, false, e.stack))
    p.on('console', (m) => { if (m.type() === 'error' && !/ERR_INTERNET_DISCONNECTED|ERR_NETWORK|ERR_UPLOAD_FILE_CHANGED|status of 401/.test(m.text())) ok(`${user}: a quiet console`, false, m.text()) })
    if (user) await p.goto(HOST + '/demo/as/' + user)
    return p
  }
  const row = (p, id) => p.locator(`.row[data-id="${id}"]`), last = (p) => p.locator('.page.log .m').last()
  const until = async (what, f, ms = 5000) => { const end = Date.now() + ms; let x; do { try { x = await f() } catch { x = false } if (x) break; await new Promise((r) => setTimeout(r, 50)) } while (Date.now() < end); ok(what, x); return x }
  const say = async (p, x) => { await p.locator('.say textarea').pressSequentially(x); await p.locator('.send').click() }
  const back = async (p) => { await p.locator('.page:last-of-type [data-a=back]').first().click(); await p.waitForTimeout(500) }

  const lin = await person('lin', 'ios', [393, 760]), dana = await person('dana', 'mac', [400, 620])

  // ---- The list, and what is new
  ok('newest first', (await lin.locator('.row').first().getAttribute('data-id')) === PAY)
  ok('it says that somebody called', (await row(lin, PAY).innerText()).includes('[有人@我]'))
  ok('the number on the icon', (await lin.title()) === '(5) Baton', await lin.title())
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
  await until('it says that there is no network', () => lin.locator('.log .net').isVisible(), 8000)
  await lin.context().setOffline(false)
  await until('it goes by itself', async () => (await last(lin).locator('.tk.wait').count()) === 0, 12000)
  ok('once', (await lin.locator('.page.log .m', { hasText: '在地铁里写的' }).count()) === 1)
  await until('and arrives', async () => (await row(dana, 'lin').innerText()).includes('在地铁里写的'))
  await lin.context().setOffline(true); await say(lin, '关掉页面之前写的'); await lin.locator('.say textarea').pressSequentially('还没写完'); await lin.waitForTimeout(400)
  const c = lin.context(); await lin.close(); await c.setOffline(false)
  const lin2 = await c.newPage(); lin2.on('pageerror', (e) => ok('no error', false, e.stack)); await lin2.goto(HOST + '/c/dana')
  await until('what was written before the page was closed still goes', async () => (await row(dana, 'lin').innerText()).includes('关掉页面之前写的'), 8000)
  ok('and what was not finished is still there', (await lin2.locator('.say textarea').inputValue()) === '还没写完')
  await lin2.locator('.say textarea').fill(''); await back(lin2)

  // ---- Work that is handed over, and the AI
  await row(lin2, 'alex').click(); await lin2.waitForTimeout(500)
  await lin2.click('text=让我的 AI 接着做')
  await lin2.click('text=撤销')
  ok('pressed by mistake: nothing was said', await lin2.locator('.act button', { hasText: '让我的 AI 接着做' }).count() === 1 && !(await lin2.locator('.msgs').innerText()).includes('我接了'))
  await lin2.click('text=让我的 AI 接着做')
  const alex = await person('alex', 'win', [400, 620])
  await until('Alex sees that it was taken', async () => (await row(alex, 'lin').innerText()).includes('我接了'), 9000)
  ok('the button is gone', await lin2.locator('.act button').count() === 0)
  await back(lin2)
  for (let i = 0; i < 3; i++) await lin2.evaluate(() => fetch('/demo/step'))
  await row(lin2, '@ai').click()
  await until('how the work goes is one message', async () => (await lin2.locator('.page.log .m').count()) === 5)
  await until('it rings nobody', async () => (await lin2.title()) === 'Baton')
  await back(lin2)

  // ---- A project, a picture, and whom one means
  await lin2.click('[data-a=more]'); await lin2.click('text=新的项目'); await lin2.waitForTimeout(500)
  await lin2.fill('.line[name=project]', '年会'); await lin2.locator('.li', { hasText: 'Alex' }).click(); await lin2.locator('[data-a=made]').click()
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
  await mei2.waitForTimeout(3500); await mei2.reload(); await mei2.waitForTimeout(3500); await mei2.context().setOffline(true); await mei2.goto(HOST + '/')
  ok('the list is there without a network', (await mei2.locator('.row').count()) >= 5 && await mei2.locator('.home .net').isVisible())
  await row(mei2, 'alex').click(); await mei2.waitForTimeout(400)
  ok('and what was said', (await last(mei2).innerText()).includes('Weg 119'))
  await mei2.context().setOffline(false)
  await until('it goes on by itself', async () => await mei2.locator('.net:visible').count() === 0, 20000)
  await alex.evaluate(() => fetch('/api/send', { method: 'POST', body: JSON.stringify({ id: 'n-awaylast', c: 'mei', x: 'Zurück' }) }))
  await until('with what is new', async () => (await last(mei2).innerText()).includes('Zurück'))
  // Somebody else signs in with the same browser
  const both = await mei2.context().newPage(); await both.goto(HOST + '/demo/as/dana')
  await mei2.locator('.say textarea').fill('谁写的？').catch(() => {}); await mei2.locator('.send').click().catch(() => {})
  await until('nothing is said in another’s name', async () => (await mei2.locator('.row[data-id="mei"]').count()) === 1, 8000)
  ok('and it was not', !(await row(alex, 'dana').innerText()).includes('谁写的'))

  // ---- Somebody new
  await lin2.click('[data-a=more]'); await lin2.click('text=请人加入'); await lin2.waitForTimeout(700)
  const link = (await lin2.locator('[data-fill=link]').innerText()).trim()
  ok('there is a link', link.startsWith(HOST + '/join#'), link)
  await lin2.goto(link.replace('/join', '/join?')); await until('one’s own link does not make a second person', async () => lin2.url() === HOST + '/')
  const noor = await person(null, 'android', [400, 800]); await noor.goto(link)
  await until('it says who invites', async () => (await noor.locator('h1:visible').innerText()).includes('林一 邀请你加入“海港”'))
  await noor.fill('[name=name]', '许诺'); await noor.locator('.btn:visible').click()
  await until('and then everybody is there', async () => (await noor.locator('.row').count()) >= 5)
  await until('and sees who came', async () => (await row(lin2, 'member2').count()) === 1)
  ok('a stranger sees nothing of before', !(await noor.locator('.rows').innerText()).includes('螺丝刀'))
  const late = await person(null, 'ios', [393, 760]); await late.goto(link)
  await until('it works once', async () => (await late.locator('h1:visible').innerText()).includes('用过了'))

  // ---- The team
  await lin2.click('[data-a=more]'); await lin2.click('text=团队和设备'); await lin2.waitForLoadState()
  ok('people and devices', await lin2.locator('.li', { hasText: '许诺' }).count() === 1 && await lin2.locator('.li', { hasText: 'MacBook' }).count() === 1)
  await noor.goto(HOST + '/team'); noor.on('dialog', (d) => d.accept()); await noor.click('text=退出登录')
  await until('signed out', async () => new URL(noor.url()).pathname === '/' && await noor.locator('.row').count() === 0 && (await noor.locator('h1').innerText()).includes('海港'))
  console.log(bad ? `${bad} went wrong` : 'all is well')
  await browser.close(); process.exit(bad ? 1 : 0)
})()

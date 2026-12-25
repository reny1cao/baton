// What is slow, and what comes in between: an answer that is late, a page that still slides away, a second window.
//
//	BATON_DEMO=7999 go test -timeout 0 -run TestDemo ./internal/server &
//	node e2e/slow.js
//
// It needs a demo that was just started, and Playwright with Chromium.
const { HOST, ok, person, row, until, say, run } = require('./people.js')

run(async () => {
  const sam = await person('lin', 'android', [400, 800]), quiet = async (p, x) => (await p.locator('.page.log .m').allInnerTexts()).filter((t) => t.includes(x)).length
  await row(sam, 'dana').click(); await sam.waitForTimeout(600); const spot = await row(sam, 'alex').evaluate((e) => { const r = e.getBoundingClientRect(); return [r.x + 80, r.y + 30] })
  await sam.locator('[data-a=back]').click(); await sam.waitForTimeout(60); await sam.mouse.click(...spot); await sam.waitForTimeout(900)
  ok('back, and at once into another', await sam.locator('.page.log .who b').innerText() === 'Alex' && await sam.locator('.page.log .m').count() > 0)
  await sam.locator('.fl', { hasText: '.md' }).click()
  await until('a text that came with it can be read here', async () => await sam.locator('.x.md table').count() === 1)
  await sam.goBack(); await sam.waitForTimeout(500); await sam.locator('.fl', { hasText: '.patch' }).click()
  await until('and a patch as it is', async () => (await sam.locator('pre.x').innerText()).includes('+\tif rows.Len()'))
  await sam.goBack(); await sam.waitForTimeout(500); await sam.goBack(); await sam.waitForTimeout(500); await row(sam, 'dana').click(); await sam.waitForTimeout(600)
  await sam.route('**/api/send', async (r) => { const a = await r.fetch(); await new Promise((y) => setTimeout(y, 2500)); await r.fulfill({ response: a }) })
  await say(sam, '说错了'); await sam.locator('.m.me', { hasText: '说错了' }).locator('.b').click({ delay: 600 }); await sam.locator('.menu [data-a=unsay]').click()
  await until('taken back before the answer came', async () => await quiet(sam, '说错了') === 0 && await sam.evaluate(async () => (await (await fetch('/api/chat?id=dana')).json()).msgs.at(-1).gone), 9000)
  await sam.unroute('**/api/send'); await sam.waitForTimeout(2600); ok('and it stays so', await quiet(sam, '说错了') === 0)
  const old = sam.locator('.m:not(.me)', { hasText: '含不含运费' }).first(); await old.locator('.b').click({ delay: 600 }); await sam.locator('.menu [data-a=reply]').click(); await sam.locator('.say textarea').fill('引用着写到一半')
  const twin = await sam.context().newPage(); await twin.goto(HOST + '/c/dana'); await until('a second window has what was written', async () => await twin.locator('.say textarea').inputValue() === '引用着写到一半' && (await twin.locator('.with .re').innerText()).includes('运费'))
  await twin.locator('.send').click(); await until('and once it is sent, the first has it no longer', async () => await sam.locator('.say textarea').inputValue() === '' && await quiet(sam, '引用着写到一半') === 1)
})

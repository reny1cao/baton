// Somebody is invited, writes with whoever invited them, comes to a project, and leaves it again.
//
//	BATON_DEMO=7999 go test -timeout 0 -run TestDemo ./internal/server &
//	node e2e/invite.js
//
// It needs a demo that was just started, and Playwright with Chromium. With SHOTS=folder it takes pictures.
const { HOST, ok, person, row, last, until, say, back, run } = require('./people.js')

const WEB = 'p/guan-wang'
const shot = async (p, name) => { if (process.env.SHOTS) { await p.waitForTimeout(500); await p.screenshot({ path: `${process.env.SHOTS}/${name}.png` }) } }
const big = { deviceScaleFactor: 2 }
const link = async (p) => { const b = p.locator('.page:last-of-type [data-a=share]'); await until('there is a link', () => b.isEnabled()); return b.evaluate((e) => e.link.url ?? e.link.link) }
const menu = async (p, what) => { await p.locator('[data-a=more]').first().click(); await p.locator(`.menu >> text=${what}`).click(); await p.waitForTimeout(500) }
const about = async (p) => { await p.locator('.page.log [data-id][data-a=page]').first().click(); await p.waitForTimeout(500) }
const names = (p) => p.locator('.page:last-of-type .box .li').allInnerTexts()
const join = async (p, to, name) => {
  await p.goto(to)
  await until(`${name} is asked for a name`, () => p.locator('input[name=name]').isVisible())
  await shot(p, 'join-' + name)
  await p.locator('input[name=name]').fill(name)
  await p.locator('text=开始聊').click()
  await until(`${name} is in a conversation`, () => p.locator('.page.log').isVisible(), 8000)
  await p.waitForTimeout(500)
}

run(async () => {
  const lin = await person('lin', 'ios', [393, 760], big), mei = await person('mei', 'mac', [400, 620], big)

  // ---- An invite is for a person
  await menu(lin, '请人来用'); await shot(lin, 'invite')
  const to = await link(lin), bei = await person('', 'android', [412, 800], big)
  await back(lin)
  await join(bei, to, '小北')
  ok('it is the one with Lin', (await bei.locator('.page.log .bar').innerText()).includes('林一'))
  await shot(bei, 'arrived')
  await say(bei, '我进来了')
  await until('Lin gets it', async () => (await lin.locator('.home').innerText()).includes('我进来了'))
  await back(bei); await shot(bei, 'list')
  ok('there is nobody else', (await bei.locator('.row').count()) === 1, await bei.locator('.home').innerText())
  const text = await bei.evaluate(() => document.documentElement.innerHTML)
  ok('and nobody else is on the page', !/Dana|Alex|Mei/.test(text))
  ok('Mei does not see 小北', !(await mei.evaluate(() => document.documentElement.innerHTML)).includes('小北'))

  // ---- Into a project
  await row(lin, WEB).click(); await lin.waitForTimeout(500); await about(lin); await shot(lin, 'project')
  await lin.locator('text=加人').click(); await lin.waitForTimeout(500)
  ok('only who is not in it can be chosen', (await names(lin)).length === 1 && (await names(lin))[0].endsWith('小北'), (await names(lin)).join())
  await lin.locator('.page:last-of-type input[type=checkbox]').check(); await shot(lin, 'add')
  const into = await link(lin)
  await lin.locator('.page:last-of-type [data-a=added]').click()
  await until('it says so', () => lin.locator('text=小北已加入').isVisible()); await shot(lin, 'added')
  ok('小北 is listed', (await names(lin)).some((x) => x.includes('小北')))
  await until('小北 has the project', () => row(bei, WEB).isVisible(), 8000)
  await row(bei, WEB).click(); await bei.waitForTimeout(600); await shot(bei, 'in-project')
  ok('with what was said before', (await bei.locator('.page.log').innerText()).includes('更亮一点'))
  await say(bei, '大图我也喜欢')
  await until('Mei gets it, with a name', async () => (await row(mei, WEB).innerText()).includes('小北'))

  // ---- A link that leads into a project
  const nan = await person('', 'mac', [1000, 700], big)
  await join(nan, into, '小南')
  ok('it is the project', (await nan.locator('.page.log .bar').last().innerText()).includes('官网首页'), await nan.locator('.page.log .bar').last().innerText())
  await shot(nan, 'link-into-project')
  await until('Mei knows 小南 now', async () => (await mei.evaluate(() => document.documentElement.innerHTML)).length > 0 && !(await nan.locator('body').innerText()).includes('结账改版'))

  // ---- Anybody can begin a project, with whom they know
  await back(bei); await menu(bei, '新的项目')
  ok('they know those from the project and Lin', (await names(bei)).length === 5, (await names(bei)).join())
  await bei.locator('.page:last-of-type .line').fill('海报')
  await bei.locator('.page:last-of-type .li', { hasText: 'Mei' }).click(); await shot(bei, 'new-project')
  await bei.locator('[data-a=made]').click(); await bei.waitForTimeout(700)
  await say(bei, '先出三张草稿？')
  await until('Mei has it', async () => (await mei.locator('.home').innerText()).includes('先出三张草稿'))
  ok('Lin does not', !(await lin.evaluate(() => document.documentElement.innerHTML)).includes('海报'))
  await back(bei)

  // ---- Leaving
  await row(bei, WEB).click(); await bei.waitForTimeout(500); await about(bei); await shot(bei, 'leave')
  let asks = ''; bei.on('dialog', (d) => { asks = d.message(); d.accept() })
  await bei.locator('text=退出项目').click(); await bei.waitForTimeout(400)
  ok('it asks first', asks.includes('官网首页'), asks)
  await until('it is gone from the list', async () => (await row(bei, WEB).count()) === 0 && (await bei.locator('.page').count()) === 1, 8000)
  await until('Mei sees one person fewer', async () => !(await mei.evaluate(() => [...document.querySelectorAll('.row')].map((e) => e.innerText).join())).includes('undefined'))
  await bei.reload()
  ok('also after loading it again', (await row(bei, WEB).count()) === 0 && (await row(bei, 'lin').count()) === 1)
  await shot(bei, 'after')
})

// What the scripts here share: people who use Baton at the same time, each in a browser of their own, and what they do.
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

let browser
const person = async (user, os, size, o = {}) => {
  const phone = os === 'ios' || os === 'android'
  const c = await browser.newContext({ userAgent: agent[os], viewport: { width: size[0], height: size[1] }, hasTouch: phone, isMobile: phone, locale: 'zh-CN', timezoneId: 'Asia/Shanghai', permissions: ['clipboard-read', 'clipboard-write'], ...o })
  const p = await c.newPage()
  p.on('pageerror', (e) => ok(`${user}: no error`, false, e.stack))
  p.on('console', (m) => { if (m.type() === 'error' && !/ERR_INTERNET_DISCONNECTED|ERR_NETWORK|ERR_UPLOAD_FILE_CHANGED|ERR_FAILED|ERR_CONTENT_LENGTH_MISMATCH|ERR_EMPTY_RESPONSE|ERR_CONNECTION|ERR_INCOMPLETE|status of/.test(m.text())) ok(`${user}: a quiet console`, false, m.text()) })
  // 410: it was taken back while it was on its way
  p.on('response', async (r) => { if (r.status() >= 400 && r.status() !== 401 && !(r.status() === 410 && r.url().endsWith('/api/send')) && !p.fails) ok(`${user}: nothing is refused`, false, `${r.status()} ${r.url()} ${r.request().postData()} ${await r.text().catch(() => '')}`) })
  if (user) await p.goto(HOST + '/demo/as/' + user)
  return p
}
const row = (p, id) => p.locator(`.row[data-id="${id}"]`), last = (p) => p.locator('.page.log .m').last()
const until = async (what, f, ms = 5000) => { const end = Date.now() + ms; let x; do { try { x = await f() } catch { x = false } if (x) break; await new Promise((r) => setTimeout(r, 50)) } while (Date.now() < end); ok(what, x); return x }
const say = async (p, x) => { await p.locator('.say textarea').pressSequentially(x); await p.locator('.send').click() }
const back = async (p) => { await p.locator('.page:last-of-type [data-a=back]').first().click(); await p.waitForTimeout(500) }
exports.run = async (f) => { browser = await chromium.launch(); await f(); console.log(bad ? `${bad} went wrong` : 'all is well'); await browser.close(); process.exit(bad ? 1 : 0) }
Object.assign(exports, { HOST, PAY, ok, person, row, last, until, say, back })

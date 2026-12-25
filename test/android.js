// Uses Baton on an Android phone (an emulator) as a person would, and takes pictures: the
// list, a conversation with the keyboard, and what can be done in a notification.
// The push comes the real way, from the hub through Google. See .github/workflows/phone.yml.
const { _android: android } = require('playwright')
const { execFileSync, execSync } = require('child_process')
const fs = require('fs')
const HOST = 'http://localhost:7999', OUT = process.env.OUT ?? '/tmp/android'
fs.mkdirSync(OUT, { recursive: true })
const wait = (ms) => new Promise((r) => setTimeout(r, ms))
const adb = (...a) => { try { return execFileSync('adb', a, { timeout: 30000, maxBuffer: 1 << 26 }) } catch (e) { return Buffer.from('failed: ' + e.message) } }
const sh = (s) => adb('shell', s).toString().trim()
let bad = 0
const ok = (what, yes, more = '') => { if (!yes) bad++; console.log(yes ? 'ok ' : 'NO ', what, yes ? '' : JSON.stringify(more)) }
const soon = async (f, s = 30) => { for (const end = Date.now() + s * 1000; Date.now() < end;) { const x = await f(); if (x) return x; await wait(700) } }
const picture = async (name, ms = 1200) => { await wait(ms); fs.writeFileSync(`${OUT}/${name}.png`, adb('exec-out', 'screencap -p')) }
const hub = async (path) => (await fetch(HOST + path, { headers: { Authorization: 'Basic ' + Buffer.from('lin@t.i:right').toString('base64'), Accept: 'application/json' } })).json()
// What is on the screen, whichever program shows it
const screen = () => {
  sh('uiautomator dump /sdcard/x.xml')
  return [...adb('exec-out', 'cat /sdcard/x.xml').toString().matchAll(/<node ([^>]*)/g)].map(([, a]) => {
    const f = Object.fromEntries([...a.matchAll(/([\w-]+)="([^"]*)"/g)].map((m) => [m[1], m[2]])), b = f.bounds?.match(/\d+/g)?.map(Number) ?? [0, 0, 0, 0]
    return { text: f.text || f['content-desc'], id: f['resource-id'], kind: f.class, x: (b[0] + b[2]) >> 1, y: (b[1] + b[3]) >> 1 }
  })
}
// A slow emulator asks now and then whether to wait for a program that does not answer
const seen = () => { const all = screen(), stuck = all.some((n) => /没有响应|t responding/.test(n.text)) && all.find((n) => /^(等待|Wait)$/.test(n.text)); if (stuck) sh(`input tap ${stuck.x} ${stuck.y}`); return stuck ? [] : all }
const find = (what, s = 10) => soon(() => seen().find((n) => typeof what === 'string' ? n.text === what : what.test(n.text) || what.test(n.id)), s)
const tap = async (what, s) => { const n = typeof what === 'object' && 'x' in what ? what : await find(what, s); if (n) sh(`input tap ${n.x} ${n.y}`); else console.log('   not on the screen:', String(what), JSON.stringify(screen().map((n) => n.text).filter(Boolean)).slice(0, 700)); return !!n }
const shade = (open) => sh('cmd statusbar ' + (open ? 'expand-notifications' : 'collapse'))

;(async () => {
  console.log(sh('getprop ro.build.version.release'), sh('dumpsys package com.android.chrome | grep versionName | head -1'), sh('getprop persist.sys.locale'))
  const [device] = await android.devices()
  sh('pm grant com.android.chrome android.permission.POST_NOTIFICATIONS')
  sh('settings put secure show_ime_with_hard_keyboard 1')
  // In a new language Chrome starts itself once more, which would end what holds on to it
  sh('am set-debug-app --persistent com.android.chrome')
  sh('echo "_ --disable-fre --no-first-run --no-default-browser-check" > /data/local/tmp/chrome-command-line')
  sh('am start -a android.intent.action.VIEW -d about:blank com.android.chrome'); await wait(25000); await picture('0-chrome'); sh('am force-stop com.android.chrome'); await wait(3000)
  let page
  for (let again = 0; ; again++) {
    try {
      const chrome = await device.launchBrowser({ locale: 'zh-CN', colorScheme: null })
      page = chrome.pages()[0] ?? await chrome.newPage()
      page.on('pageerror', (e) => { bad++; console.log('NO  the page has an error', e.message) })
      await page.goto(HOST + '/demo/as/lin', { timeout: 90000 }); await page.waitForSelector('.row', { timeout: 90000 }); await wait(10000)
      await page.evaluate(() => document.title); break
    } catch (e) { console.log('   Chrome went away:', e.message.split('\n')[0]); if (again > 3) throw e; await wait(8000) }
  }
  seen(); await picture('1-list')

  const card = page.locator('.card button')
  if (await card.count()) { await card.first().click(); await wait(1500); await picture('2-may-it-ring'); await tap(/^(Allow|允许)$/, 8) }
  // The browser gets its address from Google, and a phone that was just made may wait for that
  const asked = Date.now(); let told
  ok('it may ring', await soon(async () => { const [on, tip] = await page.evaluate(async () => [Notification.permission === 'granted' && !!await (await navigator.serviceWorker.getRegistration())?.pushManager.getSubscription(), document.querySelector('.tip')?.textContent]); told = tip ?? told; return on }, 180), await page.evaluate(() => Notification.permission) + ' ' + told)
  console.log(`   after ${Math.round((Date.now() - asked) / 1000)} s`)

  await page.locator('.row').filter({ hasText: '结账改版' }).click(); await page.waitForSelector('.log .m')
  await picture('3-conversation', 1500)
  await page.locator('.log textarea').click(); await picture('4-keyboard', 2500)
  // Digits, because the Chinese keyboard keeps letters until the person picks a word.
  sh('input text "1730"'); await page.locator('.log .send').click().catch((e) => console.log(e.message.slice(0, 200))); await picture('5-sent', 1500)
  ok('what is written arrives', await soon(async () => (await hub('/api/chat?id=p/jie-zhang')).msgs.some((m) => m.x === '1730')))
  const fits = await page.evaluate(() => [innerHeight, visualViewport.height, document.querySelector('.log textarea').getBoundingClientRect().bottom])
  ok('the field stands over the keyboard', fits[2] <= fits[1] + 1, fits)

  // Baton is not in front any more.
  sh('input keyevent 3'); await wait(1500)
  await fetch(HOST + '/demo/more'); await wait(4000); shade(true)
  let n = await find(/今天下午能上线吗/, 60); await picture('6-rings')
  ok('a message rings, through Google', n)
  if (!await find('回复', 2)) { const more = await find(/expand_button|Expand|展开/, 2); if (more) await tap(more) }
  if (await tap('回复')) {
    await wait(1500); sh('input text "17"'); await picture('7-reply'); await tap(/remote_input_send|^(Send|发送)$/)
    ok('it is answered in the notification', await soon(async () => (await hub('/api/chat?id=alex')).msgs.some((m) => m.x === '17')))
    await picture('8-replied')
  } else ok('it can be answered there', false)
  shade(false)

  await fetch(HOST + '/demo/ask'); await wait(4000); shade(true)
  n = await find(/导出超过一万行时/, 60); await picture('9-asks')
  if (!await find('一个大文件', 2)) { const more = await find(/expand_button|Expand|展开/, 2); if (more) await tap(more) }
  await tap('一个大文件')
  ok('an answer of the AI is picked there', await soon(async () => (await hub('/api/chat?id=@ai')).msgs.some((m) => m.x === '一个大文件')))
  shade(false)

  await fetch(HOST + '/demo/more'); await wait(4000); shade(true)
  await tap(/今天下午能上线吗/, 60); await picture('10-opened', 4000)
  ok('a press opens the conversation', await soon(() => page.evaluate(() => decodeURIComponent(location.pathname) === '/c/alex' && document.visibilityState === 'visible').catch(() => false)))
  ok('and then it is seen', await soon(async () => !(await hub('/api/now?lang=zh')).rings.length))

  sh('cmd uimode night yes'); await picture('11-night', 3000)
  await page.goBack(); await picture('12-night-list', 1500)
  console.log(bad ? bad + ' went wrong' : 'all is well'); process.exit(bad ? 1 : 0)
})().catch(async (e) => { console.log(e); await picture('error'); process.exit(1) })

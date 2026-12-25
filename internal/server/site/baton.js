// Every page works as a plain page. This adds what needs the browser: copying,
// reading the invite, notifications, and showing what is new by itself.
'use strict'
const $ = (s, at = document) => at.querySelector(s), all = (s, at = document) => [...at.querySelectorAll(s)]
const show = (el, on = true) => { if (el) el.hidden = !on }
const zh = document.documentElement.lang.startsWith('zh')
const send = async (path, body, method = 'POST') => {
  const r = await fetch(path, { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
  const d = await r.json().catch(() => ({}))
  if (!r.ok) throw Object.assign(new Error(d.error || r.statusText), { status: r.status })
  return d
}
const wrong = (el, e) => { el.textContent = e.status ? e.message : zh ? '连不上团队服务器，请再试一次。' : 'The team server does not answer. Try again.'; show(el) }

async function copy(text, button) {
  try { await navigator.clipboard.writeText(text) } catch {
    // Without https a browser has only this old way.
    const t = Object.assign(document.createElement('textarea'), { value: text })
    t.style.position = 'fixed'; document.body.append(t); t.select(); document.execCommand('copy'); t.remove(); button.focus()
  }
  const was = button.dataset.was ??= button.textContent
  button.textContent = zh ? '已复制' : 'Copied'
  $('#live').textContent = button.textContent
  clearTimeout(button.timer); button.timer = setTimeout(() => { button.textContent = was }, 2000)
}
async function share(data, button) {
  if (navigator.share) {
    try { return await navigator.share(data) } catch (e) { if (e.name === 'AbortError') return }
  }
  await copy([data.text, data.url].filter(Boolean).join('\n'), button)
}

document.addEventListener('click', (e) => {
  const b = e.target.closest('button'); if (!b) return
  if (b.dataset.copy) copy(b.dataset.copy, b)
  if (b.dataset.share) share({ text: b.dataset.share }, b)
  if (b.dataset.needs) { const t = $('textarea', b.form); t.setCustomValidity(t.value.trim() ? '' : b.dataset.needs) }
  else if (b.form) all('textarea', b.form).forEach((t) => t.setCustomValidity(''))
})
document.addEventListener('input', (e) => e.target.setCustomValidity?.(''))
document.addEventListener('submit', (e) => {
  if (e.target.dataset.sure && !confirm(e.target.dataset.sure)) return e.preventDefault()
  // Nothing is sent twice by an impatient second click.
  if (e.target.method === 'post') setTimeout(() => all('button', e.target).forEach((b) => { b.disabled = true }))
})
addEventListener('pageshow', (e) => { if (e.persisted) all('form button').forEach((b) => { b.disabled = false }) })

// ---- An invite
const join = $('#join')
if (join) {
  const token = location.hash.slice(1), phone = 'phone' in join.dataset
  const state = (name) => { all('[data-state]').forEach((d) => show(d, d.dataset.state === name)); return $(`[data-state=${name}]`) }
  const fill = (el, i) => {
    const set = (k, v) => all(`[data-fill=${k}]`, el).forEach((x) => { x.textContent = v ?? '' })
    set('name', i.name); set('first', i.first); set('by', i.by); set('left', i.left)
    all('[data-if=by]', el).forEach((x) => show(x, !!i.by)); all('[data-if=noby]', el).forEach((x) => show(x, !i.by))
    // § stands for the person who invited.
    const mate = i.by || i.people?.[0]?.Name || 'Alex'
    const walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
    while (walk.nextNode()) walk.currentNode.data = walk.currentNode.data.replaceAll('§', mate)
    const people = i.people ?? []
    all('[data-if=people]', el).forEach((x) => show(x, people.length > 0))
    all('[data-fill=faces]', el).forEach((x) => x.replaceChildren(...people.map((p) => Object.assign(document.createElement('span'), { className: `face c${p.Color}`, textContent: p.Initials, ariaHidden: 'true' }))))
    set('crew', new Intl.ListFormat(document.documentElement.lang, { type: 'conjunction' }).formatToParts(people.map((p) => p.Name)).map((x) => x.value === '和' ? ' 和 ' : x.value).join(''))
  }
  const enter = async (b, el) => {
    b.disabled = true
    try { const r = await send('/in', { token }); location.replace(r.next) } catch (e) {
      b.disabled = false
      if (e.status === 403) return look()
      wrong($('[data-fill=wrong]', el), e)
    }
  }
  const look = async () => {
    if (!token) return state('none')
    let i
    try { i = await send('/api/look', { token }) } catch (e) { return state(e.status && e.status < 500 ? 'gone' : 'off') }
    // The app on the Home Screen always starts here. After the first time there is nothing left to do.
    if (location.search === '?app' && i.state !== 'open' && i.here) return location.replace('/')
    const el = state(i.state === 'open' && i.own ? 'own' : i.state)
    fill(el, i)
    if (i.state === 'open' && (i.here || location.search === '?app' && i.own)) return enter($('[data-act=join]', el), el)
    if (i.state === 'open') document.title = $('h1', el).textContent.replace(/\s+/g, ' ')
  }
  join.addEventListener('click', (e) => {
    const b = e.target.closest('[data-act]'); if (!b) return
    const el = b.closest('[data-state]')
    if (b.dataset.act === 'join') enter(b, el)
    if (b.dataset.act === 'send') share({ text: b.dataset.text, url: location.href }, b)
    if (b.dataset.act === 'copy') copy(location.href, b)
    if (b.dataset.act === 'ask') share({ text: b.dataset.text }, b)
    if (b.dataset.act === 'again') look()
  })
  addEventListener('hashchange', () => location.reload())
  all('.tongue').forEach((f) => { f.action += location.hash }) // the invite stays in the address when the language changes
  look()
}

// ---- Connecting a computer
const start = $('#start')
if (start && !('done' in start.dataset)) {
  const part = (n) => $(`[data-link="${n}"]`), user = document.body.dataset.user, oops = $('.wrong', start)
  let made
  const get = () => made ??= send('/api/invites', { user, use: 'computer' }).catch((e) => { made = null; wrong(oops, e); throw e })
  const system = part('system')
  const lines = async () => {
    const i = await get(), line = system.value === 'windows' ? i.windows : i.command
    part('command').textContent = line
    part('prompt').textContent = `${part('prompt').dataset.text}\n\n${line}`
    all('[data-link^=copy-]').forEach((b) => { b.disabled = false; b.dataset.copy = b.previousElementSibling.textContent })
  }
  if (system) {
    system.value = /Windows/.test(navigator.userAgent) ? 'windows' : 'unix'
    system.addEventListener('change', lines); lines().catch(() => {})
    all('[data-tab]').forEach((b) => b.addEventListener('click', () => {
      all('[data-tab]').forEach((x) => x.setAttribute('aria-pressed', x === b))
      all('[data-pane]').forEach((p) => show(p, p.dataset.pane === b.dataset.tab))
    }))
  } else {
    get().catch(() => {}) // made before the tap: a phone opens its share sheet only right after one
    part('share').addEventListener('click', async (e) => { const b = e.currentTarget; const i = await get(); share({ text: b.dataset.text, url: i.link }, b) })
    part('copy').addEventListener('click', async (e) => { const b = e.currentTarget; const i = await get(); copy(i.link, b) })
  }
}

// ---- Adding a phone
document.addEventListener('click', async (e) => {
  if (e.target.id !== 'add-phone') return
  const box = $('#phone'), svg = $('svg', box)
  try {
    const i = await send('/api/invites', { user: document.body.dataset.user, use: 'phone' })
    svg.setAttribute('viewBox', `-4 -4 ${i.size + 8} ${i.size + 8}`); $('path', svg).setAttribute('d', i.qr)
    $('[data-copy]', box).dataset.copy = i.link
    show(box); box.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
  } catch (err) { wrong($('#phone-wrong'), err) }
})

// ---- Notifications on this device
const alerts = $('#alerts')
if (alerts) {
  const always = !!$('.devices'), later = 'baton-alerts-later', key = alerts.dataset.key
  const ios = 'standalone' in navigator, able = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window && key
  const remembered = () => { try { return localStorage.getItem(later) } catch { return null } }
  const state = (name) => { all('[data-when]', alerts).forEach((d) => show(d, d.dataset.when === name)); show(alerts, !!name && (always || ['ask', 'install', 'wechat'].includes(name) && !remembered())) }
  if (always) all('[data-alerts=later]', alerts).forEach((x) => x.remove())
  const bytes = (s) => Uint8Array.from(atob(s.replaceAll('-', '+').replaceAll('_', '/')), (c) => c.charCodeAt(0))
  const tell = (sub, method) => send('/push', { endpoint: sub.endpoint, keys: sub.toJSON().keys }, method)
  const see = async () => {
    if (/MicroMessenger/.test(navigator.userAgent)) return state('wechat')
    if (!able) return state(ios && !navigator.standalone ? 'install' : 'no')
    if (Notification.permission === 'denied') { all('[data-on]', alerts).forEach((x) => show(x, (x.dataset.on === 'app') === ios)); return state('blocked') }
    const reg = await navigator.serviceWorker.getRegistration()
    state(Notification.permission === 'granted' && await reg?.pushManager.getSubscription() ? 'on' : 'ask')
  }
  alerts.addEventListener('click', async (e) => {
    const b = e.target.closest('[data-alerts]'); if (!b) return
    const oops = $('.wrong', alerts); show(oops, false)
    if (b.dataset.alerts === 'later') { try { localStorage.setItem(later, '1') } catch {} return show(alerts, false) }
    b.disabled = true
    try {
      if (b.dataset.alerts === 'on') {
        if (await Notification.requestPermission() !== 'granted') return see()
        await navigator.serviceWorker.register('/sw.js')
        const reg = await navigator.serviceWorker.ready
        const sub = await reg.pushManager.getSubscription() ?? await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(key) })
        try { await tell(sub, 'POST') } catch (err) { await sub.unsubscribe(); throw err }
        state('on'); show(alerts)
      } else {
        const sub = await (await navigator.serviceWorker.getRegistration())?.pushManager.getSubscription()
        if (sub) { await tell(sub, 'DELETE').catch(() => {}); await sub.unsubscribe() }
        see()
      }
    } catch (err) { wrong(oops, err.status ? err : { status: 1, message: (zh ? '这个浏览器没能打开通知。它的原因：' : 'This browser could not turn them on. Its reason: ') + err.message }) } finally { b.disabled = false }
  })
  see()
}
if (document.body.classList.contains('in')) {
  navigator.serviceWorker?.register('/sw.js').catch(() => {})
  // An iPhone or iPad app needs a start address of its own: it does not share this browser's sign-in.
  if ('standalone' in navigator) $('link[rel=manifest]').href = '/app.webmanifest?own'
}

// ---- What only this device knows: its clock, and the number on its icon
function local() {
  all('input[name=tz]').forEach((x) => { x.value = x.defaultValue = new Date().getTimezoneOffset() })
  all('time[data-at]').forEach((x) => {
    const at = new Date(x.dataset.at * 1000), days = Math.round((new Date(at).setHours(0, 0, 0, 0) - new Date().setHours(0, 0, 0, 0)) / 864e5)
    const time = at.toLocaleTimeString(document.documentElement.lang, { hour: 'numeric', minute: '2-digit' })
    const day = days < 2 ? new Intl.RelativeTimeFormat(document.documentElement.lang, { numeric: 'auto' }).format(days, 'day') : at.toLocaleDateString(document.documentElement.lang, { weekday: 'long' })
    x.textContent = days ? `${day} ${time}` : time; x.dateTime = at.toISOString()
  })
  // The number stays for as long as something waits, not only until somebody looked.
  const now = $('#now'); if (now) navigator.setAppBadge?.(+now.dataset.count).catch(() => {})
  // What was being written is still there after a look at something else.
  all('form.write').forEach((f) => { const t = $('textarea', f), was = draft(f); if (was && !t.value) t.value = was })
}
const draft = (f, text) => { try { const k = 'draft ' + new URL(f.action).pathname; return text === undefined ? sessionStorage.getItem(k) : text ? sessionStorage.setItem(k, text) : sessionStorage.removeItem(k) } catch {} }
document.addEventListener('input', (e) => { if (e.target.matches('form.write textarea')) draft(e.target.form, e.target.value) })
document.addEventListener('submit', (e) => { if (e.target.matches('form.write')) draft(e.target, '') })
local()
// In the small window under the menu bar: as tall as the page, and it opens what was asked for.
const desk = window.webkit?.messageHandlers?.baton
if (desk) {
  const tall = () => desk.postMessage($('main').offsetHeight + ($('.bar')?.offsetHeight ?? 0))
  new ResizeObserver(tall).observe($('main')); tall()
  window.batonShow = (to) => { if (location.pathname !== to || to !== '/') location.href = to; else if (!all('textarea').some((t) => t.value)) location.reload() }
}

// ---- What is new, without asking for it
if (document.body.classList.contains('in')) {
  const busy = () => $('.putoff details[open]') || all('textarea,input:not([type=hidden])', $('main')).some((x) => x.value !== x.defaultValue || x === document.activeElement)
  const refresh = async () => {
    const r = await fetch(location.href, { headers: { Accept: 'text/html', 'Baton-Refresh': '1' } })
    if (!r.ok) return
    const next = new DOMParser().parseFromString(await r.text(), 'text/html')
    // A connected computer changes what the whole page does.
    if (start) { if ($('[data-done]', next)) location.reload(); return }
    const lists = '.rows,.field,.people,.wide,article,#now'
    if (!$(lists)) return
    if (alerts) $('#alerts', next)?.replaceWith(alerts) // it knows things about this device
    const at = scrollY; $('main').replaceChildren(...$('main', next).childNodes); document.title = next.title; local(); scrollTo(0, at)
  }
  // What came while the page was open is read once somebody does something here. Until then it stays new.
  const read = () => {
    const page = $('[data-unread]'); if (!page || document.visibilityState !== 'visible') return
    const ids = page.dataset.unread; page.removeAttribute('data-unread')
    const again = () => page.setAttribute('data-unread', ids)
    fetch(location.pathname + '/seen', { method: 'POST', body: new URLSearchParams({ ids }) }).then((r) => { if (!r.ok) again() }, again)
  }
  for (const e of ['pointerdown', 'keydown', 'wheel', 'touchstart', 'focus']) addEventListener(e, read, { passive: true })
  addEventListener('pointermove', (e) => { if (e.movementX || e.movementY) read() }, { passive: true })
  document.addEventListener('visibilitychange', read)
  const news = async () => {
    const mine = $('[data-invite]')
    if (mine) {
      const i = await send('/api/look', { token: mine.dataset.invite.split('#')[1] }).catch(() => ({}))
      if (i.state !== 'used') return
      show($('[data-if=wait]', mine), false); show($('[data-if=in]', mine)); show($('.copy', mine), false)
      const now = new DOMParser().parseFromString(await (await fetch('/team', { headers: { Accept: 'text/html' } })).text(), 'text/html')
      return $('.people').replaceWith($('.people', now))
    }
    if (busy()) return show($('#fresh'))
    await refresh(); $('#live').textContent = $('#fresh').textContent.split(/[.。]/)[0]
  }
  $('#fresh').addEventListener('click', () => location.reload())
  let events
  const listen = () => { events?.close(); events = new EventSource('/events'); events.onmessage = () => news().catch(() => {}) }
  if (!$('[data-done]')) {
    listen()
    addEventListener('pagehide', () => events.close())
    addEventListener('pageshow', (e) => { if (e.persisted) { listen(); news().catch(() => {}) } })
  }
}

// ---- When something is down, try again by itself
if ($('[data-again]')) {
  let wait = 3000
  const again = async () => {
    try { if ((await fetch(location.href, { headers: { Accept: 'text/html' }, cache: 'no-store' })).ok) return location.reload() } catch {}
    setTimeout(again, wait = Math.min(wait * 1.5, 30000))
  }
  setTimeout(again, wait)
}

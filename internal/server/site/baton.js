// What the conversations and the pages around them share, and those pages: an invite,
// connecting a computer, the team.
'use strict'
const $ = (s, at = document) => at.querySelector(s), all = (s, at = document) => [...at.querySelectorAll(s)]
const show = (el, on = true) => { if (el) el.hidden = !on }
const zh = document.documentElement.lang.startsWith('zh')
const send = async (path, body, method = 'POST', headers = {}) => {
  const r = await fetch(path, { method, headers: { ...headers, 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
  const d = await r.json().catch(() => ({}))
  if (!r.ok) throw Object.assign(new Error(d.error || r.statusText), { status: r.status })
  return d
}
const wrong = (el, e) => { el.textContent = e.status ? e.message : zh ? '连不上团队的服务器，请再试一次。' : 'The team server does not answer. Try again.'; show(el) }

// What is put into a Chinese sentence has a gap where Chinese meets Latin letters or digits, and no other (words.go).
const word = (c) => /[\p{L}\p{N}]/u.test(c ?? ''), han = (c) => /\p{Script=Han}/u.test(c)
const gap = (beside, x, written) => !word(beside) && written || word(beside) && word(x) && han(beside) !== han(x) ? ' ' : ''
const put = (sentence, mark, what) => {
  let out = '', rest = sentence, n = 0
  for (let m; what.length > n && (m = mark.exec(rest)); n++) {
    const x = String(what[n]), before = rest.slice(0, m.index), after = rest.slice(m.index + m[0].length)
    if (!zh) { out += before + m[0].replace(/\S+/, () => x); rest = after; continue }
    out += before.replace(/ $/, ''); rest = after.replace(/^ /, '')
    out += gap([...out].at(-1), [...x][0], before.endsWith(' ')) + x + gap([...rest][0], [...x].at(-1), after.startsWith(' '))
  }
  return out + rest
}

// ---- What was written and is not sent yet, kept on the device. null: this browser keeps nothing, as in a private window
const drawer = new Promise((yes, no) => { const r = indexedDB.open('baton', 1); r.onupgradeneeded = () => r.result.createObjectStore('out', { keyPath: 'id' }); r.onsuccess = () => yes(r.result); r.onerror = () => no(r.error); setTimeout(no, 2000) })
drawer.catch(() => {})
// A device that is full says so only at the end of the whole, not when it is asked.
const store = async (f) => { try { const all = (await drawer).transaction('out', 'readwrite'), r = f(all.objectStore('out')); return await new Promise((yes) => { all.oncomplete = () => yes(r.result); all.onabort = () => yes(null) }) } catch { return null } }

async function copy(text, button) {
  try { await navigator.clipboard.writeText(text) } catch {
    // Without https a browser has only this old way.
    const t = Object.assign(document.createElement('textarea'), { value: text, className: 'sr' })
    document.body.append(t); t.select(); document.execCommand('copy'); t.remove(); button.focus()
  }
  const was = button.dataset.was ??= button.textContent
  button.textContent = $('#live').textContent = zh ? '已复制' : 'Copied'
  clearTimeout(button.timer); button.timer = setTimeout(() => { button.textContent = was }, 2000)
}
async function share(data, button) {
  if (navigator.share) {
    try { return await navigator.share(data) } catch (e) { if (e.name === 'AbortError') return }
  }
  await copy([data.text, data.url].filter(Boolean).join('\n'), button)
}
document.addEventListener('click', (e) => { const b = e.target.closest('button[data-ask]'); if (b) share({ text: b.dataset.ask }, b) })
document.addEventListener('submit', (e) => {
  if (e.target.dataset.sure && !confirm(e.target.dataset.sure)) return e.preventDefault()
  // Nothing is sent twice by an impatient second click.
  if (e.target.method === 'post') setTimeout(() => all('button', e.target).forEach((b) => { b.disabled = true }))
})
addEventListener('pageshow', (e) => { if (e.persisted) all('form button').forEach((b) => { b.disabled = false }) })

// ---- An invite
const join = $('#join')
if (join) {
  const token = location.hash.slice(1)
  const state = (name) => { all('[data-state]').forEach((d) => show(d, d.dataset.state === name)); return $(`[data-state=${name}]`) }
  const fill = (el, i) => {
    const people = i.people ?? [], set = (k, v) => all(`[data-fill=${k}]`, el).forEach((x) => { x.textContent = v ?? '' })
    set('left', i.left)
    for (const [k, on] of Object.entries({ by: !!i.by, noby: !i.by, ask: !!i.ask, people: !!people.length })) all(`[data-if=${k}]`, el).forEach((x) => show(x, on))
    // § stands for the person who invited.
    const walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
    while (walk.nextNode()) walk.currentNode.data = put(put(walk.currentNode.data, /§/, [i.by || '']), /¤/, [i.name || ''])
    all('[data-fill=faces]', el).forEach((x) => { x.replaceChildren(...people.map((p) => { const e = document.createElement('span'), s = document.createElement('span'); e.className = `av h${p.Hue}${p.Two ? ' two' : ''}`; e.title = p.Name; s.textContent = p.Initials; e.append(s); return e })) })
  }
  const enter = async (el, name) => {
    const b = $('.btn', el), oops = $('[data-fill=wrong]', el)
    b.disabled = true; show(oops, false)
    try { location.replace((await send('/in', { token, name })).next) } catch (e) {
      b.disabled = false
      if (e.status === 403) return look()
      wrong(oops, e)
    }
  }
  const look = async () => {
    if (!token) return state('none')
    let i
    try { i = await send('/api/look', { token }) } catch (e) { return state(e.status && e.status < 500 ? 'gone' : 'off') }
    // The app on the Home Screen always starts here. After the first time there is nothing left to do.
    if (location.search === '?app' && i.state !== 'open' && i.here || i.ask && i.here) return location.replace('/')
    const el = state(i.state === 'open' && i.own ? 'own' : i.state)
    fill(el, i)
    if (i.state === 'open' && (i.here || location.search === '?app' && i.own)) return enter(el)
    if (i.state === 'open') document.title = $('h1', el).innerText.trim()
  }
  join.addEventListener('submit', (e) => {
    e.preventDefault()
    const name = $('[name=name]', e.target), asks = name && !name.closest('label').hidden
    if (asks && !name.value.trim()) return name.focus()
    enter(e.target.closest('[data-state]'), asks ? name.value.trim() : undefined)
  })
  $('[data-act=again]').addEventListener('click', look)
  addEventListener('hashchange', () => location.reload())
  all('form[action="/lang"]').forEach((f) => { f.action += location.hash }) // the invite stays in the address when the language changes
  look()
}

// ---- Connecting a computer
const start = $('#start')
if (start && !('done' in start.dataset)) {
  const part = (n) => $(`[data-link="${n}"]`), user = document.body.dataset.user
  let made
  const get = () => made ??= send('/api/invites', { user, use: 'computer' }).catch((e) => { made = null; wrong($('.wrong'), e); throw e })
  const system = part('system')
  if (system) {
    const lines = async () => {
      const i = await get(), line = system.value === 'windows' ? i.windows : i.command
      part('command').textContent = line; all('[data-for]').forEach((e) => show(e, e.dataset.for === system.value))
      part('prompt').textContent = `${part('prompt').dataset.text}\n\n${line}`
      for (const n of ['command', 'prompt']) { const b = part('copy-' + n); b.disabled = false; b.onclick = () => copy(part(n).textContent, b) }
    }
    system.value = /Windows/.test(navigator.userAgent) ? 'windows' : 'unix'
    system.addEventListener('change', lines); lines().catch(() => {})
    all('[data-tab]').forEach((b) => b.addEventListener('click', () => {
      all('[data-tab]').forEach((x) => x.setAttribute('aria-pressed', x === b))
      all('[data-pane]').forEach((p) => show(p, p.dataset.pane === b.dataset.tab))
    }))
  } else {
    get().catch(() => {}) // made before the tap: a phone opens its share sheet only right after one
    part('share').addEventListener('click', async (e) => { const b = e.currentTarget, i = await get(); share({ url: i.link }, b) })
  }
  const wait = async () => {
    const r = await fetch('/arrivals').catch(() => null)
    if (!r) await new Promise((yes) => setTimeout(yes, 5000))
    else if (r.redirected || r.status === 401) return location.reload()
    const next = await fetch(location.href, { headers: { Accept: 'text/html' } }).then((r) => r.text()).catch(() => '')
    if (new DOMParser().parseFromString(next, 'text/html').querySelector('[data-done]')) location.reload(); else wait()
  }
  wait()
}

// ---- Notifications on this device. They are turned on here and in the conversations (site.js).
const pushed = (sub, method, headers) => send('/push', { endpoint: sub.endpoint, keys: sub.toJSON().keys }, method, headers)
// The browser has its address from Google, Apple or Mozilla. When they do not know an address of their own, it gets another one.
const enroll = async (key, headers) => {
  await navigator.serviceWorker.register('/sw.js')
  const reg = await navigator.serviceWorker.ready, bytes = Uint8Array.from(atob(key.replaceAll('-', '+').replaceAll('_', '/')), (c) => c.charCodeAt(0))
  for (let last = false; ; last = true) {
    const sub = await reg.pushManager.getSubscription() ?? await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes })
    try { return await pushed(sub, 'POST', headers) } catch (e) { await sub.unsubscribe(); if (last || e.status !== 410) throw e }
  }
}
// after hears when that changed.
const bell = (alerts, after) => {
  const able = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window && alerts.dataset.key
  const state = (name) => all('[data-when]', alerts).forEach((d) => show(d, d.dataset.when === name))
  const see = async () => {
    if (!able) return state('standalone' in navigator && !navigator.standalone ? 'install' : 'no')
    if (Notification.permission === 'denied') return state('blocked')
    const reg = await navigator.serviceWorker.getRegistration()
    state(Notification.permission === 'granted' && await reg?.pushManager.getSubscription() ? 'on' : 'ask')
  }
  alerts.addEventListener('click', async (e) => {
    const b = e.target.closest('[data-alerts]'); if (!b) return
    const oops = $('.wrong', alerts.closest('.info')); show(oops, false); b.disabled = true
    try {
      if (b.dataset.alerts === 'on') {
        if (await Notification.requestPermission() !== 'granted') return see()
        await enroll(alerts.dataset.key)
      } else {
        const sub = await (await navigator.serviceWorker.getRegistration())?.pushManager.getSubscription()
        if (sub) { await pushed(sub, 'DELETE').catch(() => {}); await sub.unsubscribe() }
      }
      see(); after?.()
    } catch (err) { wrong(oops, err.status ? err : { status: 1, message: (zh ? '这个浏览器没能打开通知。它的原因：' : 'This browser could not turn them on. Its reason: ') + err.message }) } finally { b.disabled = false }
  })
  see()
}

// ---- When something is down, try again by itself
if ($('[data-again]')) {
  const h = $('[data-on]'); if (h && navigator.onLine) h.textContent = h.dataset.on
  let wait = 3000
  const again = async () => {
    try { if ((await fetch(location.href, { headers: { Accept: 'text/html' }, cache: 'no-store' })).ok) return location.reload() } catch { /* not yet */ }
    setTimeout(again, wait = Math.min(wait * 1.5, 30000))
  }
  setTimeout(again, wait)
}

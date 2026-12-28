// What a browser has around the conversations (app.js): news from the hub and
// what goes to it (chat.go), what was written and is not sent yet, the address,
// and notifications. What it shares with the other pages is in baton.js.
'use strict'
;(async () => {
  const at = JSON.parse(document.getElementById('state').textContent), root = document.getElementById('app'), ua = navigator.userAgent
  const os = /iPhone|iPad|iPod/.test(ua) || /Mac/.test(ua) && navigator.maxTouchPoints > 1 ? 'ios' : /Android/.test(ua) ? 'android' : /Mac/.test(ua) ? 'mac' : 'win'
  const phone = os === 'ios' || os === 'android', shell = /BatonDesk/.test(ua)
  const old = 'kept' in document.documentElement.dataset // from the last time, and what is new since comes after it (sw.js)
  const mark = /static\/(\w+)/.exec($('script[src]').src)?.[1] // which Baton this is
  let app, skew = old ? 0 : at.now - Date.now()
  const t = (s, ...a) => put(at.words[s] ?? s, / ?%[sd] ?/, a)
  const failed = async (r) => { const d = await r.json().catch(() => ({})); if (!r.ok) throw Object.assign(new Error(d.error || t('Something went wrong on the server.')), { status: r.status }); return d }

  // An answer may be older than what the stream said while it was on its way. Then the stream is right.
  const heard = new Map()
  let asking = 0
  const newer = (id, since) => { const h = heard.get(id); return h?.at >= since && h.x }
  const sift = (d, since) => {
    if (d.msgs) d.msgs = d.msgs.map((m) => { const x = newer(m.id, since); return x ? { ...x, old: undefined } : m })
    if (d.chats) d.chats = d.chats.map((c) => { const x = newer('c ' + c.id, since); return x ? { ...x, more: c.more, asked: c.asked } : c })
    return d
  }
  // Somebody else may have signed in with this browser since. What is done here is only ever done as who the page is for.
  const as = { 'Baton-Me': at.me }, json = { ...as, 'Content-Type': 'application/json' }
  const calls = new Set()
  const ask = async (path, body) => {
    const since = performance.now(), data = JSON.stringify(body), stop = new AbortController(), call = { stop, since }
    // A connection that says nothing any more is given up, and the next one tried
    const slow = setTimeout(() => stop.abort(), 20000)
    asking++; calls.add(call)
    try {
      const r = await fetch(path, { signal: stop.signal, ...body === undefined ? { cache: 'no-store', headers: as } : { method: 'POST', headers: json, body: data, keepalive: path === '/api/seen' } })
      if (r.status === 401) await away()
      return sift(await failed(r), since)
    } finally { clearTimeout(slow); calls.delete(call); if (!--asking) heard.clear() }
  }
  // What was asked before the network was gone gets no answer any more
  const naps = new Set(), nap = (ms) => new Promise((yes) => { const f = () => { clearTimeout(n); naps.delete(f); yes() }, n = setTimeout(f, ms); naps.add(f) })
  const hurry = () => { trying = wait = 1000; for (const f of naps) f(); for (const c of calls) if (performance.now() - c.since > 3000) c.stop.abort(); pictures.hurry() }
  // Not signed in here any more
  let ended = false
  const away = async () => { ended = true; await forget(); location.replace('/') }
  // On a bad connection whatever got lost holds up all that comes after it. Pictures and files go over another one
  // than the words: a browser makes that for what goes without a cookie, and the hub gives a pass for it (upload.go).
  let pass = null
  const aside = async (path, o) => {
    for (let last = false; ; last = true) {
      const p = await (pass ??= ask('/api/pass', {}).then((d) => d.pass, (e) => { pass = null; throw e })), r = await fetch(path, { ...o, credentials: 'omit', headers: { ...as, ...o.headers, 'Baton-Pass': p } })
      if (r.status !== 401 || last) return r
      pass = null // the hub was started again
    }
  }
  const pictures = Pictures({ get: aside, away, t, icon: '<svg class="i" viewBox="0 0 24 24" aria-hidden="true"><path d="M21 12a9 9 0 1 1-9-9c2.520 0 4.930 1 6.740 2.740L21 8"/><path d="M21 3v5h-5"/></svg>' })
  const why = (e) => app.tip(e.status ? e.message : t('Could not reach the server.'))

  // ---- What is new
  const saw = new Set(), local = new Map() // what was looked at here, and pictures that are on this device anyway
  const undone = new Set()
  const took = (d) => {
    const back = []
    for (const c of d.chats ?? []) { for (const k of ['nw', 'hits', 'named']) c[k] = c[k].filter((id) => !saw.has(id)) }
    for (const m of d.msgs ?? []) { m.files?.forEach((f, i) => { if (f.pic && local.get(m.id)?.[i]) f.local = local.get(m.id)[i] }); if (m.gone && !undone.has(m.id)) { undone.add(m.id); back.push(m.id) } }
    if (back.length && keeps) pictures.drop(back)
    return d
  }
  let es, beat = 0, last = 0, lost = 0, waiting = []
  const silent = (ms) => { lost ||= setTimeout(() => { app.line(false); pictures.lost() }, ms) }, here = () => { beat = Date.now(); clearTimeout(lost); lost = 0; app.line(true) }
  function listen() {
    if (!at.tab) return renew()
    es?.close(); beat = Date.now(); silent(5000)
    es = new EventSource(`/events?tab=${at.tab}&last=${last}`)
    es.onopen = () => { here(); hurry(); flush(); look(); adopt(true); setTimeout(adopt, 5000) }
    es.addEventListener('here', here)
    es.addEventListener('again', fresh)
    es.onmessage = (e) => { here(); last = +e.lastEventId; const d = took(JSON.parse(e.data))
      if (asking) { const at = performance.now(); d.msgs.forEach((x) => heard.set(x.id, { at, x })); d.chats?.forEach((x) => heard.set('c ' + x.id, { at, x })) }
      app.take(d); remember(); if (d.msgs.some((m) => m.f !== at.me)) ask('/api/got', { tab: at.tab, n: last }).catch(() => {}); tidy(); waiting.splice(0).forEach((f) => f()) }
    es.onerror = () => {
      silent(3000)
      if (es.readyState === 2) setTimeout(() => ask('/api/got', { tab: at.tab, n: last }).then(listen, (e) => e.status === 401 || listen()), 4000)
    }
  }
  // The hub does not know this page any more, or the page is one that was kept. It goes on with what there is now.
  let renewing = false, late = '', trying = 1000, retry = 0, goal = null, joining = []
  const fresh = () => { at.tab = ''; listen() }
  async function renew() {
    if (renewing) return
    clearTimeout(retry); renewing = true; es?.close(); es = null; silent(5000)
    const to = goal
    try {
      tell()
      const d = await ask('/api/open', { ...to?.what ?? app.place, have: app.have })
      pass = Promise.resolve(d.pass); skew = d.now - Date.now(); trying = 1000
      app.anew(took(d.news)); at.tab = d.tab; last = 0; here(); remember()
      if (to && goal === to) { goal = null; if (!(touched > to.at)) lead(d.open, to.path) }
      if (d.version !== mark) late = d.version
      if (keeps && (d.version !== at.version || d.lang !== zhOrEn)) shelve().catch(() => {})
    } catch (e) {
      if (e.status === 401 || e.status === 403) return away()
      if (e.status === 404 && to) { goal = null; return location.assign(to.path + '?now') }
      app.line(false); retry = setTimeout(listen, trying = Math.min(trying * 1.6, 15000))
    } finally { renewing = false; joining.splice(0).forEach((f) => f()) }
    if (at.tab) listen()
  }
  // Where an address leads that was not known here before
  let touched = 0
  addEventListener('pointerdown', () => { touched = performance.now() }, true)
  const lead = ({ c, m }, path) => { if (!app.has(c)) return location.assign(path + '?now'); app.go('c', c, m ? { m } : {}) }
  // Baton itself is newer now. That waits until nobody looks, and until the worker has it (sw.js).
  // What is being written is kept, except for files.
  let looked = 0
  setInterval(async () => {
    if (!late || app.busy || out.length || document.visibilityState === 'visible' && performance.now() - Math.max(touched, 0) < 60000) return
    if (keeps && navigator.serviceWorker?.controller) {
      if (Date.now() - looked > 60000) { looked = Date.now(); await (await navigator.serviceWorker.getRegistration())?.update().catch(() => {}) }
      const has = (await caches.keys()).filter((k) => k.startsWith('baton-/'))
      if (has.length !== 1 || has[0] !== 'baton-/static/' + late) return
    }
    location.reload()
  }, 3000)
  const alive = () => { if (es && document.visibilityState === 'visible' && (es.readyState === 2 || Date.now() - beat > 22000)) { hurry(); listen() } }
  setInterval(alive, 5000)
  const back = () => { hurry(); if (at.tab || !renewing) listen(); flush() }
  addEventListener('online', back); addEventListener('offline', () => app.line(false))
  addEventListener('pageshow', (e) => { if (e.persisted) back() })

  // ---- What was seen
  const seen = new Map()
  let soon = 0
  const tell = async () => { soon = 0; for (const [c, ids] of [...seen]) { seen.delete(c); await ask('/api/seen', { c, ids: [...ids] }).catch((e) => { if (!e.status || e.status >= 500) { seen.set(c, new Set([...ids, ...seen.get(c) ?? []])); soon ||= setTimeout(tell, 8000) } }) } }
  const look = () => { soon ||= setTimeout(tell, 150) }

  // ---- What was written. It is kept on the device until the hub has it, also when the page is closed.
  // What another window has sent or taken back meanwhile does not come back by this one.
  const keep = async (m, more) => { m.kept = await store((s) => { const r = s.get(m.id); r.onsuccess = () => { if (r.result || !m.kept || more?.off) s.put({ id: m.id, me: at.me, off: r.result?.off, ...more, m: { ...m, made: undefined, files: m.files?.map(({ n, s, pic, raw, up, key, fit }) => ({ n, s, pic, raw, up, key, fit })) } }) }; return r }) !== null || m.kept }
  const out = [] // what waits to be sent
  // Another window of this browser may have sent it, or taken it back. Not so on a device that is
  // full: that keeps nothing, and this window has it alone.
  const settled = async (m) => {
    const kept = await store((s) => s.get(m.id)), had = app.msg(m.id)?.wait
    if (kept === undefined && m.kept) { gone(m); if (had) app.take({ drop: [m.id] }); return true }
    if (kept?.off && !m.off) { m.off = true; if (had) app.take({ drop: [m.id] }) }
    return m.off
  }
  const busy = new Set() // the conversations in which something is on its way
  let wait = 1000, again = 0
  // A file goes in pieces, each about as large as gets through in a second, so that words need not wait
  // behind it where both share a connection. The hub keeps what arrived (upload.go), and after a break it goes on from there.
  let words = 0, piece = 32 << 10
  const upload = async (f, m) => {
    if (!f.key) { f.key = host.id().slice(2) + host.id().slice(2); if (out.includes(m)) keep(m) }
    for (let at = 0, bad = 0; ;) {
      for (let n = 0; (words || app.typing) && n < 80; n++) await new Promise((yes) => setTimeout(yes, 100))
      if (!out.includes(m) || await settled(m)) return
      const began = performance.now(), size = Math.min(piece, f.raw.size - at)
      const stop = new AbortController(), call = { stop, since: began }, slow = setTimeout(() => stop.abort(), 15000 + size / 8)
      let d
      calls.add(call)
      try {
        const body = await f.raw.slice(at, at + size).arrayBuffer().catch(() => { throw Object.assign(new Error(t('%s was changed or is gone. Add it again.', f.n)), { status: 1 }) })
        const r = await aside('/api/upload?' + new URLSearchParams({ name: f.n, key: f.key, at, size: f.raw.size }), { method: 'POST', body, signal: stop.signal })
        if (r.status === 401) await away()
        d = await failed(r); bad = 0
      } catch (e) {
        piece = 8 << 10
        if (e.status && e.status < 500 || navigator.onLine === false || ++bad > 3) throw e
        await nap(400 * 2 ** bad); continue
      } finally { clearTimeout(slow); calls.delete(call) }
      if (d.blobId) return d
      const took = performance.now() - began
      if (d.at === at + size) piece = Math.max(4 << 10, Math.min(1 << 20, took < 1000 ? piece * 2 : took > 2000 ? piece / 2 : piece)) | 0
      at = d.at
    }
  }
  // A phone's camera makes far more of a photo than one sees in a conversation, and it would be on its way for
  // minutes. What goes out is as large as with other messengers. A computer sends every file as it is.
  const drawn = async (img, side, quality) => {
    const k = Math.min(1, side / Math.max(img.naturalWidth, img.naturalHeight)), c = document.createElement('canvas')
    c.width = Math.max(1, Math.round(img.naturalWidth * k)); c.height = Math.max(1, Math.round(img.naturalHeight * k))
    const x = c.getContext('2d'); x.imageSmoothingQuality = 'high'; x.drawImage(img, 0, 0, c.width, c.height)
    if (img.png) { const all = x.getImageData(0, 0, c.width, c.height).data; for (let i = 3; i < all.length; i += 4) if (all[i] < 255) return null }
    return new Promise((yes) => c.toBlob(yes, 'image/jpeg', quality))
  }
  const fit = async (f) => {
    const type = f.raw?.type, img = new Image()
    if (!f.pic || f.fit || !type || type === 'image/gif') return
    f.fit = true
    try {
      img.src = f.local ?? URL.createObjectURL(f.raw); await img.decode(); img.png = type === 'image/png'
      if (phone && f.raw.size > (img.png ? 600 : 300) << 10) {
        const b = await drawn(img, 2048, .85)
        if (b && b.size < f.raw.size * .8) { f.raw = new File([b], f.n = f.n.replace(/\.\w+$/, '') + '.jpg', { type: b.type }); f.s = b.size }
      }
      if (f.raw.size > 100 << 10) return await drawn(img, 800, .7)
    } catch { /* it goes as it is */ }
  }
  // It is on this device, and so it stays there to be seen
  const prepare = (m) => m.made ??= m.files?.some((f) => f.pic) && (async () => {
    for (const [i, f] of m.files.entries()) { const small = await fit(f); if (keeps && f.pic) await pictures.keep(m.id, i, small ?? f.raw, small && f.raw) }
    if (out.includes(m)) await keep(m)
  })()
  // What a photo is here is not what it will be when it goes out
  const weighs = (f) => phone && /^image\/(jpe?g|webp)$/.test(f.type) ? Math.min(f.size, 1 << 20) : f.size
  const parcel = (m) => ({ id: m.id, c: m.c, x: m.x, re: m.re, at: m.at, files: m.files?.map((f) => f.up) })
  const gone = (m) => { const i = out.indexOf(m); if (i >= 0) out.splice(i, 1) }
  // One after the other in each conversation. What has a file with it takes long, and words overtake it, unless they are about it.
  const flush = () => { clearTimeout(again); for (const c of new Set(out.map((m) => m.c))) { carry(c, false); carry(c, true) } }
  async function carry(c, large) {
    const lane = c + (large ? ' files' : '')
    if (busy.has(lane)) return
    busy.add(lane)
    for (let m; (m = out.find((m) => m.c === c && large === !!m.files?.length && !out.some((x) => x.id === m.re)));) {
      try {
        if (!await settled(m) && large) { await prepare(m); for (const f of m.files) if (!f.up && !m.off && out.includes(m)) { f.up = await upload(f, m); if (out.includes(m)) await keep(m) } }
        if (out.includes(m)) await settled(m)
        if (!out.includes(m)) continue
        if (!m.off) {
          words++
          const d = await ask('/api/send', parcel(m)).finally(() => { words-- })
          wait = 1000
          if (!m.off) {
            gone(m); store((s) => s.delete(m.id)); app.take(took(d)); remember(); if (d.missed) app.tip(t('%s did not get this message.', d.missed))
            continue
          }
        }
        // Also when it did not arrive: the hub sees to it that it does not arrive later
        await ask('/api/unsay', { id: m.id })
        gone(m); store((s) => s.delete(m.id)); if (m.sent) app.take({ msgs: [{ ...m, gone: true, off: undefined }] })
      } catch (e) {
        if (e.status === 401) break // the page is on its way to where one signs in, and this goes out after that
        if (!e.status || e.status === 429 || m.off && e.status >= 500 || e.status >= 502 && e.status <= 504) { again = setTimeout(flush, wait = Math.min(wait * 2, 30000)); break }
        gone(m)
        if (e.status === 410) { store((s) => s.delete(m.id)); app.take({ drop: [m.id] }); continue } // taken back in another window
        // It cannot be taken back any more, because somebody works on it already. Then it stands
        if (m.off) { store((s) => s.delete(m.id)); why(e); await ask('/api/chat?' + new URLSearchParams({ id: m.c, to: m.id })).then((d) => app.take(took({ msgs: d.msgs.filter((x) => x.id === m.id) }))).catch(() => {}); continue }
        app.take({ msgs: [{ ...app.msg(m.id), wait: undefined, fail: true }] }); why(e); keep(m, { fail: true })
      }
    }
    busy.delete(lane)
    if (large && out.some((m) => m.c === c && !m.files?.length)) carry(c, false) // what was about it
  }
  // The page may end here, so all that can go goes at once. If it is there again, it asks whether that arrived.
  let left = ''
  const leave = () => {
    tell(); if (later) write()
    const all = []
    // What is about one that cannot go yet waits for it
    for (const m of out) if (!m.off && (m.files ?? []).every((f) => f.up) && !(out.some((x) => x.id === m.re) && !all.some((x) => x.id === m.re))) all.push(m)
    const which = all.map((m) => m.id).join()
    if (left === which) return // it is told twice that the page ends
    left = which; setTimeout(() => { left = '' }, 2000)
    fetch('/api/send', { method: 'POST', headers: json, body: JSON.stringify({ all: all.map(parcel) }), keepalive: true }).catch(() => {}); flush()
  }
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'hidden') leave() })
  addEventListener('pagehide', leave)
  const own = (m) => local.set(m.id, m.files?.map((f) => f.pic && (f.local = f.url ??= URL.createObjectURL(f.raw))))

  // What was written here before, or in another window that is closed by now, goes out from this one.
  // What was answered in a notification (sw.js) has no window, and goes out at once.
  const adopt = (now) => store((s) => s.getAll()).then((all) => {
    for (let { m, me, fail, off, rung } of (all ?? []).sort((a, b) => a.m.t - b.m.t)) {
      if (me !== at.me) { store((s) => s.delete(m.id)); continue } // of whoever was signed in here before
      if (now && !rung || out.some((x) => x.id === m.id)) continue
      const had = app.msg(m.id)
      if (had?.fail && !off) continue
      if (had && !off) { store((s) => s.delete(m.id)); continue } // it did arrive
      // What was answered so long ago may not be meant any more. It is there to be sent with a tap.
      const old = rung && Date.now() - m.t > 432e5; fail ||= old
      if (old) keep(m, { fail })
      if (!fail) out.push(Object.assign(m, { off, kept: true }))
      if (off) app.take(m.sent ? { msgs: [{ ...m, gone: true }] } : { drop: [m.id] })
      else { own(m); app.take({ msgs: [{ ...m, wait: fail ? undefined : true, fail }] }) }
    }
    flush()
  })

  // ---- What was said last is there at once the next time, also without a connection
  const keeps = 'caches' in window && !shell, zhOrEn = zh ? 'zh' : 'en'
  let later = 0
  const write = () => { clearTimeout(later); later = 0; if (!ended) shelf('talks', (s) => s.put({ me: at.me, ...app.known }, 'last')) }
  const remember = (soon) => { if (keeps) later ||= setTimeout(write, soon ? 200 : 3000) }
  const plain = (r) => { const h = new Headers(r.headers); h.delete('Content-Encoding'); h.delete('Content-Length'); return h }
  // And the page they stand on, as the server makes it now
  const shelve = async () => {
    const r = await fetch('/', { headers: { Accept: 'text/html' }, signal: AbortSignal.timeout(60000) }), text = await r.text(), d = JSON.parse(new DOMParser().parseFromString(text, 'text/html').getElementById('state')?.textContent ?? 'null')
    if (d?.me !== at.me || ended) return
    await (await caches.open('baton-kept')).put('/', new Response(text, { headers: plain(r) })); Object.assign(at.words, d.words); at.version = d.version; at.push = d.push; at.computers = d.computers
  }

  // ---- The address. The list is at the bottom of the history, a conversation on it, and what belongs to one on that.
  const where = (kind, arg) => kind === 'c' ? '/c/' + arg.split('/').map(encodeURIComponent).join('/') : location.pathname
  let deep = 0, mine = false, then = null
  function push(kind, arg, i) {
    const s = { n: deep + 1, kind, arg, i }
    if (kind !== 'c' || !deep) { deep++; return history.pushState(s, '', where(kind, arg)) }
    const put = () => { deep = s.n = 1; history.replaceState(s, '', where(kind, arg)) }
    if (deep === 1) return put()
    then = put; history.go(1 - deep)
  }
  addEventListener('popstate', (e) => {
    if (then) { const f = then; then = null; return f() }
    const s = e.state ?? { n: 0 }, still = os === 'ios' && !mine; mine = false
    if (s.n < deep && app.shut()) return history.pushState({ ...s, n: deep, ...app.at }, '', where(app.at.kind, app.at.arg))
    while (deep > s.n) { deep--; app.pop(still || deep > s.n) }
    if (s.n > deep) try { app.go(s.kind, s.arg, { i: s.i, still: true }); deep = s.n } catch { history.back() }
  })
  async function open(path) {
    const [, kind, name] = /^\/([cm])\/([^?]+)/.exec(path) ?? [], id = decodeURIComponent(name ?? '')
    if (!kind) return deep && history.go(-deep)
    const there = () => kind === 'c' ? app.has(id) : app.msg(id)
    if (!there()) await new Promise((yes) => { waiting.push(yes); setTimeout(yes, 1500); alive() })
    if (!there()) { goal = { what: { [kind]: id }, path, at: performance.now() }; fresh() }
    else if (kind === 'c') app.go('c', id); else app.go('c', app.msg(id).c, { m: id })
  }

  // ---- Notifications
  const able = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window && at.push && !shell
  let told = able ? undefined : true
  const told2 = async () => { const reg = await navigator.serviceWorker.getRegistration(); told = Notification.permission === 'denied' || Notification.permission === 'granted' && !!await reg?.pushManager.getSubscription(); app.list() }
  async function ring() {
    try {
      if (await Notification.requestPermission() !== 'granted') return told2()
      await enroll(at.push, as); told2()
    } catch (e) { why(e.status ? e : { status: 1, message: t('This browser could not turn them on. Its reason: ') + e.message }) }
  }
  // What was seen, here or elsewhere, need not lie among the notifications any more.
  let unseen = []
  const tidy = async (open = unseen) => { for (const n of await (await navigator.serviceWorker?.getRegistration())?.getNotifications() ?? []) if (n.data?.talk ? !open.includes(n.data.talk) : n.tag === 'many' && !open.length) n.close() }
  // Who does not want them now is not asked again. They stay among the devices, on the page with the people.
  const hello = () => {
    try { if (localStorage.getItem(`later ${at.me}`)) return null } catch { /* nothing is kept */ }
    const later = () => { try { localStorage.setItem(`later ${at.me}`, '1') } catch { told = true } }
    if (os === 'ios' && !able && !shell && !navigator.standalone && !/MicroMessenger/.test(ua)) return { text: t('To get notifications, put Baton on the Home Screen first.'), button: t('Show me how'), go: () => app.go('install'), later }
    return told === false ? { text: t('Do you want a notification when somebody writes to you?'), button: t('Turn on notifications'), go: ring, later } : null
  }
  if ('serviceWorker' in navigator && !shell) {
    navigator.serviceWorker.register('/sw.js').catch(() => {})
    navigator.serviceWorker.addEventListener('message', (e) => { if (e.data.open) open(e.data.open); adopt(true) })
  }
  // On an iPhone the app on the Home Screen does not share this browser's sign-in, and gets one of its own.
  if ('standalone' in navigator) document.querySelector('link[rel=manifest]').href = '/app.webmanifest?own'

  // ---- What the conversations ask of the device
  const draft = (c) => `draft ${at.me} ${c}`, parse = (s) => { try { return JSON.parse(s) } catch { return null } }
  addEventListener('storage', (e) => { if (e.key?.startsWith(draft(''))) app.drafted(e.key.slice(draft('').length), parse(e.oldValue), parse(e.newValue)) })
  const copy = async (text) => {
    try { await navigator.clipboard.writeText(text) } catch {
      // Without https a browser has only this old way.
      const x = Object.assign(document.createElement('textarea'), { value: text }), was = document.activeElement
      x.className = 'sr'; root.append(x); x.select(); document.execCommand('copy'); x.remove(); was?.focus()
    }
  }
  // The people and devices come from the hub as it is (team.html), and stands here like any other page.
  const team = async (el, form) => {
    try {
      const r = await fetch(form?.getAttribute('action') ?? '/team', { method: form ? 'POST' : 'GET', headers: { ...as, Accept: 'text/html', 'Baton-Part': '1' }, body: form && new URLSearchParams(new FormData(form)), signal: AbortSignal.timeout(20000) })
      const d = new DOMParser().parseFromString(await r.text(), 'text/html'), info = $('.info', d), box = $('.info', el)
      if (r.status === 401 || r.ok && !info) return away()
      if (!r.ok) throw Object.assign(new Error($('.sheet p', d)?.textContent || t('Something went wrong on the server.')), { status: r.status })
      for (const x of info.querySelectorAll('[data-user]')) x.replaceWith(app.face(x.dataset.user))
      box.replaceChildren(...info.children)
      const bells = $('#alerts', box), save = $('.btn', box), was = save.textContent; if (bells) bell(bells, told2)
      save.form.addEventListener('input', () => { save.disabled = false; save.textContent = was })
      if (form?.getAttribute('action') === '/team/me') { save.textContent = t('Saved'); setTimeout(() => { save.textContent = was }, 1600) }
    } catch (e) { if (!form && !e.status) throw e; why(e) }
  }
  root.addEventListener('submit', (e) => {
    const f = e.target, to = f.getAttribute('action') ?? ''
    if (to !== '/out' && !to.startsWith('/team/')) return
    e.preventDefault(); e.stopPropagation()
    if (to === '/out') return store((s) => s.getAll()).then(async (all) => {
      // Also what was written in another window of this browser
      const n = all?.filter((x) => x.me === at.me && !x.off).length ?? app.unsent.length
      if (!confirm(n ? t('Not sent yet: %d. Whoever signs out here loses that. Sign out?', n) : f.dataset.sure)) return
      ended = true
      for (const c of [forget(), store((s) => s.clear())]) await c
      try { Object.keys(localStorage).filter((k) => k === 'me' || k.startsWith('draft ')).forEach((k) => localStorage.removeItem(k)) } catch { /* nothing is kept */ }
      f.submit()
    })
    if (!f.dataset.sure || confirm(f.dataset.sure)) team(f.closest('.page'), f)
  })
  // The app on an iPhone's Home Screen shows a download as a page without a way back. So the file goes to the sheet
  // that also puts pictures into the album. That opens only right after a tap, and what took long to come needs another.
  const ready = new Map()
  const file = async (f, id, i) => {
    const link = (href) => Object.assign(document.createElement('a'), { href, download: f.n }).click(), key = id + '/' + i
    if (!(os === 'ios' && navigator.standalone && navigator.share)) {
      const b = !shell && f.pic && !f.local && pictures.has(id, i, f)
      return link(b ? URL.createObjectURL(b) : f.url)
    }
    try {
      const b = f.raw ?? ready.get(key) ?? (f.pic ? pictures.has(id, i, f) ?? await pictures.whole(id, i, f) : await aside(f.url, { signal: AbortSignal.timeout(120000) }).then((r) => { if (!r.ok) throw Object.assign(new Error(t('Something went wrong on the server.')), { status: r.status }); return r.blob() }))
      ready.clear(); ready.set(key, b)
      await navigator.share({ files: [new File([b], f.n, { type: f.pic ? b.type : types[/\.(\w+)$/.exec(f.n)?.[1].toLowerCase()] ?? b.type })] })
    } catch (e) {
      if (e.name === 'NotAllowedError') app.tip(t('It is here now. Tap once more to save it.')); else if (e.name !== 'AbortError') why(e)
    }
  }
  const types = { pdf: 'application/pdf', txt: 'text/plain', md: 'text/plain', csv: 'text/csv', json: 'application/json', zip: 'application/zip', mp4: 'video/mp4', mov: 'video/quicktime', mp3: 'audio/mpeg', docx: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document', xlsx: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', pptx: 'application/vnd.openxmlformats-officedocument.presentationml.presentation' }
  const links = { somebody: { open: true, shown: true }, computer: { user: at.me, use: 'computer' }, phone: { user: at.me, use: 'phone' } }
  const say = (...what) => { window.webkit?.messageHandlers?.baton?.postMessage(what); window.chrome?.webview?.postMessage(what) }
  let asked = ''
  const host = {
    os, me: at.me, t, shell, pictures, weighs, lang: at.lang || navigator.language, invites: true,
    now: () => Date.now() + skew, awake: () => document.visibilityState === 'visible' && (phone || shell || document.hasFocus()),
    id: () => 'n-' + Array.from(crypto.getRandomValues(new Uint8Array(10)), (x) => 'abcdefghijklmnopqrstuvwxyz234567'[x & 31]).join(''),
    hello, push, back: () => { mine = true; history.back() }, hide: () => say('hide'),
    count: (n, open) => { document.title = n ? `(${n}) Baton` : 'Baton'; navigator[n ? 'setAppBadge' : 'clearAppBadge']?.(n).catch(() => {}); say('count', n); unseen = open },
    keep: (c, { x, re, q }) => { try { if (x || re) localStorage.setItem(draft(c), JSON.stringify({ x, re, q })); else localStorage.removeItem(draft(c)) } catch { /* nothing is kept */ } }, kept: (c) => { try { return parse(localStorage.getItem(draft(c))) } catch { return null } },
    send: (m) => { own(m); if (!out.some((x) => x.id === m.id)) out.push(m); keep(m).then(() => prepare(m)); flush() },
    drop: (id) => {
      const m = out.find((m) => m.id === id)
      if (m) {
        // It may have arrived, or another window is about to send it. What is on its way now is not waited for
        m.off = true; keep(m, { off: true }); flush(); if (busy.has(m.c)) ask('/api/unsay', { id }).catch(() => {})
        return
      }
      store((s) => s.delete(id))
    },
    unsay: (m) => {
      const x = out.find((x) => x.id === m.id) ?? { ...m }; Object.assign(x, { off: true, sent: true }) // the answer to sending it may still be on its way
      if (!out.includes(x)) out.push(x); keep(x, { off: true }); flush()
    },
    seen: (c, ids) => { const all = seen.get(c) ?? new Set(); seen.set(c, all); ids.forEach((id) => { all.add(id); saw.add(id) }); look(); remember(); tidy(unseen.filter((id) => id !== c)) },
    // Until it is certain what is new, nothing is asked for twice
    joined: () => at.tab ? null : new Promise((yes) => joining.push(yes)),
    older: async (id, before, to) => { const d = took(await ask('/api/chat?' + new URLSearchParams({ id, before: before ?? '', to: to ?? '' }))); remember(); return d },
    files: async (id) => (await ask('/api/files?' + new URLSearchParams({ id }))).msgs,
    find: async (q) => { asked = q; await new Promise((yes) => setTimeout(yes, 140)); return asked === q ? (await ask('/api/find?' + new URLSearchParams({ q }))).msgs : [] },
    who: async (id) => (await ask('/api/who?' + new URLSearchParams({ id }))).who,
    faces: async () => (await ask('/api/face')).taken, wear: (n) => ask('/api/face', { n }),
    link: (kind, room) => ask('/api/invites', { ...links[kind], room }),
    // Until now an invite was only looked at, and nobody else sees it in the list
    share: async (l) => { ask('/api/invites/given', { link: l.link }).catch(() => {}); if (phone && navigator.share) try { return void await navigator.share({ url: l.link }) } catch (e) { if (e.name === 'AbortError') return } await copy(l.link); return 'copied' },
    copy, file,
    text: (f) => ask(f.url + '?text'),
    project: async (name, who) => { const d = await ask('/api/project', { name, who }); app.take(took({ chats: d.chats })); return d.id },
    added: async (id, who) => app.take(took({ chats: (await ask('/api/project/add', { id, who })).chats })),
    quit: async (id, name) => { if (!confirm(t('Leave “%s”? You no longer see what is written there, and come back only when somebody adds you.', name))) return; await ask('/api/project/leave', { id }); app.take({ gone: [id] }) },
    home: () => history.go(-deep),
    // On a phone, and in the app on a computer, there is nothing to connect here
    start: phone || shell ? null : () => { location.href = '/start?more=' + at.computers }, about: team,
  }

  // ---- Start
  if (shell) addEventListener('contextmenu', (e) => { if (!e.target.closest('input,textarea') && getSelection().isCollapsed) e.preventDefault() }) // it says “Reload”
  app = window.baton = Object.assign(Baton(root, host), { open })
  if (!old) app.take(took(at.news))
  else {
    // What was kept last is newer than the page. That there is no connection is said only when it is certain.
    const d = await shelf('talks', (s) => s.get('last'))
    app.take(d?.me === at.me ? d : took(at.news))
    const [, kind, id] = /^\/([cm])\/(.+)/.exec(location.pathname) ?? [], what = id && decodeURIComponent(id)
    at.open = kind === 'c' && app.has(what) ? { c: what } : kind === 'm' && app.msg(what) ? { c: app.msg(what).c, m: what } : location.pathname === '/team' ? { p: 'team' } : {}
    if (what && !at.open.c) goal = { what: { [kind]: what }, path: location.pathname, at: performance.now() }
    at.tab = ''
  }
  const again2 = history.state?.n === 1 && history.state.kind === 'c' && at.open.c === history.state.arg // loaded once more: the list lies under it already
  // So it does under any other page, which is not there any more
  if (history.state?.n && !again2) await new Promise((yes) => { then = yes; history.go(-history.state.n); setTimeout(() => { then = null; yes() }, 1000) })
  if (location.pathname !== '/' && !again2) history.replaceState(null, '', '/')
  if (at.open.p) { app.go(at.open.p, undefined, { still: true }); push(at.open.p) }
  if (at.open.c) { app.go('c', at.open.c, { m: at.open.m, still: true }); if (again2) deep = 1; else push('c', at.open.c) }
  adopt()
  // Whoever was here before leaves nothing, also not in another window
  try { localStorage.setItem('me', at.me); addEventListener('storage', (e) => { if (e.key === 'me' && e.newValue !== at.me) away() }); Object.keys(localStorage).filter((k) => k.startsWith('draft ') && !k.startsWith(draft(''))).forEach((k) => localStorage.removeItem(k)) } catch { /* nothing is kept */ }
  // It is opened without a connection some day, perhaps the next time
  if (keeps && !old && 'serviceWorker' in navigator) { remember(true); caches.match('/', { cacheName: 'baton-kept' }).then((r) => r || shelve()).catch(() => {}) }
  listen(); if (at.tab) app.ready(); tidy(); if (able) told2()
  if (!phone && document.activeElement === document.body) $('.home', root).focus({ preventScroll: true }) // so that the keys work from the start
  for (const e of ['visibilitychange', 'focus']) (e === 'focus' ? window : document).addEventListener(e, () => { if (host.awake()) { app.see(); alive(); if (!at.tab) { trying = 1000; listen() } } })
  // A window that opens gives the keyboard to the first field there is. It belongs to the conversation, or to nobody.
  if (shell) addEventListener('focus', () => setTimeout(() => { const f = root.querySelector('.say textarea'), on = document.activeElement; if (f) { if (on === document.body || on?.type === 'search') f.focus() } else if (on?.type === 'search' && !on.value) on.blur() }))
  // Safari lays its keyboard over the page. An app on the Home Screen may also say that the window is smaller
  // then, so what counts is how much of it was seen before.
  const seenPart = window.visualViewport
  if (os === 'ios' && seenPart) {
    let wide = innerWidth, most = Math.max(innerHeight, seenPart.height)
    const fit = () => {
      if (seenPart.scale > 1.01) return // somebody looks at it from closer
      // Turned with the keyboard open: how much there is without it shows once it is closed
      if (wide !== innerWidth) { wide = innerWidth; most = root.classList.contains('typing') ? seenPart.height + 121 : 0 }
      most = Math.max(most, seenPart.height)
      root.style.setProperty('--tall', seenPart.height + 'px'); root.classList.toggle('typing', most - seenPart.height > 120 && !!document.activeElement?.matches('input,textarea')); scrollTo(0, 0)
    }
    seenPart.addEventListener('resize', fit); seenPart.addEventListener('scroll', fit)
  }
})()

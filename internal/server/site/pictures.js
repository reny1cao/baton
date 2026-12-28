// The pictures in the conversations. First there is the tiny one that came with the message,
// then a small one, and whoever opens it gets it as it was sent. What breaks off goes on where
// it stopped, again and again, and what was here once stays on the device.
'use strict'
const Pictures = ({ get, away, icon, t }) => {
  const blank = 'data:image/svg+xml,%3Csvg xmlns="http://www.w3.org/2000/svg"/%3E', most = 100 << 20 // so much is kept of them
  const all = new Map(), queue = []
  let running = 0, down = false
  const wait = (n) => Math.min(1000 * 1.7 ** n, 30000)

  // ---- What is kept on the device, with a list of what it is, by age
  const listed = (f) => shelf('pictures', (s) => { const r = s.get('list'); r.onsuccess = () => { const l = r.result ?? {}; f(s, l); s.put(l, 'list') }; return r })
  const lay = async (key, blob) => {
    const data = await blob.arrayBuffer().catch(() => null)
    if (!data || data.byteLength > most / 4) return
    return listed((s, l) => {
      s.put({ data, type: blob.type }, key); l[key] = [Date.now(), data.byteLength]
      let sum = Object.values(l).reduce((n, x) => n + x[1], 0)
      for (const [k, x] of Object.entries(l).sort((a, b) => a[1][0] - b[1][0])) { if (sum <= most) break; s.delete(k); delete l[k]; sum -= x[1] }
    })
  }

  // ---- Where one stands
  const paint = (p) => p.on.forEach((i) => { if (i.isConnected) draw(i); else p.on.delete(i) })
  function draw(i) {
    const { small, full, f } = i.pic, url = f.local ?? full?.url ?? small.url, p = full && !full.url ? full : small, state = url && p.url || f.local ? '' : p.state, box = i.parentNode, was = $('.st', box)
    const src = url ?? f.tiny ?? blank
    if (i.getAttribute('src') !== src) i.src = src
    i.toggleAttribute('data-wait', !url)
    if ((was?.dataset.state ?? '') === (state ?? '')) return
    was?.remove()
    if (!state) return
    const e = document.createElement('span'); e.className = 'st'; e.dataset.state = state
    if (state === 'lost') { e.dataset.a = 'load'; e.setAttribute('role', 'button'); e.setAttribute('aria-label', t('It did not load. Try again')); e.title = t('It did not load. Try again'); e.innerHTML = icon }
    box.append(e)
  }
  const tell = (p, state) => { p.state = state; paint(p) }

  // ---- How one gets here
  const step = () => {
    while (running < 3 && queue.length) {
      // First what somebody looks at
      const seen = (p) => [...p.on].some((i) => { const r = i.getBoundingClientRect(); return i.isConnected && r.bottom > 0 && r.top < innerHeight })
      const at = queue.findLastIndex?.(seen) ?? -1, [p] = queue.splice(at < 0 ? queue.length - 1 : at, 1)
      running++; load(p).finally(() => { running--; step() })
    }
  }
  const want = async (p) => {
    if (p.url || p.asked) return
    p.asked = true
    const had = await shelf('pictures', (s) => s.get(p.key))
    if (had) return done(p, new Blob([had.data], { type: had.type }))
    tell(p, 'busy'); queue.push(p); step()
  }
  const done = (p, blob) => {
    p.parts = null; p.tries = 0; p.url = URL.createObjectURL(blob); p.blob = blob
    // One as large as it was sent takes much memory, and is here again at once
    if (p.whole) for (const x of all.values()) if (x !== p && x.whole && x.url && ![...x.on].some((i) => i.isConnected)) { URL.revokeObjectURL(x.url); x.url = x.blob = null; x.asked = false }
    tell(p, ''); p.then?.splice(0).forEach((f) => f(blob))
  }
  async function load(p) {
    const stop = p.stop = new AbortController()
    let quiet, soon, more = 0
    const heard = () => { p.heard = performance.now(); clearTimeout(quiet); clearTimeout(soon); soon = setTimeout(() => down && tell(p, 'lost'), 4000); quiet = setTimeout(() => stop.abort(), 12000); if (p.state === 'lost' && p.size) tell(p, 'busy') }
    heard()
    try {
      p.parts ??= []; p.size ??= 0
      const r = await get(p.path, { cache: 'no-store', priority: 'low', signal: stop.signal, headers: p.size && p.tag ? { Range: `bytes=${p.size}-`, 'If-Range': p.tag } : {} })
      heard()
      if (r.status === 401) return away()
      if (r.status === 416) { p.parts = null; p.size = 0; throw new Error() }
      if (!r.ok) throw Object.assign(new Error(), { status: r.status })
      if (r.status !== 206) { p.parts = []; p.size = 0 }
      p.tag = r.headers.get('ETag')
      const type = r.headers.get('Content-Type')
      for (const from = r.body.getReader(); ;) {
        const { done, value } = await from.read(); heard()
        if (done) break
        p.parts.push(value); p.size += value.length; if ((more += value.length) > 2000) p.tries = 0
      }
      const blob = new Blob(p.parts, { type }); p.size = 0
      done(p, blob); lay(p.key, blob)
    } catch (e) {
      p.stop = null
      // Taken back, or not theirs any more
      if (e.status && e.status < 500 && e.status !== 429) return tell(p, 'lost')
      p.tries = (p.tries ?? 0) + 1
      if (p.tries > 1 || navigator.onLine === false) tell(p, 'lost')
      clearTimeout(p.timer); p.timer = setTimeout(again, wait(p.tries), p)
    } finally { clearTimeout(quiet); clearTimeout(soon); p.stop = null }
  }
  const again = (p) => {
    clearTimeout(p.timer); p.timer = 0
    // Nobody has it before them any more. It is asked for once more when somebody does.
    if (![...p.on].some((i) => i.isConnected) && !p.then?.length) { p.asked = false; return }
    if (!p.url && !p.stop && !queue.includes(p)) { queue.push(p); step() }
  }
  const near = new IntersectionObserver((l) => l.forEach((e) => { if (e.isIntersecting) { near.unobserve(e.target); want(e.target.pic.small) } }), { rootMargin: '800px 0px', scrollMargin: '800px 0px' })
  const one = (key, path, whole) => { let p = all.get(key); if (!p) all.set(key, p = { key, path, whole, on: new Set(), state: '' }); return p }
  // So little is not made smaller (pictures.go)
  const both = (id, n, f) => { const small = one(`${id}/${n}`, f.url.replace('?look', '?small')); return [small, f.s <= 100 << 10 ? small : one(`${id}/${n}/full`, f.url, true)] }

  return {
    // i is an <img>, for the nth file f of the message with this id
    show(i, id, n, f, whole) {
      const [small, full] = both(id, n, f)
      i.pic = { f, small, full: whole && full !== small ? full : null }
      if (f.w) i.style.aspectRatio = `${f.w}/${f.h}`
      small.on.add(i); i.pic.full?.on.add(i); draw(i)
      if (f.local) return
      if (whole) { want(small); want(full) } else near.observe(i)
    },
    load(i) { for (const p of [i.pic.small, i.pic.full]) if (p && !p.url) { p.tries = 0; tell(p, 'busy'); if (p.stop && performance.now() - p.heard > 3000) p.stop.abort(); else if (p.asked) again(p); else want(p) } },
    // The picture as it was sent
    whole: (id, n, f) => new Promise((yes) => { const p = both(id, n, f)[1]; if (p.blob) return yes(p.blob); (p.then ??= []).push(yes); p.tries = 0; if (p.asked) again(p); else want(p) }),
    has: (id, n, f) => both(id, n, f)[1].blob,
    // There is a connection again
    hurry() { down = false; for (const p of all.values()) if (p.timer) { p.tries = 0; again(p) } else if (p.stop && performance.now() - p.heard > 3000) { p.tries = 0; p.stop.abort() } },
    // There is none. It goes on trying, and that can be seen.
    lost() { down = true; for (const p of all.values()) if (p.stop && performance.now() - p.heard > 4000) tell(p, 'lost') },
    // What was sent from here is here
    keep: async (id, n, small, full) => { if (small) await lay(`${id}/${n}`, small); if (full) await lay(`${id}/${n}/full`, full) },
    drop: (ids) => listed((s, l) => { for (const k in l) if (ids.includes(k.split('/')[0])) { s.delete(k); delete l[k] } }),
  }
}

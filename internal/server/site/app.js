// The conversations, the same program on every device. It draws what it is given
// and says what the person did; the host brings the messages and carries them
// away (site.js on a real page). It never works out by itself what was sent,
// arrived or was seen.
'use strict'
const Baton = (root, host) => {
  const { os, me, t } = host, phone = os === 'ios' || os === 'android', iphone = os === 'ios' && Math.min(screen.width, screen.height) < 600 // not an iPad
  const people = {}, chats = new Map(), msgs = new Map(), log = new Map(), found = new Map(), write = {}
  let stack = [], off = false, wide = false, mark = null, pin = true, put = null, wrote = 0, typedAt = -1e9

  // ---- Small things
  const esc = (s) => String(s ?? '').replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c])
  const $ = (s, at = root) => at.querySelector(s), all = (s, at = root) => [...at.querySelectorAll(s)]
  const make = (h) => { const x = document.createElement('template'); x.innerHTML = h; return x.content.firstElementChild }
  const line = (d) => `<svg class="i" viewBox="0 0 24 24" aria-hidden="true">${d}</svg>`
  // Lucide, see lucide-license.txt
  const icon = {
    back: line('<path d="m15 18-6-6 6-6"/>'), find: line('<path d="m21 21-4.340-4.340"/><circle cx="11" cy="11" r="8"/>'), more: line('<circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/><circle cx="5" cy="12" r="1"/>'),
    add: line('<path d="M5 12h14M12 5v14"/>'), send: line('<path d="m5 12 7-7 7 7M12 19V5"/>'), down: line('<path d="m6 9 6 6 6-6"/>'), x: line('<path d="M18 6 6 18M6 6l12 12"/>'),
    copy: line('<rect width="14" height="14" x="8" y="8" rx="2"/><path d="M4 16c-1.100 0-2-.9-2-2V4c0-1.100.9-2 2-2h10c1.100 0 2 .9 2 2"/>'), reply: line('<path d="M20 18v-2a4 4 0 0 0-4-4H4"/><path d="m9 17-5-5 5-5"/>'),
    undo: line('<path d="M3 12a9 9 0 1 0 9-9 9.750 9.750 0 0 0-6.740 2.740L3 8"/><path d="M3 3v5h5"/>'), eye: line('<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.750 10.750 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.750 10.750 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>'),
    bad: line('<circle cx="12" cy="12" r="10"/><path d="M12 8v4M12 16h.01"/>'), group: line('<path d="M12 10v6M9 13h6"/><path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.900a2 2 0 0 1-1.690-.9L9.600 3.900A2 2 0 0 0 7.930 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>'),
    invite: line('<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M19 8v6M22 11h-6"/>'), phone: line('<rect x="6" y="2" width="12" height="20" rx="2"/><path d="M12 18h.01"/>'), desk: line('<rect width="20" height="14" x="2" y="3" rx="2"/><path d="M8 21h8M12 17v4"/>'),
    save: line('<path d="M12 3v12M7 10l5 5 5-5M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/>'), share: line('<path d="M12 2v13M16 6l-4-4-4 4"/><path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/>'), off: line('<path d="M12 20h.01M8.500 16.429a5 5 0 0 1 7 0M5 12.859a10 10 0 0 1 5.170-2.690M19 12.859a10 10 0 0 0-2.007-1.523M2 8.820a15 15 0 0 1 4.177-2.643M22 8.820a15 15 0 0 0-11.288-3.764M2 2l20 20"/>'),
    doc: line('<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4M9 13h6M9 17h6"/>'),
    team: line('<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2M16 3.128a4 4 0 0 1 0 7.744M22 21v-2a4 4 0 0 0-3-3.870"/><circle cx="9" cy="7" r="4"/>'),
    star: line('<path d="M12 2.500c.8 5.400 4.100 8.700 9.500 9.500-5.400.8-8.700 4.100-9.500 9.500-.8-5.400-4.100-8.700-9.500-9.500 5.400-.8 8.700-4.100 9.500-9.500Z"/>'),
  }
  if (os === 'android') Object.assign(icon, { back: line('<path d="m12 19-7-7 7-7M19 12H5"/>'), more: line('<circle cx="12" cy="12" r="1"/><circle cx="12" cy="5" r="1"/><circle cx="12" cy="19" r="1"/>'), share: line('<circle cx="18" cy="5" r="3"/><circle cx="6" cy="12" r="3"/><circle cx="18" cy="19" r="3"/><path d="m8.590 13.510 6.830 3.980M15.410 6.510l-6.820 3.980"/>') })
  const tick = {
    wait: '<svg class="tk wait" viewBox="0 0 12 12" aria-hidden="true"><circle cx="6" cy="6" r="5"/><path d="M6 3.200V6l1.800 1.200"/></svg>',
    one: '<svg class="tk o" viewBox="0 0 17 11" aria-hidden="true"><path d="M4 6.200 7.200 9.400 14 1.700"/></svg>',
    two: '<svg class="tk" viewBox="0 0 17 11" aria-hidden="true"><path d="M1 6.200 4.200 9.400 11 1.700M8.200 9l.4.4 6.800-7.700"/></svg>',
  }
  tick.seen = tick.two.replace('tk"', 'tk seen"')
  // ---- Faces. Everybody is a shape that comes up from below and looks at you. Their number says which, the same for everyone who looks:
  // the first 24 differ in shape, any 12 in a row in colour, and only the 289th looks like somebody else.
  const shapes = [ // the outline in a box of 100, the middle of the eyes, and where the eyes go when this one leans in front of others
    ['M24 400V64C24 34 44 20 70 20S114 34 114 62V400z', 66, 58],
    ['M-300 400V60H-20L2 60L28 16L54 50L78 28L122 66H400V400z', 36, 70, 48, 62],
    ['M-300 400V52H-20A19 19 0 0 1 14 44A26 26 0 0 1 60 30A15 15 0 0 1 88 36A16 16 0 0 1 118 48H400V400z', 56, 68, 52, 60],
    ['M-300 400V60H-20C-6 18 34 12 54 40C70 62 92 62 120 38H400V400z', 30, 58],
    ['M-300 400V28H18V46H36V28H64V46H82V28H400V400z', 50, 68, 30, 62],
    ['M-300 400V4H-20L120 62H400V400z', 36, 58],
    ['M30 12H70L94 50V400H6V50z', 50, 54],
    ['M14 400V16C70 16 104 52 104 104V400z', 48, 62],
    ['M-300 400V70H14V48H40V26H400V400z', 66, 58, 68, 56],
    ['M-300 400V8H-20C4 8 18 48 50 48S96 8 120 8H400V400z', 50, 72, 16, 64],
    ['M36 400L6 34L92 14L76 400z', 52, 52, 56, 46],
    ['M58 18A46 46 0 0 1 104 64V400H12V64A46 46 0 0 1 58 18z', 48, 54],
    ['M6 400V26A8 8 0 0 1 14 18H56A8 8 0 0 1 64 26V62H92A8 8 0 0 1 100 70V400z', 35, 56],
    ['M-300 400V60H-20C-6 24 26 6 56 12C80 17 90 34 84 46C78 38 66 36 60 44C54 54 64 64 84 64H400V400z', 32, 54, 30, 46],
    ['M-300 400V76H-20C26 74 52 48 54 8C88 18 106 46 106 84V400z', 68, 62],
    ['M10 400V62C10 30 36 12 92 12V400z', 54, 56, 58, 46],
    ['M12 400V34A20 20 0 0 1 32 14H72A20 20 0 0 1 92 34V400z', 52, 46],
    ['M-300 400V46H-20L-4 28L12 46L28 28L44 46L60 28L76 46L92 28L108 46H400V400z', 46, 68, 42, 66],
    ['M-90 400L34 12H98L44 170V400z', 44, 58, 58, 34],
    ['M4 400V12H36C38 48 60 62 120 64H400V400z', 38, 74, 72, 82],
    ['M-2 400V50C-2 28 14 14 34 14S66 28 68 48C72 38 80 34 88 34C102 34 110 44 110 60V400z', 36, 52],
    ['M8 400V16H52A34 34 0 0 0 92 54V400z', 44, 64, 42, 66],
    ['M-300 400V56H-20L24 22V56L68 22V56L112 22V400z', 50, 78, 44, 74],
    ['M-300 400V14H-20L50 58L120 14H400V400z', 50, 78, 20, 72],
  ]
  const colours = [ // what is behind, the shape, the eyes, and which colour the name has
    ['#ffc93f', '#2d5be0', '#fff1dc', 0], ['#1d1a50', '#93e2bd', '#1d1a50', 2], ['#6d1f57', '#ffafc5', '#6d1f57', 5], ['#3a1c94', '#b9a2ff', '#3a1c94', 1],
    ['#ff7a2e', '#128a96', '#fff1dc', 3], ['#ffafc5', '#e2422b', '#fff1dc', 6], ['#e2422b', '#ffc93f', '#6d1f57', 4], ['#1d1a50', '#ff7a2e', '#1d1a50', 6],
    ['#93cbff', '#1d1a50', '#93cbff', 1], ['#ffc93f', '#1c8557', '#fff1dc', 2], ['#93cbff', '#6d1f57', '#ffafc5', 5], ['#2d5be0', '#fff1dc', '#1d1a50', 0],
  ]
  const grey = ['#c9ccd3', '#7b818d', '#fff', 7], skies = ['#ff7a2e', '#b9a2ff', '#93e2bd', '#ffc93f', '#93cbff', '#ffafc5', '#0d5563']
  const hue = (h) => (h + 5 * (h / 12 | 0) + (h / 144 | 0)) % 12
  const who = (h) => ({ s: shapes[h % 24] ?? shapes[0], c: colours[hue(h)] ?? grey }) // no number: not here any more
  const eyes = (x, y, c, k = 1) => [-13, 13].map((d) => `<rect x="${x + (d - 5.2) * k}" y="${y - 11.5 * k}" width="${10.4 * k}" height="${23 * k}" rx="${5.2 * k}" fill="${c}"/>`).join('')
  const body = ({ s, c }) => `<path fill="${c[1]}" d="${s[0]}"/>`, sky = (c) => `<path fill="${c}" d="M0 0h100v100H0z"/>`
  const one = (p) => sky(p.c[0]) + body(p) + eyes(p.s[1], p.s[2], p.c[2])
  const light = (c) => [1, 3, 5].map((i) => parseInt(c.slice(i, i + 2), 16)), apart = (a, b) => { const x = light(a), y = light(b), d = x.map((v, i) => v - y[i]); return Math.abs(d[0] * .3 + d[1] * .59 + d[2] * .11) + Math.hypot(...d) * .35 }
  // A group is up to three of its people, close together, under a sky of its own. Whoever stands behind differs too, so that two groups of the same people look different.
  const places = { 1: [[50, 56, 1]], 2: [[66, 45, .74, .95], [30, 77, .62, .88, -50, 63]], 3: [[52, 44, .68, .82, 13, 90], [24, 78, .49, .66, -50, 50], [74, 82, .49, .66, 50, 150]] }
  const crowd = (all, g) => {
    const near = (p, l) => l.some((q) => apart(p.c[1], q.c[1]) < 32), l = []
    for (const again of [false, true]) for (const p of all) if (l.length < 3 && !l.includes(p) && (again || !near(p, l))) l.push(p)
    if (!l.length) return sky(grey[0])
    l.unshift(...l.splice(g % l.length, 1))
    const free = skies.map((c) => [c, Math.min(...l.map((p) => apart(c, p.c[1])))]), good = free.filter((x) => x[1] > 62), over = (good.length ? good : free.sort((a, b) => b[1] - a[1]).slice(0, 1))
    const above = over[(g % l.length + (g / l.length | 0)) % over.length][0]
    const drawn = l.map((p, i) => {
      const [x, y, k, e = 1, from = -50, to = 150] = places[l.length][i], [, ex, ey, fx = ex, fy = ey] = p.s, [ax, ay] = i ? [fx, fy] : [ex, ey]
      return [`<svg x="${from}" y="-50" width="${to - from}" height="200" viewBox="${from} -50 ${to - from} 200"><g transform="translate(${x - ax * k} ${y - ay * k}) scale(${k})"${i && near(p, l.slice(0, i)) ? ` stroke="${above}" stroke-width="${5 / k}" paint-order="stroke"` : ''}>${body(p)}</g></svg>`, eyes(x, y, p.c[2], e)]
    })
    return sky(above) + drawn.map((d) => d[0]).join('') + drawn.map((d) => d[1]).join('')
  }
  const seen = new Map() // drawn once, shown often
  const face = (o) => {
    const group = o.k === 'group', key = group ? [o.h, ...o.who.map((u) => people[u]?.h)].join() : o.h
    if (!seen.has(key)) seen.set(key, `<svg viewBox="0 0 100 100" aria-hidden="true">${group ? crowd(o.who.map((u) => who(people[u]?.h)), o.h) : one(who(o.h))}</svg>`)
    return `<span class="av ${group ? 'g' : ''}">${seen.get(key)}</span>`
  }
  const tone = (u) => 'c' + who(people[u]?.h).c[3]

  // ---- Times
  const day = (at) => new Date(at).setHours(0, 0, 0, 0), ago = (at) => Math.round((day(host.now()) - day(at)) / 864e5)
  const fmt = (o) => { const f = new Intl.DateTimeFormat(host.lang, o); return (at) => f.format(at) }
  const clock = fmt({ hour: 'numeric', minute: '2-digit', hourCycle: host.lang.startsWith('zh') ? 'h23' : undefined }), weekday = fmt({ weekday: 'long' }), date = fmt({ month: 'long', day: 'numeric' }), whole = fmt({ year: 'numeric', month: 'long', day: 'numeric' }), short = fmt({ month: 'numeric', day: 'numeric' }), shorter = fmt({ year: '2-digit', month: 'numeric', day: 'numeric' })
  const sameYear = (at) => new Date(at).getFullYear() === new Date(host.now()).getFullYear()
  const dayName = (at, small) => { const n = ago(at); return n < 1 ? t('Today') : n === 1 ? t('Yesterday') : n < 7 ? weekday(at) : sameYear(at) ? (small ? short : date)(at) : (small ? shorter : whole)(at) }
  const when = (at) => ago(at) < 1 ? clock(at) : dayName(at, true)

  // ---- What is known
  const get = (id) => msgs.get(id) ?? found.get(id), nm = (u) => people[u]?.n ?? u
  const mine = (m) => m.f === me
  const name = (m) => m.f === me ? (m.ai ? t('My AI') : t('You')) : m.ai ? t('%s’s AI', people[m.f]?.n ?? m.n ?? m.f) : people[m.f]?.n ?? m.n ?? m.f
  // A message in one line. What an AI wrote has signs in it that are not meant to be read.
  const bare = (h) => { const x = document.createElement('template'); x.innerHTML = h.replace(/<\/(p|li|h\d|pre|td|blockquote)>|<br>/g, '$& '); return x.content.textContent }
  const flat = (m) => {
    if (m.gone) return mine(m) ? t('You unsent a message') : t('%s unsent a message', name(m))
    if (m.title) return m.title
    const x = (m.h ? bare(m.h) : m.ai ? (m.x ?? '').replace(/\*\*|`|^[#>]+ /gm, '') : m.x ?? '').replace(/\s+/g, ' ').trim(), f = m.files?.[0]
    return f ? `${f.pic ? t('[Photo]') : `[${t('File')}]`} ${x || (f.pic ? '' : f.n)}`.trim() : x
  }
  // A browser puts a gap between Chinese and a sign, also in a name that is called
  const tight = (h) => h.replace(/@(?=[\u2e80-\u9fff])/g, '@\u2060')
  const of = (c) => (log.get(c) ?? []).map((id) => msgs.get(id))
  const last = (c) => of(c.id).at(-1), at = (c) => last(c)?.t ?? c.t ?? 0
  const state = (m) => m.fail ? 'fail' : m.wait ? 'wait' : m.of && m.seen >= m.of ? 'seen' : m.of && m.got >= m.of ? 'two' : 'one'
  const said = { fail: 'Not sent', wait: 'Not sent yet', seen: 'Seen', two: 'Delivered', one: 'Sent' }
  const ticks = (m) => { const s = state(m); return s === 'fail' ? '<span class="tks"></span>' : `<span class="tks" role="img" aria-label="${t(said[s])}" title="${t(said[s])}">${tick[s]}</span>` }
  // In a group only what names this person makes a sound, as when a group is muted
  const loud = (c) => c.k !== 'group' || !!c.hits?.length
  const count = () => [...chats.values()].reduce((n, c) => n + (loud(c) ? c.nw.length : 0), 0)

  // ---- Drawing: only what changed is replaced, so that nothing jumps
  function patch(box, items) {
    const had = new Map([...box.children].map((e) => [e.dataset.k, e]))
    let next = box.firstElementChild
    for (const [k, h, inner, tk] of items) {
      let e = had.get(k)
      if (!e || e.was !== h) {
        const n = make(h), held = e?.contains(document.activeElement) && document.activeElement.dataset.a
        n.dataset.k = k; n.was = h
        if (e) { if (inner) n.replaceChildren(...e.children); e.replaceWith(n); if (next === e) next = n; if (held) $(`[data-a="${held}"]`, n)?.focus() }
        e = n
      }
      // How far a message got changes while it still arrives on the page, and does not disturb it
      if (tk !== undefined && e.tk !== tk) $('.tks', e).outerHTML = e.tk = tk
      had.delete(k)
      if (e === next) next = next.nextElementSibling; else box.insertBefore(e, next)
      if (inner) patch(e, inner)
    }
    had.forEach((e) => e.remove())
  }

  const calm = () => matchMedia('(prefers-reduced-motion:reduce)').matches
  // That there is no connection, and whether that is the network here or the server
  const why = () => navigator.onLine === false ? t('No network') : t('Can’t reach the server')
  const cut = (net) => { if (!net) return; net.hidden = !off; if (off) $('span', net).textContent = why() }

  // ---- The list
  const row = (c) => {
    const m = last(c), d = (write[c.id] ??= host.kept?.(c.id) ?? {}).x?.trim(), on = wide && stack.some((p) => p.kind === 'c' && p.arg === c.id)
    const text = (c.named?.length ? `<em>${t('[@You]')}</em> ` : '') + (d ? `<em>${t('[Draft]')}</em> ${esc(d.replace(/\s+/g, ' '))}` : !m ? '' : (mine(m) && !m.gone ? (m.fail ? `<em>${t('[Not sent]')}</em> ` : tick[state(m)]) : '') + (!m.gone && (mine(m) ? m.ai : c.k === 'group') ? esc(name(m)) + t(': ') : '') + tight(esc(m.at?.includes(me) ? flat(m).replace('@' + nm(me), '').trim() : flat(m))))
    return `<button class="row ${c.nw.length && loud(c) ? 'new' : ''} ${on ? 'on' : ''}" data-a="open" data-id="${esc(c.id)}">${face(c)}<span class="in"><span class="a"><b class="cut">${esc(c.n)}</b>${m ? `<time>${when(m.t)}</time>` : ''}</span><span class="z"><span class="pv cut">${text}</span>${c.nw.length ? `<span class="n ${loud(c) ? '' : 'calm'}" aria-label="${t('%d unread', c.nw.length)}">${c.nw.length > 99 ? '99+' : c.nw.length}</span>` : ''}</span></span></button>`
  }
  const hello = () => { const h = host.hello?.(); return h ? `<div class="card"><span>${esc(h.text)}</span><button class="ib" data-a="later" aria-label="${t('Not now')}" title="${t('Not now')}">${icon.x}</button><button class="btn" data-a="hello">${esc(h.button)}</button></div>` : '' }
  function list() {
    const box = $('.home .rows'); if (!box) return
    const q = $('.home input')?.value.trim(), net = $('.home .net')
    const cs = [...chats.values()].sort((a, b) => at(b) - at(a))
    cut(net)
    host.count?.(count(), cs.filter((c) => c.nw.length).map((c) => c.id))
    // In a conversation, that somebody wrote in another one
    const c = cur(), there = $('.log .cnt'), n = count() - (c && loud(c) ? c.nw.length : 0); if (there) there.textContent = n > 99 ? '99+' : n || ''
    if (q) return again?.()
    const before = phone ? null : new Map(all('.row', box).map((e) => [e.dataset.id, e.offsetTop]))
    if (iphone) $('.home .find').hidden = !cs.length // nothing to find
    const h = hello(), alone = !cs.some((c) => c.k === 'person')
    patch(box, [...(h ? [['hello', h]] : []), ...cs.map((c) => [c.id, row(c)]), ...(alone ? [['alone', `<div class="none part"><b>${t('It’s only you here so far')}</b><span>${t('Once a colleague joins, you can write to each other and hand work over here.')}</span>${host.invites === false ? '' : `<button class="btn" data-a="page" data-id="invite">${t('Invite someone')}</button>`}</div>`]] : [])])
    before?.forEach((y, id) => { const e = all('.row', box).find((e) => e.dataset.id === id), d = y - e?.offsetTop; if (d && !calm()) e.animate?.([{ transform: `translateY(${d}px)` }, { transform: 'none' }], { duration: 220, easing: 'cubic-bezier(.2,0,0,1)' }) })
  }
  const home = () => {
    const clear = `<button class="ib ${iphone ? 'glass' : ''}" data-a="clear" aria-label="${t('Clear')}" hidden>${icon.x}</button>`, find = `<div class="find ${iphone ? 'glass' : ''}"><label>${icon.find}<input type="search" placeholder="${t('Search')}" aria-label="${t('Search')}" enterkeyhint="search" autocomplete="off">${iphone ? '' : clear}</label></div>`, more = `<button class="ib ${os === 'ios' ? 'glass' : ''}" data-a="more" aria-label="${t('More')}" aria-haspopup="menu">${icon.more}</button>`, net = `<p class="net" role="status" hidden>${icon.off}<span></span></p>`
    // On an iPhone nothing stands above the conversations, and what one presses lies where the thumb is
    if (iphone) return `<section class="page home" aria-label="Baton"><h1 class="sr">Baton</h1><div class="edge"></div><div class="scroll"><div class="rows"></div></div><footer class="dock">${net}${find}${more}${clear}</footer></section>`
    return `<section class="page home" aria-label="Baton"><header class="bar top">${phone ? `<h1>Baton</h1>${more}` : find + more}</header>${phone ? '' : net}<div class="scroll">${phone ? `${os === 'ios' ? '<h1 class="big">Baton</h1>' : ''}${find}${net}` : ''}<div class="rows"></div></div></section>`
  }

  // ---- Search
  const marked = (s, q) => {
    const i = s.toLowerCase().indexOf(q.toLowerCase()), whole = /[\p{Script=Latin}\d]/u
    // What stands before it is cut where a word begins
    let lead = i > 12 ? [...s.slice(0, i)].slice(-8).join('') : ''
    if (lead && whole.test(s[i - lead.length - 1])) lead = lead.replace(/^[\p{Script=Latin}\d]+/u, '')
    return i < 0 ? esc(s) : (i > 12 ? '…' + esc(lead) : esc(s.slice(0, i))) + `<mark>${esc(s.slice(i, i + q.length))}</mark>` + esc(s.slice(i + q.length))
  }
  let asked = 0, again = null, from = null, writing = false
  // On an iPhone the way out of the search takes the place of what one does not need meanwhile
  const seeking = () => { const i = $('.home input'), x = $('.home [data-a=clear]'), on = !!i.value || iphone && [i, x].includes(document.activeElement); x.hidden = !on; if (iphone) $('.home [data-a=more]').hidden = on }
  async function search() {
    const input = $('.home input'), q = input.value.trim(), box = $('.home .rows'), mineNow = ++asked
    seeking()
    // The field does not move with the list there, so a search can begin anywhere in it. What is found is read from
    // the top, and afterwards the list is where it was.
    if (iphone) { const s = $('.home .scroll'); if (q && !from) from = { y: s.scrollTop }; if (q && from.q !== q) s.scrollTop = 0; if (q) from.q = q; else if (from) { const { y } = from; from = null; box.replaceChildren(); list(); s.scrollTop = y; return } }
    if (!q) { box.replaceChildren(); return list() }
    const cs = [...chats.values()].filter((c) => c.n.toLowerCase().includes(q.toLowerCase()))
    const draw = (all, off, hits = all?.map((m) => msgs.get(m.id) ?? m).filter((m) => !m.gone)) => patch(box, [
      ...cs.map((c) => [c.id, row(c)]),
      ...(hits?.length ? [['sec', `<p class="sec">${t('Messages')}</p>`]] : []),
      ...(hits ?? []).map((m) => { const c = chats.get(m.c), hit = [flat(m), m.h ? bare(m.h) : m.x, ...(m.files ?? []).map((f) => f.n)].find((s) => s?.toLowerCase().includes(q.toLowerCase())) ?? flat(m); return ['m' + m.id, `<button class="row" data-a="hit" data-id="${m.id}">${face(c)}<span class="in"><span class="a"><b class="cut">${esc(c.n)}</b><time>${when(m.t)}</time></span><span class="z"><span class="pv cut">${c.k === 'group' || mine(m) ? esc(name(m)) + t(': ') : ''}${marked(hit.replace(/^\[[^\]]*\] /, '').replace(/\s+/g, ' '), q)}</span></span></span></button>`] }),
      ...(hits && !hits.length && !cs.length ? [['none', `<div class="none part"><b>${t('Nothing found')}</b><span>${t('No person, project, message or file has “%s” in it.', esc(q))}</span></div>`]] : []),
      ...(off ? [['off', `<p class="sec">${t('Without a connection, only names are searched.')}</p>`]] : []),
    ])
    draw(); again = draw
    const hits = (await host.find(q).catch(() => null))?.filter((m) => chats.has(m.c))
    if (!hits) { again = () => draw(null, true); if (mineNow === asked) again(); return }
    if (mineNow !== asked || stack.length > 1 && !wide) return
    // These stand alone: between them and what is known of the conversation there may be more
    hits.forEach((m) => found.set(m.id, m)); again = () => draw(hits); draw(hits)
  }

  // ---- A conversation
  // What stands for more than its letters in a text: addresses, and the names of those who are called
  const end = (u) => { let v = u.replace(/[.,;:!?*~\]}]$/, ''); if (v.endsWith(')') && !v.includes('(')) v = v.slice(0, -1); return v === u ? u : end(v) }
  function marks(s, who) {
    const out = [...s.matchAll(/https?:\/\/[^\s<>"'`，。；：！？、（）「」『』《》【】“”‘’…]+/g)].map((m) => ({ i: m.index, s: end(m[0]), url: true }))
    const names = who.map((u) => ['@' + nm(u), u]).sort((a, b) => b[0].length - a[0].length), latin = /[\p{Script=Latin}\d_]/u
    for (let i = s.indexOf('@'); i >= 0; i = s.indexOf('@', i + 1)) {
      if (latin.test(s[i - 1] ?? '') || out.some((x) => x.url && i > x.i && i < x.i + x.s.length)) continue
      const hit = names.find(([n]) => s.slice(i, i + n.length).toLowerCase() === n.toLowerCase() && !(latin.test(n.at(-1)) && latin.test(s[i + n.length] ?? '')))
      if (hit) out.push({ i, s: s.slice(i, i + hit[0].length), u: hit[1] })
    }
    return out.sort((a, b) => a.i - b.i)
  }
  function dress(s, who) {
    let h = '', at = 0
    for (const x of marks(s, who)) { h += esc(s.slice(at, x.i)) + (x.url ? `<a href="${esc(x.s)}" target="_blank" rel="noopener noreferrer">${esc(x.s)}</a>` : `<span class="at">${esc(x.s)}</span>`); at = x.i + x.s.length }
    return h + esc(s.slice(at))
  }
  // Within what is laid out already, only the text between the tags is looked at
  const words = (m) => !m.h ? dress(m.x, m.at ?? []) : !m.at ? m.h : m.h.split(/(<a\b.*?<\/a>|<code\b.*?<\/code>|<[^>]+>)/s).map((p, i) => i % 2 || !p ? p : dress(bare(p), m.at)).join('')
  const bytes = (n) => n < 1024 ? `${n} B` : n < 1048576 ? `${Math.round(n / 1024)} KB` : `${(n / 1048576).toFixed(n < 10485760 ? 1 : 0)} MB`
  const badge = (n) => { const e = /\.([a-z0-9]{1,4})$/i.exec(n); return `<span class="ext">${e ? e[1].toUpperCase() : icon.doc}</span>` }
  const file = (f, i, id) => `<button type="button" class="fl" data-a="file" data-id="${id}" data-i="${i}">${badge(f.n)}<span class="in"><span class="nme">${esc(f.n)}</span><small>${bytes(f.s)}</small></span></button>`
  const quote = (m) => `<button type="button" class="q ${mine(m) ? '' : tone(m.f)}" data-a="jump" data-id="${m.id}"><b class="cut">${esc(name(m))}</b><span class="cut">${tight(esc(flat(m)))}</span></button>`
  function bubble(m, c, first, final) {
    const my = mine(m), crowd = c.k === 'group' && !my, pics = (m.files ?? []).filter((f) => f.pic), docs = (m.files ?? []).filter((f) => !f.pic), re = m.re && (msgs.get(m.re) ?? (m.q && { ...m.q, id: m.re, c: m.c }))
    const foot = `<span class="ft ${docs.length || !m.x && !m.h ? 'own' : ''}"><time>${clock(m.t)}</time>${my ? '<span class="tks"></span>' : ''}</span>`
    const side = crowd ? (final ? face(people[m.f] ?? {}) : '<span class="gap"></span>') : ''
    if (m.gone) return `<div class="m gone ${my ? 'me' : ''} ${first ? 'a' : ''} ${final ? 'z' : ''}" data-id="${m.id}">${side}<div class="b">${esc(flat(m))}${m.off ? `<span role="img" aria-label="${t('Not sent yet')}" title="${t('Not sent yet')}">${tick.wait}</span>` : ''}</div></div>`
    return `<div class="m ${my ? 'me' : ''} ${first ? 'a' : ''} ${final ? 'z' : ''}" data-id="${m.id}">${side}${m.fail ? `<button class="bad" data-a="again" data-id="${m.id}" aria-label="${t('Not sent. Send again')}" title="${t('Not sent. Send again')}">${icon.bad}</button>` : ''}<div class="b ${m.long && !m.wide ? 'long' : ''}"><div class="bd ${docs.length || !m.x && !m.h ? '' : 'run'}">${my ? `<span class="sr">${t('You')}${t(': ')}</span>` : ''}${first && (crowd || m.ai) ? `<span class="nm ${tone(m.f)} cut">${esc(name(m))}</span>` : ''}${re ? quote(re) : ''}${pics.map((f) => `<button class="pic" data-a="pic" data-id="${m.id}" data-i="${m.files.indexOf(f)}" aria-label="${t('See the picture')}">${f.svg ?? `<img data-p="${m.files.indexOf(f)}" alt="${esc(f.n)}" ${f.w ? `width="${f.w}" height="${f.h}"` : ''}>`}</button>`).join('')}${m.kind ? `<span class="kind">${esc(m.kind)}</span>` : ''}${m.x || m.h ? `<div class="x ${m.h ? 'md' : ''}">${words(m)}</div>` : ''}${m.long && !m.wide ? `<button class="more" data-a="unfold" data-id="${m.id}">${t('Read more')}</button>` : ''}${docs.map((f) => file(f, m.files.indexOf(f), m.id)).join('')}${foot}</div></div><button class="mm" data-a="menu" data-id="${m.id}" aria-label="${t('More about this message')}" aria-haspopup="menu">${icon.down}</button></div>`
  }
  // A picture that is drawn anew is there at once if it was before
  const pictures = (box) => all('.m img[data-p]', box).forEach((i) => { const id = i.closest('.m').dataset.id, f = msgs.get(id)?.files?.[i.dataset.p]; if (f && i.pic?.f !== f) host.pictures.show(i, id, i.dataset.p, f) })
  function talk(c, still) { // still: the place is not found yet, so nothing counts as seen
    const box = $('.msgs'); if (!box) return
    if (pin && !host.awake() && c.nw.length > 1 && !c.nw.includes(mark)) mark = c.nw[0]
    const l = c.waiting ? [] : of(c.id), days = []
    const joined = (a, b) => a && b && a.f === b.f && !a.ai === !b.ai && b.t - a.t < 3e5 && day(a.t) === day(b.t) && !a.gone && !b.gone && b.id !== mark
    l.forEach((m, i) => {
      const d = day(m.t)
      if (days.at(-1)?.[0] !== 'd' + d) days.push(['d' + d, '<section></section>', [['day', `<p class="day">${dayName(m.t)}</p>`]]])
      const its = days.at(-1)[2]
      if (m.id === mark) its.push(['fresh', `<p class="fresh">${t('New messages')}</p>`])
      its.push([m.id, bubble(m, c, !joined(l[i - 1], m), !joined(m, l[i + 1])), null, mine(m) && !m.gone ? ticks(m) : undefined])
    })
    if (l.length && c.shut) days.push(['shut', `<p class="ended">${t('%s is not here any more.', esc(new Intl.ListFormat(host.lang).format(c.left ?? [c.n])))}</p>`])
    if (!l.length) days.push(['none', c.waiting ? ghosts() : `<div class="none">${face(c)}<b>${esc(c.n)}</b><span>${c.shut ? t('%s is not here any more.', esc(c.n)) : c.k === 'group' ? t('%s can see everything here.', esc(names(c))) : t('Only the two of you see what is written here.')}</span></div>`])
    const at = spot()
    patch(box, days); pictures(box); snug(box); $('.log .say').hidden = !!c.shut
    cut($('.log .net')); if (iphone) head(c) // there the name says it
    if (gliding) return
    at?.()
    if (pin) { bottom(); if (early(c)) return }
    if (!still) see()
  }
  // What somebody reads stays where it is, whatever comes above it. This gives what puts it back there.
  function spot() {
    const s = scroller(); if (!s || pin) return
    const top = s.getBoundingClientRect().top + roof(), e = all('.m[data-id]', s).find((e) => e.getBoundingClientRect().bottom > top), y = e?.getBoundingClientRect().top
    return e && (() => { const n = $(`.m[data-id="${CSS.escape(e.dataset.id)}"]`, s), d = n && n.getBoundingClientRect().top - y; if (Math.abs(d) >= 1) s.scrollTop += d })
  }
  // More came at once, or while nobody was looking, than there is room for. The place is then where it begins.
  function early(c) {
    const id = c.nw.find((id) => msgs.has(id)), e = id && !mine(last(c)) && $(`.m[data-id="${CSS.escape(id)}"]`)
    if (!e || e.getBoundingClientRect().top >= scroller().getBoundingClientRect().top + roof()) return false
    pin = false; if (c.nw.length > 1 && mark !== id) { mark = id; talk(c, true) }
    put = () => begin($('.fresh') ?? $(`.m[data-id="${CSS.escape(id)}"]`)); put(); see(); return true
  }
  // How much of a conversation lies under its header, and how it is moved so that something stands right below that
  const roof = () => os === 'ios' ? $('.log .bar').offsetTop + $('.log .bar').offsetHeight + 10 : 12
  const begin = (e) => { const s = scroller(); s.scrollTop += e.getBoundingClientRect().top - s.getBoundingClientRect().top - roof() }
  const ghosts = () => `<div class="ghost">${[0, 1, 2, 3].map((i) => `<div class="m a ${i === 2 ? 'me' : ''}"><div class="b"><i></i><i></i></div></div>`).join('')}</div>`
  const names = (c) => new Intl.ListFormat(host.lang, { type: 'conjunction' }).format([t('You'), ...c.who.filter((u) => u !== me).map(nm)])
  // A bubble is as wide as its longest line. A style sheet cannot say that: where the time finds
  // no room beside the last line, the bubble would be as wide as can be.
  function snug(box) {
    // Nor how wide it will be, before the picture in it is there
    for (const i of all('.pic img[width]', box)) i.parentNode.style.setProperty('--w', i.getAttribute('width') + 'px')
    const todo = all('.run>.x', box).filter((x) => x.fits !== root.clientWidth && (!x.matches('.md') || [...x.children].every((e) => e.tagName === 'P')))
    for (const x of todo) { x.style.width = ''; x.fits = root.clientWidth }
    const widths = todo.map((x) => {
      const parts = x.matches('.md') ? [...x.children] : [x], left = x.getBoundingClientRect().left, r = document.createRange()
      const lines = parts.flatMap((p) => { r.selectNodeContents(p); return [...r.getClientRects()] }), low = Math.max(...lines.map((q) => q.bottom))
      const longest = Math.max(...lines.map((q) => q.right)) - left, last = Math.max(...lines.filter((q) => q.bottom > low - 6).map((q) => q.right)) - left + parseFloat(getComputedStyle(parts.at(-1), '::after').width)
      return [Math.max(longest, last <= x.getBoundingClientRect().width + .1 ? last : 0), x.clientWidth]
    })
    todo.forEach((x, i) => { const [w, was] = widths[i]; if (w > 0 && w < was - 1) x.style.width = Math.ceil(w) + 1 + 'px' })
  }
  // Who reads what is written here. An iPhone has no room for many names, and nobody needs to be told of themselves.
  const others = (c) => { const l = c.who.filter((u) => u !== me).map(nm); return !iphone || !l.length ? l.concat(t('You')).join(t(', ')) : l.length > 3 ? t('%d people', c.who.length) : l.join(t(', ')) }
  const conversation = (c) => `<section class="page log" aria-label="${esc(c.n)}"><header class="bar"><button class="ib glass" data-a="back" aria-label="${t('Back')}">${icon.back}<span class="cnt"></span></button><button class="who glass" data-a="page" data-id="info" data-of="${esc(c.id)}">${iphone ? '' : face(c)}<span><b class="cut">${esc(c.n)}</b>${iphone && off ? `<small class="cut">${why()}</small>` : c.k === 'group' ? `<small class="cut">${esc(others(c))}</small>` : ''}</span></button></header><p class="net ${iphone ? 'sr' : ''}" role="status" hidden>${icon.off}<span></span></p><div class="scroll" tabindex="-1"><div class="msgs" role="log" aria-label="${t('Messages')}"></div></div><footer class="say"${c.shut ? ' hidden' : ''}><button class="low" data-a="low" aria-label="${t('To the newest')}" hidden>${icon.down}<span class="n" hidden></span></button><div class="over2"></div><form><button type="button" class="ib add ${os === 'ios' ? 'glass' : ''}" data-a="attach" aria-label="${t('Add a photo or file')}">${icon.add}</button><div class="tx ${os === 'ios' ? 'glass' : ''}" data-a="write"><div class="with"></div><textarea rows="1" placeholder="${t('Message')}" aria-label="${t('Message')}" enterkeyhint="${phone ? 'enter' : 'send'}"></textarea></div><button class="send" aria-label="${t('Send')}" disabled>${icon.send}</button></form><input type="file" multiple hidden></footer></section>`
  // Who is in it may change while it is open
  const head = (c) => { const e = $('.log .who'), now = $('.who', make(conversation(c))); if (e.innerHTML !== now.innerHTML) e.innerHTML = now.innerHTML }
  const cur = () => { const p = stack.at(-1); return p?.kind === 'c' ? chats.get(p.arg) : null }
  const scroller = () => stack.at(-1)?.kind === 'c' ? $('.scroll', stack.at(-1).el) : null
  const bottom = (smooth) => { const s = scroller(); if (smooth) glides(() => { pin = true; bottom() }); s?.scrollTo({ top: s.scrollHeight, behavior: smooth ? 'smooth' : 'instant' }) }
  // While it moves by itself, to the end or to a message, nothing else moves it. More may come meanwhile, so it lands exactly there
  let gliding = 0, land = null
  const glides = (to = land) => { land = to; clearTimeout(gliding); gliding = setTimeout(() => { gliding = 0; if (scroller()) { land(); see() } }, 200) }, halt = () => { clearTimeout(gliding); gliding = 0 }
  // Seen is what was in front of the person, not what was loaded
  function see() {
    const c = cur(), s = scroller(); if (!c || !s || c.waiting) return
    const rest = s.scrollHeight - s.scrollTop - s.clientHeight
    // The field below has just grown, and nobody scrolled: whoever was at the end goes there again, see grow
    if (!gliding && (!pin || s.tall === s.clientHeight)) pin = rest < 30
    s.tall = s.clientHeight; stick(s)
    const low = $('.low'), n = $('.n', low), say = () => { low.hidden = rest < (c.nw.length ? 30 : 160); n.hidden = !c.nw.length; n.textContent = c.named?.length ? '@' : c.nw.length > 99 ? '99+' : c.nw.length }; say()
    if (!c.nw.length || !host.awake() || gliding && !pin) return // what it flies past is not seen
    const end = s.getBoundingClientRect().bottom - ($('.say').offsetHeight * (os === 'ios')), was = c.nw.length
    // What stands below a picture that is still on its way is about to be pushed out of sight
    const late = all('.pic img[data-wait]:not([width])', s).find((i) => i.getBoundingClientRect().bottom >= s.getBoundingClientRect().top)
    const now = c.nw.filter((id) => { const e = $(`.m[data-id="${CSS.escape(id)}"] .b`); return e && e.getBoundingClientRect().top + Math.min(e.offsetHeight, 60) <= end + 1 && !(late && late.compareDocumentPosition(e) & 4) })
    if (!now.length) return
    for (const k of ['nw', 'hits', 'named']) c[k] = (c[k] ?? []).filter((id) => !now.includes(id))
    host.seen(c.id, now); if (c.nw.length !== was) list()
    say()
  }
  // A date that floats over the messages is only there while they move, as in WhatsApp
  let still = 0, moved = -1e9
  for (const e of ['wheel', 'touchmove', 'keydown']) root.addEventListener(e, (ev) => { if (!ev.key || /^(Page|Home|End|Arrow)/.test(ev.key) && !ev.target.matches('textarea,input')) { moved = performance.now(); put = null; halt() } }, { passive: true })
  function stick(s) {
    const top = s.getBoundingClientRect().top
    all('.day', s).forEach((d) => { const y = d.getBoundingClientRect().top; d.classList.toggle('stuck', d.parentNode.getBoundingClientRect().top + 14 < y - 1 && y - top < 160) })
    if (performance.now() - moved > 1200) return
    s.classList.add('moved', 'scrolling'); clearTimeout(still); still = setTimeout(() => s.classList.remove('scrolling'), 900)
  }
  async function jump(id, at) { // at: at once, for whoever comes from elsewhere
    const c = cur()
    if (!msgs.has(id)) { const here = await reach(c, id); if (cur() !== c) return; if (!here) return off && tip(t('Could not reach the server.')); talk(c) }
    const e = $(`.m[data-id="${CSS.escape(id)}"]`), s = scroller(); if (!e) return
    const way = () => { const e = $(`.m[data-id="${CSS.escape(id)}"]`), s = scroller(); return e && s ? e.getBoundingClientRect().top - s.getBoundingClientRect().top - Math.max(90, (s.clientHeight - e.offsetHeight) / 3) : 0 }, go = () => { scroller().scrollTop += way() }
    halt(); pin = false; put = at ? go : null
    if (at || Math.abs(way()) > 3 * s.clientHeight) go(); else { glides(go); s.scrollTo({ top: s.scrollTop + way(), behavior: 'smooth' }) }
    e.classList.remove('look'); void e.offsetWidth; e.classList.add('look')
  }

  // ---- Writing
  const draft = () => write[cur().id] ??= {}, jot = () => host.keep?.(cur().id, draft())
  // What is quoted may lie further back than what this page has the next time
  const cite = (id) => { const m = msgs.get(id), d = draft(); d.re = id; d.q = { f: m.f, ai: m.ai, n: m.n, x: flat(m).slice(0, 300) }; jot(); above(); $('.say textarea').focus() }
  const quoted = (d) => d.re && (msgs.get(d.re) ?? (d.q && { ...d.q, id: d.re, c: cur().id }))
  const at0 = (el) => { const m = el.value.slice(0, el.selectionStart).match(/(^|[^\w])@([^\s@]*)$/); return m && cur().k === 'group' ? m[2].toLowerCase() : null }
  let picked = 0
  const pickable = (q) => cur().who.filter((u) => u !== me && people[u] && (nm(u).toLowerCase().split(/\s+/).some((w) => w.startsWith(q)) || u.startsWith(q))).slice(0, 5)
  function above() {
    const el = $('.say textarea'), d = draft(), q = document.activeElement === el ? at0(el) : null, who = q === null ? [] : pickable(q), re = quoted(d)
    picked = Math.min(picked, Math.max(0, who.length - 1))
    $('.over2').innerHTML = !who.length ? '' : `<div class="up" role="listbox" aria-label="${t('Who do you mean?')}">${who.map((u, i) => `<button type="button" class="it ${i === picked ? 'on' : ''}" role="option" aria-selected="${i === picked}" data-a="name" data-id="${u}">${face(people[u])}<span class="cut">${esc(people[u].n)}</span></button>`).join('')}</div>`
    const h = (re ? `<div class="re">${quote(re)}<button type="button" class="ib" data-a="nore" aria-label="${t('Do not quote it')}">${icon.x}</button></div>` : '') +
      (d.files?.length ? `<div class="got">${d.files.map((f, i) => `<div class="${f.pic ? 'pc' : 'fl'}">${f.pic ? `<img src="${f.url}" alt="${esc(f.n)}">` : `${badge(f.n)}<span class="in"><span class="cut">${esc(f.n)}</span><small>${bytes(f.s)}</small></span>`}<button type="button" class="ib" data-a="drop" data-i="${i}" aria-label="${t('Remove')}">${icon.x}</button></div>`).join('')}</div>` : ''), box = $('.with')
    if (box.was !== h) box.innerHTML = box.was = h
  }
  function typed(elsewhere) {
    const el = $('.say textarea'), d = draft()
    d.x = el.value; $('.send').disabled = !d.x.trim() && !d.files?.length
    if (!CSS.supports('field-sizing', 'content')) { el.style.height = 'auto'; el.style.height = el.scrollHeight + 'px' }
    if (!elsewhere) jot(); above()
  }
  function add(files) {
    const d = draft(), all = [...(d.files ?? []).map((f) => host.weighs?.(f.raw) ?? f.s), ...[...files].map((f) => host.weighs?.(f) ?? f.size)]
    if (all.length > 20) return tip(t('Up to 20 files go into one message.'))
    if (all.reduce((a, b) => a + b, 0) > 20 << 20) return tip(t('Together they are over 20 MB. Send a link instead.'))
    d.files = [...(d.files ?? []), ...[...files].map((f) => { const url = URL.createObjectURL(f), pic = /^image\/(png|jpe?g|gif|webp)$/.test(f.type); return { n: f.name || 'image.png', s: f.size, pic, raw: f, url, local: pic ? url : undefined } })]
    typed(); $('.say textarea').focus()
  }
  function send(c, x, o = {}) {
    const m = { id: host.id(), c: c.id, f: me, t: Math.max(host.now(), at(c) + 1), x, wait: true, ...o }
    if (c.k === 'group') { const at = [...new Set(marks(x, c.who.filter((u) => u !== me && people[u])).map((k) => k.u).filter(Boolean))]; if (at.length) m.at = at }
    pin = true; mark = null; put = null
    take({ msgs: [m] }); $(`.m[data-id="${CSS.escape(m.id)}"]`)?.classList.add('sent')
    host.send(m)
  }
  function submit() {
    const c = cur(), d = draft(), x = (d.x ?? '').trim(); if (!x && !d.files?.length) return
    const el = $('.say textarea')
    delete write[c.id]; el.value = ''; typed()
    send(c, x, { ...(quoted(d) ? { re: d.re, q: d.q } : {}), ...(d.files?.length ? { files: d.files } : {}) })
    el.focus()
  }

  // ---- Menus
  let shut = null, tapped = 0
  function menu(items, from, m, point) {
    shut?.(true)
    const veil = make(`<div class="veil ${m ? 'on' : ''}" data-a="shut"></div>`), box = make(`<div class="menu" role="menu" tabindex="-1">${items.map(([a, i, s, id]) => `<button role="menuitem" class="${a === 'unsay' ? 'end' : ''}" data-a="${a}" data-id="${esc(id ?? m?.id)}">${i}<span>${s}</span></button>`).join('')}</div>`), was = document.activeElement
    const page = root.getBoundingClientRect(), r = from.getBoundingClientRect(), own = m && mine(m) && !point, row = m && os === 'android' ? from.closest('.m') : null
    row?.classList.add('held')
    if (m && os === 'ios') { const b = from.closest('.m') ?? from, y = b.cloneNode(true), at = $('.b', b).getBoundingClientRect(); y.style.cssText = `left:${at.left - page.left}px;top:${at.top - page.top}px;width:${at.width}px`; veil.append(y) }
    veil.append(box); root.append(veil)
    const w = box.offsetWidth, h = box.offsetHeight, right = own || !m, gap = m && os !== 'mac' && os !== 'win' ? 8 : 4
    let x = right ? r.right - page.left - w : r.left - page.left, y = r.bottom - page.top + gap, top = 0
    if (y + h > page.height - 12) { y = r.top - page.top - h - gap; top = 1 }
    if (y < 12) { y = Math.max(12, page.height - h - 20); top = 1 }
    x = Math.min(Math.max(8, x), page.width - w - 8)
    box.style.cssText = `left:${x}px;top:${y}px;--ox:${right ? '100%' : '0'};--oy:${top ? '100%' : '0'}`
    if (was?.matches(':focus-visible') && was.matches('button')) $('button', box).focus(); else box.focus({ preventScroll: true })
    shut = (quiet) => { veil.classList.add('gone'); setTimeout(() => veil.remove(), 140); row?.classList.remove('held'); shut = null; if (!quiet) (!phone && cur() ? $('.say textarea') : was)?.focus?.({ preventScroll: true }) }
  }
  function about(id, from, point) {
    const m = get(id), c = chats.get(m.c); if (m.gone) return
    menu([['reply', icon.reply, t('Reply')], ...(m.x ? [['copy', icon.copy, t('Copy')]] : []), ...(mine(m) && !m.wait && !m.fail ? [['seenby', icon.eye, c.k === 'group' ? t('Seen by') : t('When it was seen')]] : []), ...(mine(m) && (m.wait || m.fail || !m.fixed) ? [['unsay', icon.undo, t('Unsend')]] : [])], from, m, point)
  }

  // ---- Pages about something
  const bar = (title) => `<header class="bar"><button class="ib glass" data-a="back" aria-label="${t('Back')}">${icon.back}</button><h2 class="cut">${title}</h2></header>`
  const page = (title, h) => `<section class="page" aria-label="${title}">${bar(title)}<div class="scroll"><div class="info">${h}</div></div></section>`
  const person = (u, small = '', tag = 'button', more = '') => `<${tag} class="li" ${tag === 'button' ? `data-a="open" data-id="${u}"` : ''}>${face(people[u] ?? {})}<span class="in"><span class="cut">${esc(people[u]?.n ?? u)}${more}</span>${small ? `<small>${small}</small>` : ''}</span></${tag}>`
  const there = (kind, arg) => stack.find((p) => p.kind === kind && p.arg === arg)?.el // until an answer comes, the person may be somewhere else
  const picks = (l) => l.map((u) => `<label class="li">${face(people[u])}<span class="in cut">${esc(people[u].n)}</span><input type="checkbox" value="${u}"></label>`).join('')
  const sends = phone ? icon.share + t('Send the link') : icon.copy + t('Copy the link')
  // Every shape in the colour that is chosen, and every colour on the shape that is chosen
  const number = (s, c) => { for (let h = s; ; h += 24) if (hue(h) === c) return h }
  const faces = (p) => {
    const now = p.now ??= people[me].h % 288, [s, c] = [now % 24, hue(now)]
    $('.head', p).innerHTML = face({ h: now })
    all('.pick', p).forEach((box, i) => {
      const at = document.activeElement?.closest('.pick') === box
      box.innerHTML = [...(i ? colours : shapes).keys()].map((x) => { const h = i ? number(s, x) : number(x, c); return `<button data-a="try" data-id="${h}" aria-pressed="${h === now}" aria-label="${t(i ? 'Colour' : 'Shape')} ${x + 1}" ${p.taken.includes(h) ? 'disabled' : ''}>${face({ h })}</button>` }).join('')
      if (at) $('[aria-pressed=true]', box).focus()
    })
    $('.btn', p).disabled = now === people[me].h
  }
  const views = {
    c: (id) => conversation(chats.get(id)),
    info: (id) => {
      const c = chats.get(id), files = (l) => { const fs = l.filter((m) => !m.gone).flatMap((m) => (m.files ?? []).map((f, i) => [f, i, m.id])).reverse(); return fs.length ? `<h3>${t('Files')}</h3><div class="box">${fs.map(([f, i, m]) => `<div class="li nof">${file(f, i, m)}</div>`).join('')}</div>` : '' }
      host.files?.(id).then((l) => { l.forEach((m) => found.set(m.id, m)); const p = there('info', id); if (p) $('.files', p).innerHTML = files(l) }).catch(() => {})
      return page(c.k === 'group' ? t('Project') : t('Chat info'), `<div class="head">${face(c)}<b>${esc(c.n)}</b>${people[id]?.a ? `<span>${esc(people[id].a)}</span>` : ''}</div>${c.k === 'group' ? `<h3>${t('%d people', c.who.length)}</h3><div class="box"><button class="li blue" data-a="page" data-id="add" data-of="${esc(id)}"><span class="av yet">${icon.add}</span><span class="in">${t('Add people')}</span></button>${c.who.filter((u) => u !== me).map((u) => person(u)).join('')}${person(me, '', 'div', t(' (you)'))}</div>` : ''}<div class="files">${files(of(id))}</div>${c.k === 'group' && !c.id.startsWith('g/') ? `<button class="link red" data-a="quit" data-id="${esc(id)}">${t('Leave the project')}</button>` : ''}`)
    },
    seenby: (id) => {
      const m = msgs.get(id), box = page(chats.get(m.c).k === 'group' ? t('Seen by') : t('When it was seen'), `<div class="box">${chats.get(m.c).who.filter((u) => u !== me).map((u) => person(u, t('Looking…'), 'div')).join('')}</div>`)
      host.who(id).then((all) => { const p = there('seenby', id); if (p) $('.box', p).innerHTML = all.map((w) => person(w.u, w.seen ? t('Seen %s', `${ago(w.seen) ? dayName(w.seen) + ' ' : ''}${clock(w.seen)}`) : w.seen === 0 ? t('Seen') : w.got ? t('Delivered') : t('Not delivered'), 'div')).join('') }).catch(() => {})
      return box
    },
    project: () => page(t('New project'), `<input class="line" name="project" maxlength="80" placeholder="${t('Project name')}" aria-label="${t('Project name')}" autocomplete="off"><h3>${t('Members')}</h3><div class="box one">${picks(Object.keys(people).filter((u) => u !== me))}</div><button class="btn wide" data-a="made" disabled>${t('Create')}</button>`),
    invite: () => page(t('Invite someone'), `<p class="txt">${t('They open the link, write their name and can talk to you. They do not see your other conversations or the people you know.')}</p><button class="btn wide" data-a="share" disabled>${sends}</button><p class="txt mid">${t('The link works once, for 48 hours.')}</p>`),
    add: (id) => {
      const c = chats.get(id), l = Object.keys(people).filter((u) => !c.who.includes(u))
      return page(t('Add people'), `<p class="txt">${t('Whoever comes can see the earlier messages and files of “%s”.', esc(c.n))}</p>${l.length ? `<div class="box one">${picks(l)}</div><button class="btn wide" data-a="added" data-id="${esc(id)}" disabled>${t('Add')}</button>` : ''}<p class="txt mid">${t('For somebody who is not on Baton yet, send a link. It leads right in here.')}</p><button class="btn wide two" data-a="share" disabled>${sends}</button>`)
    },
    device: () => phone ? page(t('Add a computer'), `<p class="txt">${t('Open this link on the computer and you are signed in there. It works once, for an hour.')}</p><button class="btn wide" data-a="share" disabled>${icon.share}${t('Send the link')}</button>`) :
      page(t('Add a phone'), `<div data-fill="qr"></div><p class="txt mid">${t('Point the phone’s camera at it and you are signed in there. It works once, for an hour.')}</p>`),
    team: () => page(t('People and devices'), ''),
    face: () => {
      const mine = () => stack.find((p) => p.kind === 'face')?.el
      host.faces().then((l) => { const p = mine(); if (p) { p.taken = l; faces(p) } }).catch(() => { if (mine()) tip(t('Could not reach the server.')) })
      return page(t('My picture'), `<div class="head">${face(people[me])}</div><h3>${t('Shape')}</h3><div class="box pick"></div><h3>${t('Colour')}</h3><div class="box pick"></div><button class="btn wide" data-a="wear" disabled>${t('Use this one')}</button>`)
    },
    install: () => page(t('Put it on the Home Screen'), `<p class="txt">${t('iPhone only lets an app on the Home Screen show notifications.')}</p><ol class="steps">${/Version\/(\d+)/.exec(navigator.userAgent)?.[1] >= 26 ? `<li>${t('Tap ⋯ at the bottom, then “Share”')}</li><li>${t('Tap “View More”, then “Add to Home Screen”')}</li>` : `<li><span>${t('Tap Share in the browser')}</span>${icon.share}</li><li>${t('Choose “Add to Home Screen”')}</li>`}<li>${t('Open Baton from the Home Screen')}</li></ol>`),
    doc: (id, i) => {
      const f = get(id).files[i]
      host.text(f).then((d) => { const p = there('doc', id); if (p) $('.x', p).outerHTML = d.h ? `<div class="x md">${d.h}</div>` : `<pre class="x">${esc(d.x)}</pre>` }).catch((e) => { if (!there('doc', id)) return; if (e.status) { back(); host.file(f, id, i) } else tip(t('Could not reach the server.')) })
      return page(esc(f.n), '<div class="x"></div>').replace('</header>', `<button class="ib glass" data-a="save" data-id="${id}" data-i="${i}" aria-label="${t('Save')}">${icon.save}</button></header>`)
    },
    pic: (id, i) => { const f = get(id).files[i]; return `<section class="page photo" aria-label="${t('Picture')}"><header class="bar"><button class="ib" data-a="back" aria-label="${t('Back')}">${icon.back}</button><button class="ib" data-a="save" data-id="${id}" data-i="${i}" aria-label="${t('Save')}">${icon.save}</button></header><div class="fit" data-a="back">${f.svg ?? `<img data-a="zoom" data-p="${i}" alt="${esc(f.n)}">`}</div></section>` },
  }
  const kinds = { invite: 'somebody', add: 'somebody', device: phone ? 'computer' : 'phone' }
  // A link to invite somebody with is made once, however often it is looked at, until it is given to
  // somebody, used, or old
  const spare = new Map() // by the project that they lead into
  const link = (kind, room) => {
    if (kind === 'device') return host.link(kinds[kind])
    if (!spare.has(room) || Date.now() - spare.get(room).at > 864e5) spare.set(room, { at: Date.now(), l: host.link(kinds[kind], room).catch((e) => { spare.delete(room); throw e }) })
    return spare.get(room).l
  }
  const linked = ({ kind, arg, el }) => link(kind, arg).then((l) => { missing(el, false); const b = $('[data-a=share]', el), q = $('[data-fill=qr]', el); if (b) { b.disabled = false; b.link = l } if (q) q.innerHTML = `<svg class="qr" viewBox="0 0 ${l.size} ${l.size}" role="img" aria-label="${t('QR code')}"><path d="${l.qr}"/></svg>` }).catch((e) => { const b = $('.info', el); if (e.status && b) b.innerHTML = `<p class="txt mid">${esc(e.message)}</p>`; else missing(el, true) })
  // A page that needs the hub says so when it cannot reach it, and goes on when it can again
  const missing = (el, yes) => { $('.lost', el)?.remove(); if (yes) $('.info', el)?.append(make(`<p class="txt mid lost" role="status">${t('%s. This goes on by itself once there is a connection.', why())}</p>`)) }
  const filled = (p) => { const { kind, el } = p; if (kinds[kind]) linked(p); else if (kind === 'team') host.about(el).then(() => missing(el, false), () => missing(el, true)) }

  // ---- Going from page to page
  const quiet = () => wide || calm()
  // An iPhone paints what is behind its clock like a wide box that is fixed at the top, and looks at it again only
  // when that is another one. So a new one comes with every page of another colour, and whenever light and dark change.
  const strip = (anew) => {
    if (!iphone) return
    const was = $('.strip'), wall = !wide && stack.at(-1).kind === 'c'
    if (was && !anew && was.classList.contains('wall') === wall) return
    was?.remove(); root.append(make(`<div class="strip ${wall ? 'wall' : ''}"></div>`))
  }
  const leave = () => { const c = cur(); put = null; if (c) { mark = null; asked++ } }
  function go(kind, arg, o = {}) {
    shut?.(true)
    if (kind === 'c' && cur()?.id === arg) { if (o.m) jump(o.m); return }
    leave(); all('.page.out').forEach((e) => e.remove()) // the one that still slides away must not be taken for the new one
    if (wide || kind === 'c') while (stack.length > 1 && (kind === 'c')) stack.pop().el.remove()
    const el = make(views[kind](arg, o.i)), under = stack.at(-1)
    stack.push({ kind, arg, el }); root.append(el); strip()
    if (!o.still) host.push?.(kind, arg, o.i)
    if (!o.still && !quiet()) { el.classList.add('in'); under?.el.classList.add('away'); el.addEventListener('animationend', (e) => { if (e.target === el) { el.classList.remove('in'); under?.el.classList.remove('away'); cover() } }) } else cover()
    if (kind === 'pic') { const f = get(arg).files[o.i], i = $('img', el); if (i) { if (f.w) { i.style.setProperty('--w', f.w + 'px'); i.style.setProperty('--r', f.w / f.h) } host.pictures.show(i, arg, o.i, f, true) } }
    if (kind === 'c') enter(chats.get(arg), o)
    else { el.tabIndex = -1; (!phone && $('.line', el) || el).focus({ preventScroll: true }) }
    filled(stack.at(-1))
    list()
  }
  const cover = () => stack.forEach((p, i) => p.el.classList.toggle('under', i < stack.length - 1 && !(wide && i === 0)))
  function pop(still) {
    if (shut) shut()
    if (stack.length < 2) return
    leave()
    const top = stack.pop(), under = stack.at(-1); cover(); strip()
    if (still || quiet()) top.el.remove()
    else { top.el.classList.add('out'); under.el.classList.add('back'); const end = () => { top.el.remove(); under.el.classList.remove('back') }; top.el.addEventListener('animationend', (e) => e.target === top.el && end()); setTimeout(end, 700) }
    list(); if (under.kind === 'c' && chats.has(under.arg)) talk(chats.get(under.arg))
    if (phone) return
    const to = under.kind === 'c' ? $('.say textarea') : under.kind === 'home' ? all('.row').find((e) => e.dataset.id === top.arg) ?? under.el : under.el; to.focus({ preventScroll: true })
  }
  const back = () => { if (host.back) host.back(); else pop() }
  async function enter(c, o) {
    const el = $('.say textarea'), d = write[c.id] ??= host.kept?.(c.id) ?? {}
    el.value = d.x ??= ''; typed()
    const first = c.more && !c.asked, away = o.m && !msgs.has(o.m)
    mark = c.nw.length > 1 ? c.nw[0] : null; pin = !mark && !o.m
    // Until all of it is there, nothing counts as seen
    c.waiting = away || first && (!log.get(c.id)?.length || c.nw.some((id) => !msgs.has(id))); talk(c, true)
    const place = () => { const f = $('.fresh'); put = f && !o.m ? () => { const f = $('.fresh'); if (f) begin(f) } : null; if (o.m && msgs.has(o.m)) jump(o.m, true); else if (f) begin(f); else bottom(); see() }
    place()
    if (!phone) el.focus({ preventScroll: true })
    if (!first && !away) return
    const blank = c.waiting, began = performance.now()
    await (away ? reach(c, o.m) : fill(c)); c.waiting = false
    if (cur() !== c) return
    talk(c, true); above()
    // Whoever reads already is not taken away from there
    if (blank || o.m && moved < began) place(); else { put?.(); see() }
  }
  // What is known of a conversation is always its end, without a gap. This gets that, or a part from before it.
  const fill = (c, to) => c.filling ??= (async () => {
    try {
      const had = c.asked; await host.joined?.()
      if (c.asked && !had && !to) return true
      const era = c.era, d = await host.older(c.id, c.asked ? of(c.id)[0]?.id : null, to)
      if (c.era !== era) return false // what this goes on from is not there any more
      take(d, true); return c.asked = true
    } catch { return false } finally { c.filling = null }
  })()
  const reach = async (c, id) => { await c.filling; return msgs.has(id) || await fill(c, id) && msgs.has(id) }
  async function older(c) {
    if (await fill(c) && cur() === c) { if (!gliding) put = null; talk(c) } // who reads there, or went on meanwhile, stays there
  }

  // ---- What comes in. Messages are never taken away by it, only changed.
  function take(d, still) {
    // Whoever came may have used the link that lies ready here
    if (me in people && d.people?.some((p) => !(p.u in people))) { spare.clear(); stack.filter((p) => ['invite', 'add'].includes(p.kind)).forEach(linked) }
    const changed = d.people?.some((p) => people[p.u] && people[p.u].h !== p.h)
    if (d.people) for (const u in people) delete people[u] // whoever is not here any more, or in no project with this person
    for (const p of d.people ?? []) people[p.u] = p
    for (const x of d.chats ?? []) { const had = chats.get(x.id); if (had) Object.assign(had, x); else chats.set(x.id, { nw: [], ...x }) }
    const touched = new Set([...(d.chats ?? []).map((c) => c.id), ...(changed ? chats.keys() : [])]), fresh = []
    for (const x of d.people ?? []) { const c = chats.get(x.u); if (c) c.h = x.h }
    if (changed) for (const e of all('[data-user]')) e.innerHTML = make(face(people[e.dataset.user] ?? {})).innerHTML
    for (const id of d.drop ?? []) { const m = msgs.get(id); if (m) { msgs.delete(id); touched.add(m.c); log.set(m.c, log.get(m.c).filter((x) => x !== id)); for (const x of of(m.c)) if (x.re === id) { delete x.re; delete x.q } } }
    for (const n of d.msgs ?? []) {
      const had = msgs.get(n.id), m = { ...had, ...n }
      if (!chats.has(n.c) || n.old && !had) continue
      if (n.wait === undefined) delete m.wait
      if (n.fail === undefined) delete m.fail
      if (n.off === undefined) delete m.off
      delete m.old
      msgs.set(n.id, m); touched.add(n.c)
      const l = log.get(n.c) ?? []
      if (!had) { l.push(n.id); fresh.push(n.id) }
      log.set(n.c, l.sort((a, b) => msgs.get(a).t - msgs.get(b).t || (a < b ? -1 : 1)))
    }
    // This person is not in these any more
    for (const id of d.gone ?? []) { log.get(id)?.forEach((m) => msgs.delete(m)); log.delete(id); chats.delete(id) }
    if (still) return
    if (stack.some((p) => ['c', 'info', 'add'].includes(p.kind) && !chats.has(p.arg) || p.kind === 'seenby' && !msgs.has(p.arg))) { if (host.home) host.home(); else while (stack.length > 1) pop(true) }
    stack.filter((p) => p.kind === 'info' && touched.has(p.arg)).forEach((p) => $('.info', p.el).replaceChildren(...$('.info', make(views.info(p.arg))).children))
    const c = cur(), s = scroller()
    // Whoever is almost at the end stays at the end
    if (c && s && s.scrollHeight - s.scrollTop - s.clientHeight < 120 && fresh.some((id) => msgs.get(id)?.c === c.id)) { pin = true; put = null }
    if (c && msgs.get(draft().re)?.gone) { delete draft().re; delete draft().q; jot() }
    if (c && touched.has(c.id)) { above(); head(c); talk(c); fresh.forEach((id) => { const m = msgs.get(id); if (!mine(m)) $(`.m[data-id="${CSS.escape(id)}"]`)?.classList.add('came') }) }
    list()
  }
  // The hub does not know any more what this page has, or this is from the last time. It gives the end of
  // everything once more, or only what is missing. What was written here and is not sent yet stays.
  function anew(d) {
    for (const c of chats.values()) {
      const now = d.chats.find((x) => x.id === c.id)
      if (now?.joins) continue
      const l = log.get(c.id) ?? [], stays = l.filter((id) => msgs.get(id).wait || msgs.get(id).fail)
      l.forEach((id) => { if (!stays.includes(id)) msgs.delete(id) }); log.set(c.id, stays); c.asked = c.whole = false; c.era = (c.era ?? 0) + 1
      if (!now) chats.delete(c.id)
    }
    found.clear()
    if (stack.at(-1).kind === 'c' && !cur()) back()
    take(d)
    const c = cur(); if (c?.more && !c.asked) fill(c).then((ok) => { if (ok && cur() === c) talk(c) })
    ready()
  }
  // The same as in the hub (chat.go: joins)
  const sum = (s) => { let h = 0x811c9dc5; for (let i = 0; i < s.length; i++) h = Math.imul(h ^ s.charCodeAt(i), 0x01000193); return h >>> 0 }
  // Another window of this browser wrote on what was the same here, or sent it
  function drafted(id, was, now) {
    const d = write[id], c = cur(); if (!d || (d.x ?? '') !== (was?.x ?? '')) return
    Object.assign(d, { x: now?.x ?? '', re: now?.re, q: now?.q })
    if (c?.id === id) { $('.say textarea').value = d.x; typed(true) } // that window has it down, and may be further by now
    list()
  }
  const tip = (s) => { $('.tip')?.remove(); const e = make(`<div class="tip" role="status">${esc(s)}</div>`); root.append(e); clearTimeout(wrote); wrote = setTimeout(() => e.remove(), 2200) }

  // ---- What the person does
  const act = {
    open: (e) => { const id = e.dataset.id; if (!chats.has(id) && people[id]) chats.set(id, { id, k: 'person', nw: [], ...people[id], who: [id] }); go('c', id) },
    hit: (e) => { const m = get(e.dataset.id); go('c', m.c, { m: m.id }) },
    back, shut: () => shut(), write: () => $('.say textarea').focus(),
    // A click makes a picture larger where it is, and a second one small again. A finger does it twice.
    zoom: (e, ev) => {
      if (phone && ev.timeStamp - tapped > 350) { tapped = ev.timeStamp; return }
      tapped = 0; const box = e.parentNode, r = e.getBoundingClientRect(), big = box.classList.toggle('big'), x = (ev.clientX - r.left) / r.width, y = (ev.clientY - r.top) / r.height
      e.style.width = big ? `${Math.max((e.pic.f.w ?? e.naturalWidth) / devicePixelRatio, r.width * 2.5)}px` : ''
      const n = e.getBoundingClientRect(), b = box.getBoundingClientRect(); if (big) { box.scrollLeft += n.left + x * n.width - (b.left + b.width / 2); box.scrollTop += n.top + y * n.height - (b.top + b.height / 2) }
    },
    low: () => { const to = cur().named?.[0]; if (to) return jump(to); pin = true; mark = null; put = null; bottom(true) },
    more: (e) => menu([...(Object.keys(people).length > 1 ? [['page', icon.group, t('New project'), 'project']] : []), ...(host.invites === false ? [] : [['page', icon.invite, t('Invite someone'), 'invite']]), ['page', phone ? icon.desk : icon.phone, phone ? t('Add a computer') : t('Add a phone'), 'device'], ...(host.start ? [['start', icon.star, t('Connect the AI on this computer')]] : []), ...(host.about ? [['page', icon.team, t('People and devices'), 'team']] : [])], e),
    page: (e) => { shut?.(true); go(e.dataset.id, e.dataset.of) }, start: () => host.start(), later: () => { host.hello().later(); list() }, hello: async (e) => { e.disabled = true; await host.hello().go(); e.disabled = false },
    // Pressed while one writes, it takes away the word. Pressed again, or later, it leaves the search.
    clear: () => { const i = $('.home input'), done = iphone && !(i.value && (writing || document.activeElement === i)); writing = false; i.value = ''; (done ? $('.home') : i).focus({ preventScroll: true }); search() },
    jump: (e) => jump(e.dataset.id), menu: (e) => about(e.dataset.id, os === 'mac' || os === 'win' ? e : $('.b', e.parentNode)),
    unfold: (e) => { pin = false; put = null; msgs.get(e.dataset.id).wide = true; talk(cur()) },
    reply: (e) => { shut(true); cite(e.dataset.id) }, nore: () => { delete draft().re; delete draft().q; jot(); above(); $('.say textarea').focus() },
    copy: (e) => { const m = msgs.get(e.dataset.id); shut(); host.copy(m.x) },
    seenby: (e) => { shut(true); go('seenby', e.dataset.id) },
    unsay: (e) => { const m = msgs.get(e.dataset.id); shut?.(); if (m.wait || m.fail) { take({ drop: [m.id] }); host.drop(m.id); return } take({ msgs: [{ ...m, gone: true, off: true }] }); host.unsay(m) },
    again: (e) => { const m = msgs.get(e.dataset.id); take({ msgs: [{ ...m, fail: undefined, wait: true }] }); host.send(msgs.get(m.id)) },
    name: (e) => { const el = $('.say textarea'), i = el.selectionStart, head = el.value.slice(0, i).replace(/@[^\s@]*$/, '@' + people[e.dataset.id].n + ' '); el.value = head + el.value.slice(i); el.focus(); el.setSelectionRange(head.length, head.length); typed() },
    attach: () => $('.say input[type=file]').click(), drop: (e) => { draft().files.splice(e.dataset.i, 1); typed() },
    file: (e) => { const f = get(e.dataset.id).files[e.dataset.i]; if (f.txt) go('doc', e.dataset.id, { i: e.dataset.i }); else act.save(e) }, save: async (e) => { if (e.disabled) return; e.disabled = true; await host.file(get(e.dataset.id).files[e.dataset.i], e.dataset.id, e.dataset.i); e.disabled = false }, pic: (e) => go('pic', e.dataset.id, { i: e.dataset.i }), load: (e) => host.pictures.load($('img', e.parentNode)),
    share: async (e) => { if (await host.share(e.link, phone) !== 'copied') return; const h = e.innerHTML; e.textContent = t('Copied'); setTimeout(() => { e.innerHTML = h }, 1600) },
    made: async (e) => { const p = e.closest('.page'); e.disabled = true; try { const id = await host.project($('.line', p).value.trim(), all('.one input:checked', p).map((x) => x.value)); if (stack.at(-1).el === p) go('c', id) } catch (err) { e.disabled = false; tip(err.message) } },
    added: async (e) => {
      const p = e.closest('.page'), who = all('.one input:checked', p).map((x) => x.value); e.disabled = true
      try { await host.added(e.dataset.id, who); if (stack.at(-1).el === p) back(); tip(t('%s added', new Intl.ListFormat(host.lang).format(who.map(nm)))) } catch (err) { e.disabled = false; tip(err.message) }
    },
    try: (e) => { const p = e.closest('.page'); p.now = +e.dataset.id; faces(p) },
    wear: async (e) => {
      const p = e.closest('.page'); e.disabled = true
      try { await host.wear(p.now); take({ people: Object.values(people).map((x) => x.u === me ? { ...x, h: p.now } : x) }); if (stack.at(-1).el === p) back() } catch (err) { tip(err.message); if (err.status === 409) host.faces().then((l) => { p.taken = l; faces(p) }).catch(() => {}); else e.disabled = false }
    },
    quit: async (e) => { e.disabled = true; try { await host.quit(e.dataset.id, chats.get(e.dataset.id).n) } catch (err) { tip(err.message) } e.disabled = false },
  }
  root.addEventListener('click', (ev) => { const e = ev.target.closest('[data-a]'); if (!e || held) return; if (ev.target.closest('a')) return; act[e.dataset.a]?.(e, ev); if (!phone && !root.contains(document.activeElement)) (cur() ? $('.say textarea') : stack.at(-1).el).focus({ preventScroll: true }) })
  root.addEventListener('contextmenu', (ev) => {
    const e = ev.target, m = e.closest('.m[data-id]')
    if (e.closest('a,input,textarea') || String(getSelection())) return
    if (m && e.closest('.b')) { ev.preventDefault(); if (!phone) about(m.dataset.id, { getBoundingClientRect: () => new DOMRect(ev.clientX, ev.clientY, 0, 0), closest: () => m }, true) } else if (host.shell || shut) { ev.preventDefault(); shut?.() }
  })
  root.addEventListener('submit', (ev) => { if (ev.target.closest('.say')) { ev.preventDefault(); submit() } })
  root.addEventListener('input', (ev) => { const e = ev.target; if (e.matches('.say textarea')) { picked = 0; typedAt = performance.now(); typed() } else if (e.type === 'search') search(); else if ($('[data-a=made]', e.closest('.page'))) { const p = e.closest('.page'); $('[data-a=made]', p).disabled = !$('.line', p).value.trim() || !$('input:checked', p) } })
  root.addEventListener('change', (ev) => { const b = $('[data-a=added]', ev.target.closest('.page')); if (b) b.disabled = !$('.one input:checked', b.closest('.page')) })
  root.addEventListener('change', (ev) => { if (ev.target.type === 'file') { add(ev.target.files); ev.target.value = '' } })
  root.addEventListener('paste', (ev) => { const f = ev.clipboardData?.files; if (f?.length && cur()) { ev.preventDefault(); add(f) } })
  root.addEventListener('dragover', (ev) => { if (!cur() || !ev.dataTransfer.types.includes('Files')) return; ev.preventDefault(); if (!$('.over')) stack.at(-1).el.append(make(`<div class="over">${t('Drop it to add it')}</div>`)) })
  root.addEventListener('dragleave', (ev) => { if (!ev.relatedTarget || !root.contains(ev.relatedTarget)) $('.over')?.remove() })
  root.addEventListener('drop', (ev) => { $('.over')?.remove(); if (!cur() || !ev.dataTransfer.files.length) return; ev.preventDefault(); add(ev.dataTransfer.files) })
  if (iphone) {
    // Pressing the way out leaves the keyboard where it is. Where that is not granted, it is still there until the finger is up.
    root.addEventListener('pointerdown', () => { writing = document.activeElement === $('.home input') }, true)
    root.addEventListener('mousedown', (ev) => { if (ev.target.closest('.home [data-a=clear]')) ev.preventDefault() })
    root.addEventListener('focusin', (ev) => { if (ev.target.type === 'search') seeking() }); root.addEventListener('focusout', (ev) => { if (ev.target.type === 'search' || ev.target.dataset.a === 'clear') setTimeout(seeking, 300) })
  }
  root.addEventListener('scroll', (ev) => { const s = ev.target; if (s.parentNode === stack[0].el && os === 'ios' && !iphone) $('.top').classList.toggle('slid', s.scrollTop > 34); if (s !== scroller()) return; if (gliding) glides(); see(); const c = cur(); if (s.scrollTop < 300 && c.more && c.asked && !c.filling) older(c) }, true)
  // A picture has come that nobody knew the size of. Until somebody moves, a conversation stays where it was opened.
  for (const e of ['load', 'error']) root.addEventListener(e, (ev) => { if (!ev.target.closest?.('.msgs')) return; if (put) put(); else if (pin) bottom(); see() }, true)
  root.addEventListener('pointerdown', () => { put = null; halt() }, true)
  root.addEventListener('keydown', (ev) => {
    if (ev.isComposing || ev.keyCode === 229) return
    const k = shut && ev.key === 'Tab' ? (ev.shiftKey ? 'ArrowUp' : 'ArrowDown') : ev.key, e = ev.target, box = e.closest('.menu,.rows'), names = $('.up [role=option]')
    if (k === 'Escape') { ev.preventDefault(); if (shut) shut(); else if (names) { $('.over2').innerHTML = '' } else if (cur() && draft().re) act.nore(); else if (e.type === 'search' && (e.value || iphone)) act.clear(); else if (stack.length > (wide ? 2 : 1)) back(); else host.hide?.(); return }
    if ((ev.metaKey || ev.ctrlKey) && ['f', 'k'].includes(k)) { ev.preventDefault(); if (stack.length > 1 && !wide) back(); $('.home input').focus(); return }
    if (names && e.matches('textarea')) { const n = all('.up [role=option]').length; if (k === 'ArrowDown' || k === 'ArrowUp') { ev.preventDefault(); picked = (picked + (k === 'ArrowDown' ? 1 : n - 1)) % n; above(); return } if (k === 'Enter' || k === 'Tab') { ev.preventDefault(); act.name(all('.up [role=option]')[picked]); return } }
    if (k === 'Enter' && e.matches('.say textarea') && !ev.shiftKey && !phone) { ev.preventDefault(); submit(); return }
    if (k === 'Enter' && e.matches('.line')) $('[data-a=made]:not([disabled])')?.click()
    if (k === 'ArrowDown' && e.type === 'search') { ev.preventDefault(); $('.rows .row')?.focus(); return }
    if (box && (k === 'ArrowDown' || k === 'ArrowUp')) { ev.preventDefault(); const l = all('button:not([hidden])', box), n = l.indexOf(document.activeElement), i = n < 0 ? (k === 'ArrowDown' ? 0 : l.length - 1) : n + (k === 'ArrowDown' ? 1 : -1); if (i < 0 && box.matches('.rows')) $('.home input').focus(); else l[(i + l.length) % l.length].focus() }
  })

  // A finger that stays on a message opens its menu; one that pulls it to the side quotes it
  let held = false, touch = null
  root.addEventListener('pointerdown', (ev) => {
    held = false
    const b = phone && ev.isPrimary && ev.target.closest('.m[data-id] .b'), m = b && b.closest('.m')
    touch = b && !shut ? { b, m, x: ev.clientX, y: ev.clientY, timer: setTimeout(() => { held = true; navigator.vibrate?.(12); about(m.dataset.id, b); touch = null }, 420) } : null
  })
  root.addEventListener('pointermove', (ev) => {
    if (!touch) return
    const dx = ev.clientX - touch.x, dy = ev.clientY - touch.y
    if (Math.hypot(dx, dy) > 8) clearTimeout(touch.timer)
    if (!touch.pull && (Math.abs(dy) > 10 || dx < -8)) { touch = null; return }
    if (dx > 12) { touch.pull = Math.min(64, (dx - 12) * .6); touch.b.style.transform = `translateX(${touch.pull}px)` }
  })
  const lift = () => { if (!touch) return; clearTimeout(touch.timer); const { b, m, pull } = touch; touch = null; if (!pull) return; b.style.transition = 'transform .2s'; b.style.transform = ''; setTimeout(() => { b.style.transition = '' }, 220); if (pull > 38) { held = true; navigator.vibrate?.(8); cite(m.dataset.id) } }
  root.addEventListener('pointerup', lift); root.addEventListener('pointercancel', lift)

  // ---- Start
  root.classList.add('app'); root.dataset.os = os; root.classList.toggle('iphone', iphone); root.classList.toggle('ampm', clock(0).length > 5); root.lang = host.lang
  root.append(make(home())); stack = [{ kind: 'home', el: $('.home') }]; stack[0].el.tabIndex = -1
  strip(); matchMedia('(prefers-color-scheme:dark)').addEventListener('change', () => strip(true))
  new ResizeObserver(() => {
    const w = root.clientWidth >= 760; if (w !== wide) { wide = w; root.classList.toggle('wide', w); cover(); strip(); list() }
    const s = $('.say'); if (s && os === 'ios') s.parentNode.style.setProperty('--foot', s.offsetHeight + 4 + 'px')
    const box = $('.msgs'); if (box) snug(box)
    if (pin) bottom()
  }).observe(root)
  const grow = new ResizeObserver(() => { const s = $('.say'); if (s && os === 'ios') s.parentNode.style.setProperty('--foot', s.offsetHeight + 4 + 'px'); if (pin) bottom() })
  new MutationObserver(() => { const s = $('.say'); if (s && !s.watched) { s.watched = true; grow.observe(s, { box: 'border-box' }) } }).observe(root, { childList: true })
  // What somebody will most likely open is there before they do
  const ready = async () => { for (const c of [...chats.values()].filter((c) => c.more && !c.asked).sort((a, b) => !!b.nw.length - !!a.nw.length || at(b) - at(a)).slice(0, 8)) if (!await fill(c)) return }
  return { face: (u) => { const e = make(face(people[u] ?? {})); e.dataset.user = u; return e }, take, go, pop, tip, list, count, menu, ready, shut: () => !!shut && (shut(), true), drafted, get busy() { return Object.values(write).some((d) => d.files?.length) || !!cur() && performance.now() - typedAt < 5000 }, see: () => { if (cur()) talk(cur()) }, line: (on) => {
      const c = cur(), again = on && off; off = !on; list(); if (c) talk(c)
      // What could not be fetched before
      if (again) stack.filter((p) => $('.lost', p.el)).forEach(filled)
      if (again && c?.more && !c.asked) fill(c).then((ok) => { if (ok && cur() === c) talk(c) })
    }, anew, get place() { const c = cur(); return { c: c?.id ?? '', to: c?.asked ? of(c.id).find((m) => !m.wait && !m.fail)?.id ?? '' : '' } }, get at() { const p = stack.at(-1); return { kind: p.kind, arg: p.arg } }, get unsent() { return [...msgs.values()].filter((m) => m.wait || m.fail) }, msg: (id) => msgs.get(id), has: (id) => chats.has(id),
    // What there is to read when this is opened without a connection
    // Somebody writes, and what they write is about to go out
    get typing() { return performance.now() - typedAt < 2500 && !!$('.say textarea')?.value },
    get known() { return { people: Object.values(people), chats: [...chats.values()].map(({ filling, waiting, asked, joins, era, whole, ...c }) => ({ ...c, whole: asked || whole, more: c.more || of(c.id).length > 40 })), msgs: [...chats.values()].flatMap((c) => of(c.id).filter((m) => !m.wait && !m.fail).slice(-40)).map((m) => m.files ? { ...m, files: m.files.map(({ local, ...f }) => f) } : m) } },
    // And what of it there is, for the hub to say what is missing
    get have() { return Object.fromEntries([...chats.values()].filter((c) => c.asked || c.whole).map((c) => [c.id, of(c.id).filter((m) => !m.wait && !m.fail)]).filter(([, l]) => l.length).map(([id, l]) => [id, { first: l[0].id, last: l.at(-1).id, sum: sum(l.map((m) => m.v ?? '').join('')) }])) } }
}

// How long small requests take from this device, to where Baton is and to where else it could be. Whoever
// runs a server opens /line on the phone of somebody it is slow for. Nothing in Baton leads there.
'use strict'
;(() => {
  const table = $('#line'), [now, singapore, hongkong, tokyo] = table.dataset.names.split('|'), button = $('#begin')
  // These answer anybody at once. It is the way there that is measured, not they (site.go: render)
  const places = [[now, '/healthz'],
    [`${singapore} · AWS`, 'https://dynamodb.ap-southeast-1.amazonaws.com/ping'], [`${singapore} · Alibaba`, 'https://oss-ap-southeast-1.aliyuncs.com/'], [`${singapore} · Tencent`, 'https://cos.ap-singapore.myqcloud.com/'],
    [`${hongkong} · AWS`, 'https://dynamodb.ap-east-1.amazonaws.com/ping'], [`${hongkong} · Alibaba`, 'https://oss-cn-hongkong.aliyuncs.com/'], [`${hongkong} · Tencent`, 'https://cos.ap-hongkong.myqcloud.com/'],
    [`${tokyo} · AWS`, 'https://dynamodb.ap-northeast-1.amazonaws.com/ping'], [`${tokyo} · Alibaba`, 'https://oss-ap-northeast-1.aliyuncs.com/']]
  const rounds = 40, limit = 5000
  const rows = places.map(([name]) => { const r = table.tBodies[0].insertRow(); r.insertCell().textContent = name; r.insertCell(); r.insertCell(); return r })
  const once = async (url) => {
    const t = performance.now()
    try { await (await fetch(url, { mode: url[0] === '/' ? 'same-origin' : 'no-cors', cache: 'no-store', credentials: 'omit', referrerPolicy: 'no-referrer', signal: AbortSignal.timeout(limit) })).text(); return performance.now() - t } catch { return null }
  }
  const middle = (l) => [...l].sort((a, b) => a - b)[l.length >> 1]
  const paint = (r, l) => {
    const came = l.filter((x) => x !== null), m = middle(came)
    // What got lost is sent once more after a while, and that can be seen by how long it takes
    r.cells[1].textContent = came.length ? `${Math.round(m)} ms` : '–'; r.cells[2].textContent = `${l.filter((x) => x === null || x > m + 180).length} / ${l.length}`
  }
  button.addEventListener('click', async () => {
    button.disabled = true; $('#copy').hidden = true; const was = button.textContent, all = places.map(() => [])
    await Promise.all(places.map(([, url]) => once(url).then(() => once(url)))) // to be connected takes longer
    for (let i = 0; i < rounds; i++) {
      button.textContent = `${i + 1} / ${rounds}`
      await Promise.all([...places.map(async ([, url], n) => { all[n].push(await once(url)); paint(rows[n], all[n]) }), new Promise((yes) => setTimeout(yes, 500))])
    }
    button.textContent = was; button.disabled = false; $('#copy').hidden = false
  })
  $('#copy').addEventListener('click', (e) => copy(rows.map((r) => [...r.cells].map((c) => c.textContent).join('  ')).join('\n'), e.target))
})()

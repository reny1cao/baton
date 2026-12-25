// Says what the page in Baton's window on a test Windows is doing.
fetch('http://localhost:9333/json').then((r) => r.json()).then((all) => {
  for (const x of all) console.log(x.type, x.url, x.title)
  const page = all.find((x) => x.type === 'page'), s = new WebSocket(page.webSocketDebuggerUrl)
  let n = 0
  const ask = (method, params) => s.send(JSON.stringify({ id: ++n, method, params }))
  s.onopen = () => { ask('Runtime.enable'); ask('Log.enable'); ask('Runtime.evaluate', { returnByValue: true, expression: '({ sees: document.visibilityState, size: [innerWidth, innerHeight, devicePixelRatio], rows: document.querySelectorAll(".row").length, text: document.body.innerText.slice(0, 200), browser: navigator.userAgent })' }) }
  s.onmessage = ({ data }) => { const d = JSON.parse(data); if (d.id === 3 || /exceptionThrown|entryAdded/.test(d.method)) console.log(JSON.stringify(d.result ?? d.params).slice(0, 900)); if (d.id === 3) setTimeout(() => process.exit(), 300) }
}).catch((e) => console.log('no page to look at:', e.message, e.cause?.code))
setTimeout(() => process.exit(), 8000)

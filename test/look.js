// Says what the page in Baton's window on a test Windows is doing. With an address it goes there, and says why not.
const to = process.argv[2]
fetch('http://localhost:9333/json').then((r) => r.json()).then((all) => {
  for (const x of all) console.log(x.type, x.url, x.title)
  const page = all.find((x) => x.type === 'page'), s = new WebSocket(page.webSocketDebuggerUrl)
  let n = 0, said = 0
  const ask = (method, params) => { s.send(JSON.stringify({ id: ++n, method, params })); return n }
  const state = { returnByValue: true, expression: '({ at: location.href, sees: document.visibilityState, size: [innerWidth, innerHeight, devicePixelRatio], rows: document.querySelectorAll(".row").length, text: document.body?.innerText.slice(0, 200), browser: navigator.userAgent })' }
  let last
  s.onopen = () => {
    for (const x of ['Runtime.enable', 'Log.enable', 'Network.enable', 'Page.enable', 'Page.getNavigationHistory']) ask(x)
    if (to && !page.url.startsWith(to)) { ask('Page.navigate', { url: to }); setTimeout(() => { last = ask('Runtime.evaluate', state) }, 5000) } else last = ask('Runtime.evaluate', state)
  }
  s.onmessage = ({ data }) => {
    const d = JSON.parse(data)
    if (++said < 40 && (d.id > 4 || /exceptionThrown|entryAdded|loadingFailed|frameNavigated/.test(d.method) || d.error)) console.log(d.method ?? d.id, JSON.stringify(d.result ?? d.params ?? d.error).slice(0, 900))
    if (d.id && d.id === last) setTimeout(() => process.exit(), 300)
  }
}).catch((e) => console.log('no page to look at:', e.message, e.cause?.code))
setTimeout(() => process.exit(), 12000)

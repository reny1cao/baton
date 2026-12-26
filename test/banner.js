// Uses the newest notification on the screen of a Mac: says what it is, presses it, or presses one of its buttons.
// With "wait" it looks until one comes. That is quicker than to start again, and a banner stays for only five seconds.
function run(args) {
  const center = Application('System Events').processes.whose({ bundleIdentifier: 'com.apple.notificationcenterui' })
  if (!center.length) return 'no notification center'
  let last = ''
  for (const end = Date.now() + (args[1] === 'wait' ? 25e3 : 0); ; delay(0.1)) {
    let x = 'no notification'
    try { x = once(center[0], args) } catch (e) { last = String(e) } // it went away while it was looked at
    if (/^(did|pressed|clicked)/.test(x) || Date.now() > end) return x === 'no notification' && last ? last + ', then none' : x
    if (x !== 'no notification') last = x
  }
}
function once(center, args) {
  const said = [], found = [], pause = () => args[1] === 'wait' && delay(1.2) // for the picture
  const look = (e, deep) => {
    let role = '', sub = '', words = []
    try { role = e.role() } catch { return }
    try { sub = e.subrole() } catch {}
    for (const f of ['title', 'description', 'value']) try { const x = e[f](); if (x) words.push(x) } catch {}
    let can = []
    try { can = e.actions().map((a) => [a.name(), a.description(), a]) } catch {}
    said.push('  '.repeat(deep) + [role, sub, words.join(' | '), can.map((a) => a[1] || a[0]).join(', ')].join(' ; '))
    found.push({ role, sub, words, can, e })
    try { for (const x of e.uiElements()) look(x, deep + 1) } catch {}
  }
  const all = center.windows(), own = args.length ? all.filter((w) => { try { return w.subrole() === 'AXSystemDialog' } catch { return false } }) : [] // the others are widgets
  for (const w of own.length ? own : all) look(w, 0)
  if (!args.length) return said.join('\n') || 'no window'
  const banner = found.find((x) => /Notification/.test(x.sub) && x.can.length) ?? (args[1] !== 'wait' && found.find((x) => x.can.some((a) => /Press/.test(a[0]))))
  if (!banner) return 'no notification'
  if (args[0] === 'press') { pause(); banner.can.find((a) => /Press/.test(a[0]))[2].perform(); return 'pressed' }
  for (const x of found) for (const a of x.can) if (a[1] === args[0] || a[0].split('\n')[0] === 'Name:' + args[0]) { pause(); a[2].perform(); return 'did ' + a[1] }
  const b = found.find((x) => x.role === 'AXButton' && x.words.includes(args[0]))
  if (b) { pause(); b.e.click(); return 'clicked' }
  return 'nothing called ' + args[0]
}

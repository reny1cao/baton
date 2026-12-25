// Uses the newest notification on the screen of a Mac: says what it is, presses it, or presses one of its buttons.
function run(args) {
  const center = Application('System Events').processes.whose({ bundleIdentifier: 'com.apple.notificationcenterui' })
  if (!center.length) return 'no notification center'
  const said = [], found = []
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
  for (const w of center[0].windows()) look(w, 0)
  if (!args.length) return said.join('\n') || 'no window'
  const banner = found.find((x) => /Notification/.test(x.sub) && x.can.length) ?? found.find((x) => x.can.some((a) => /Press/.test(a[0])))
  if (!banner) return 'no notification'
  if (args[0] === 'press') { banner.can.find((a) => /Press/.test(a[0]))[2].perform(); return 'pressed' }
  for (const x of found) for (const a of x.can) if (a[1] === args[0] || a[0].split('\n')[0] === 'Name:' + args[0]) { a[2].perform(); return 'did ' + a[1] }
  const b = found.find((x) => x.role === 'AXButton' && x.words.includes(args[0]))
  if (b) { b.e.click(); return 'clicked' }
  return 'nothing called ' + args[0]
}

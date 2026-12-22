// macOS shows a notification under the name and icon of the app that sends it.
// A plain `osascript` counts as Script Editor, so this makes a tiny Baton.app
// with tools every Mac has. It does one thing and is not running in between.

import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

// The text comes from other people, so it arrives as data, in variables.
// Without a title there is nothing to say: that is a click on an old notification.
const SCRIPT = `ObjC.import('Foundation')
function run() {
  const get = (k) => { const v = $.NSProcessInfo.processInfo.environment.objectForKey(k); return v.isNil() ? '' : v.js }
  if (!get('BATON_TITLE')) return
  const app = Application.currentApplication()
  app.includeStandardAdditions = true
  app.displayNotification(get('BATON_BODY'), { withTitle: get('BATON_TITLE') })
}
`
export const BUNDLE_ID = 'io.github.reny1cao.baton'
const RECIPE = '2'
const LSREGISTER = '/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister'

/**
 * Makes Baton.app in `dir`, unless this very one is there, and returns the program
 * inside it. Made again only when something changed: macOS may ask for permission
 * once more after that.
 */
export const macApp = (dir: string, icon: string): string => {
  const app = join(dir, 'Baton.app')
  const mark = createHash('sha256').update(RECIPE).update(SCRIPT).update(readFileSync(icon)).digest('hex')
  const inside = (root: string, ...p: string[]): string => join(root, 'Contents', ...p)
  const program = inside(app, 'MacOS', 'applet')
  const markIn = inside(app, 'Resources', 'made-from.txt')
  if (existsSync(program) && existsSync(markIn) && readFileSync(markIn, 'utf8') === mark) return program

  mkdirSync(dir, { recursive: true, mode: 0o700 })
  // Built beside it and moved in, so nobody starts half an app.
  const tmp = mkdtempSync(join(dir, 'app-'))
  try {
    const next = join(tmp, 'Baton.app')
    const run = (cmd: string, ...args: string[]): void => void execFileSync(cmd, args, { stdio: ['ignore', 'ignore', 'pipe'], timeout: 20_000 })
    writeFileSync(join(tmp, 'notify.js'), SCRIPT)
    run('osacompile', '-l', 'JavaScript', '-o', next, join(tmp, 'notify.js'))
    const plist = inside(next, 'Info.plist')
    run('plutil', '-replace', 'CFBundleIdentifier', '-string', BUNDLE_ID, plist)
    // macOS keeps showing the old icon of an app whose version did not change.
    for (const key of ['CFBundleShortVersionString', 'CFBundleVersion']) run('plutil', '-replace', key, '-string', `1.${parseInt(mark.slice(0, 6), 16)}`, plist)
    // No Dock icon while it runs.
    run('plutil', '-replace', 'LSUIElement', '-bool', 'true', plist)
    // The script icon is also in a catalog, which would win over ours.
    if (existsSync(inside(next, 'Resources', 'Assets.car'))) {
      run('plutil', '-remove', 'CFBundleIconName', plist)
      rmSync(inside(next, 'Resources', 'Assets.car'))
    }
    copyFileSync(icon, inside(next, 'Resources', 'applet.icns'))
    writeFileSync(inside(next, 'Resources', 'made-from.txt'), mark)
    run('codesign', '--force', '--sign', '-', next)
    rmSync(app, { recursive: true, force: true })
    renameSync(next, app)
    // Tells macOS now. By itself it looks only after the first notification is out.
    try { run(LSREGISTER, '-f', app) } catch { /* then the next one has the right icon */ }
  } finally {
    rmSync(tmp, { recursive: true, force: true })
  }
  return program
}

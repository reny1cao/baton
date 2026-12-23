#!/usr/bin/env node
// The first version of Baton ran on Node and updated itself with npx. This
// takes its place once: it fetches the program that replaced it and starts that.
import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'

const base = '@BASE@'
const windows = process.platform === 'win32'
const file = `baton-${windows ? 'windows' : process.platform}-${process.arch === 'x64' ? 'amd64' : process.arch}${windows ? '.exe' : ''}`
const get = async (name) => {
  const r = await fetch(`${base}/${name}`)
  if (!r.ok) throw new Error(`${base}/${name} answered ${r.status}`)
  return Buffer.from(await r.arrayBuffer())
}
const dir = join(process.env.BATON_HOME || join(homedir(), '.baton'), 'bin')
const program = join(dir, `new-${process.pid}${windows ? '.exe' : ''}`)
try {
  const [data, sums] = await Promise.all([get(file), get('SHA256SUMS')])
  if (!sums.toString().split('\n').includes(`${createHash('sha256').update(data).digest('hex')}  ${file}`)) throw new Error('the download is damaged')
  mkdirSync(dir, { recursive: true, mode: 0o700 })
  writeFileSync(program, data, { mode: 0o700 })
  const args = process.argv[2] === 'update' ? ['setup'] : process.argv.slice(2)
  process.exitCode = spawnSync(program, args, { stdio: 'inherit' }).status ?? 1
} catch (e) {
  console.error(`Baton could not be updated: ${e.message}`)
  process.exitCode = 1
} finally {
  rmSync(program, { force: true })
}

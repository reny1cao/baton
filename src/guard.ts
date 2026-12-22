// Stops credentials leaving in a message or a file. Applies to everything sent,
// whether a person or an agent wrote it.

import { basename } from 'node:path'

const PATTERNS: [string, RegExp][] = [
  ['a private key', /-----BEGIN (?:[A-Z]+ )*PRIVATE KEY(?: BLOCK)?-----/],
  ['an AWS access key', /\b(?:AKIA|ASIA)[0-9A-Z]{16}\b/],
  ['a GitHub token', /\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{60,})\b/],
  ['a GitLab token', /\bglpat-[A-Za-z0-9_-]{20,}/],
  ['an API key', /\bsk-(?:ant-|proj-|live-|or-)?[A-Za-z0-9_-]{24,}/],
  ['a Stripe key', /\b[rs]k_live_[A-Za-z0-9]{20,}/],
  ['a Slack token', /\bxox[abeoprs]-[A-Za-z0-9-]{10,}/],
  ['a Google API key', /\bAIza[0-9A-Za-z_-]{35}\b/],
  ['an npm token', /\bnpm_[A-Za-z0-9]{36}\b/],
  ['a team server password', /\bapp_[a-z0-9]{30,}\b/],
  ['a signed token (JWT)', /\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}/],
  ['a password in a URL', /\b[a-z][a-z0-9+.-]*:\/\/[^\s:/@]+:(?!\*+@|x+@|<|\$|\{|password@|pass@|secret@)[^\s@/]{6,}@/i],
]
const ASSIGNED = /\b[A-Z0-9_.-]*(?:password|passwd|secret|token|api[_-]?key|access[_-]?key)["']?\s*[:=]\s*["']?([^\s"',;]{12,})/gi
const PLACEHOLDER = /^(?:[<${*x.]|your|example|changeme|placeholder|process\.|env\.|os\.|config\.|redacted)/i

// Shannon entropy in bits per character: random keys score high, words and paths low.
const entropy = (s: string): number => {
  const n = new Map<string, number>()
  for (const c of s) n.set(c, (n.get(c) ?? 0) + 1)
  return -[...n.values()].reduce((sum, k) => sum + (k / s.length) * Math.log2(k / s.length), 0)
}

/** What kind of secret the text holds, or null. Never returns the secret. */
export const findSecret = (text: string): string | null => {
  for (const [what, re] of PATTERNS) if (re.test(text)) return what
  for (const m of text.matchAll(ASSIGNED)) {
    const v = m[1] ?? ''
    if (!PLACEHOLDER.test(v) && /\d/.test(v) && /[a-z]/i.test(v) && !/[()[\]]/.test(v) && entropy(v) > 3.2) return 'something that looks like a password or token'
  }
  return null
}

const SECRET_FILE = /^(?:\.env(?:\..+)?|\.netrc|\.npmrc|\.pypirc|\.pgpass|id_(?:rsa|dsa|ecdsa|ed25519)|credentials(?:\.json)?|.*\.(?:pem|key|p12|pfx|keystore|jks|kdbx))$/i
const SAFE_FILE = /^\.env\.(?:example|sample|template|dist)$/i
export const isSecretFile = (path: string): boolean => SECRET_FILE.test(basename(path)) && !SAFE_FILE.test(basename(path))

export class SecretError extends Error {}

export const assertNoSecret = (text: string, where: string): void => {
  const what = findSecret(text)
  if (what) throw new SecretError(`Not sent: ${where} contains ${what}. Remove it and say where the teammate can get their own copy.`)
}

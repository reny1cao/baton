// One self-contained file: the CLI, the MCP server and the hub. No runtime
// dependencies, so joining a team never runs an install step.
import { build } from 'esbuild'
import { chmodSync, readFileSync } from 'node:fs'

const { version } = JSON.parse(readFileSync('package.json', 'utf8'))
await build({
  entryPoints: ['src/cli.ts'],
  outfile: 'dist/baton.mjs',
  bundle: true,
  platform: 'node',
  format: 'esm',
  target: 'node20',
  define: { BATON_VERSION: JSON.stringify(version) },
  banner: {
    js: "#!/usr/bin/env node\nimport { createRequire as __cr } from 'node:module'; const require = __cr(import.meta.url);",
  },
  legalComments: 'linked',
  // jsonc-parser's default entry is UMD, which esbuild cannot follow.
  mainFields: ['module', 'main'],
})
chmodSync('dist/baton.mjs', 0o755)

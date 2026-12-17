import { createHash } from 'node:crypto'
import { execFileSync } from 'node:child_process'

export function controlFixture(repository, action, timeout) {
  const { PATH, ADDP_ONLINE_FIXTURE_CONTROL } = process.env
  const output = execFileSync('python3', ['-I', 'scripts/test/online_browser.py', 'request', action], {
    cwd: repository, env: { PATH, ADDP_ONLINE_FIXTURE_CONTROL }, timeout, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit']
  })
  if (output) return JSON.parse(output)
}

export function containsFixtureCredential(result, fingerprints) {
  const text = JSON.stringify(result)
  // Include overlapping candidates so adjacent hex digits cannot hide a leaked value.
  for (const [, value] of text.matchAll(/(?=([0-9a-f]{48}))/g)) {
    if (fingerprints.includes(createHash('sha256').update(value).digest('hex'))) return true
  }
  return false
}

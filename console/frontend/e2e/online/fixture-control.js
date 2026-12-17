import { execFileSync } from 'node:child_process'

// Helpers that operate on a disposable database do not need browser logins.
export function fixtureEnvironment(...inputs) {
  const keys = ['PATH', 'HOME', 'TMPDIR', 'DOCKER_HOST', 'DOCKER_CONTEXT', 'DOCKER_CONFIG',
    'DOCKER_CERT_PATH', 'DOCKER_TLS_VERIFY', 'GITHUB_ACTIONS', 'ONLINE_SUITE',
    'ADDP_ONLINE_SECRET_DIR', 'ADDP_ONLINE_ARTIFACT_DIR', 'ADDP_ONLINE_TEST_RUN_ID',
    'ADDP_ONLINE_HOSTED', 'ADDP_ONLINE_OWNER_MANAGED', ...inputs]
  return Object.fromEntries(keys.filter(key => process.env[key] !== undefined).map(key => [key, process.env[key]]))
}

export function controlFixture(repository, action) {
  const { PATH, ADDP_ONLINE_FIXTURE_CONTROL } = process.env
  execFileSync('python3', ['-I', 'scripts/test/online_browser.py', 'request', action], {
    cwd: repository, env: { PATH, ADDP_ONLINE_FIXTURE_CONTROL }, stdio: 'inherit'
  })
}

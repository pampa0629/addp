const settled = new Set(['success', 'failed', 'timeout'])
const states = new Set([...settled, 'pending', 'running', 'cancelled'])

function summarize(sample, number) {
  const runs = sample?.recent
  if (sample?.number !== number || !Number.isSafeInteger(sample.revision) || sample.revision < 1 ||
      !Array.isArray(runs) || runs.length > 20 || Boolean(runs.length) !== Boolean(sample.first)) throw new Error()
  for (const run of [...runs, sample.first].filter(item => item !== undefined)) {
    if (!states.has(run?.status) || !run.execution_id || !Number.isFinite(Date.parse(run.created_at))) throw new Error()
  }
  const completed = runs.filter(r => settled.has(r.status))
  const success = completed.filter(r => r.status === 'success').length
  const durations = completed.map(r => r.duration_ms).filter(n => Number.isSafeInteger(n) && n >= 0)
  const cancelled = runs.filter(r => r.status === 'cancelled').length
  return {
    ...sample, success, total: completed.length, cancelled, active: runs.length - completed.length - cancelled,
    rate: completed.length ? Math.round(1000 * success / completed.length) / 10 : null,
    average: durations.length ? Math.round(durations.reduce((a, b) => a + b) / durations.length) : null,
    timed: durations.length
  }
}

export function releaseSamples(data, number, revision) {
  const current = summarize(data?.current, number)
  if (revision != null && current.revision !== revision) throw new Error()
  if (!data.previous) return [current]
  if (number <= 1) throw new Error()
  return [current, summarize(data.previous, number - 1)]
}

import { executionFailurePresentation } from '../../../../common-frontend/basic/src/utils/executionFailure.mjs'

export const waitForScanRuns = async (runs, waitForRun, hooks = {}) => {
  const results = []
  for (let index = 0; index < runs.length; index += 1) {
    const run = runs[index]
    try {
      const completed = await waitForRun(run, latest => {
        hooks.onProgress?.({ run: latest, index, total: runs.length })
      })
      results.push({ run: completed, error: null })
    } catch (error) {
      results.push({ run: error?.run || run, error })
    }
    hooks.onSettled?.({ index, total: runs.length })
  }
  return results
}

// Use the same safe diagnostic projection as Manager and Monitor.
export const scanRunFailureSamples = (run, error, t) => [{
  target: '',
  message: executionFailurePresentation(run?.error_details, t).reason
}]

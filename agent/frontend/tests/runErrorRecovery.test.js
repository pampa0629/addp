import { describe, expect, it } from 'vitest'
import { canRetryRunError, runErrorRecoveryAction } from '../src/utils/runErrorRecovery'

describe('run error recovery boundaries', () => {
  it('allows explicit retry only for connection and inference interruptions', () => {
    expect(runErrorRecoveryAction('client_disconnected')).toBe('retry')
    expect(runErrorRecoveryAction('inference_upstream_unavailable')).toBe('retry')
    expect(canRetryRunError('runtime_process_lost')).toBe(false)
  })

  it('uses a new request for owner and business condition failures', () => {
    expect(runErrorRecoveryAction('owner_api_error')).toBe('new_request')
    expect(runErrorRecoveryAction('platform_condition_unsatisfied')).toBe('new_request')
    expect(runErrorRecoveryAction('unknown_error')).toBe('inspect')
  })
})

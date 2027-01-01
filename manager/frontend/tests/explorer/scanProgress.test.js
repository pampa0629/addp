import { createI18n } from 'vue-i18n'
import zh from '../../src/i18n/zh-cn.json'
import en from '../../src/i18n/en.json'
import { describe, expect, it } from 'vitest'
import { scanProgressView, formatScanBytes } from '../../src/utils/scanProgress.js'

const t = (key, params) => `${key}:${JSON.stringify(params || {})}`
const now = Date.parse('2026-10-14T08:00:00Z')
const snapshot = { phase: 'processing', files_discovered: 19238, directories_discovered: 172,
  files_total_known: true, items_planned: 100, items_total_known: true,
  items_completed: 20, items_succeeded: 19, items_failed: 1,
  current_path: '3d/large.obj', operation: 'hashing', current_bytes_read: 1048576, current_bytes_total: 1073741824,
  last_progress_at: '2026-10-14T07:59:20Z' }

describe('scan progress observations', () => {
  it('keeps unknown totals indeterminate regardless of the old target percentage', () => {
    const view = scanProgressView({ status: 'running', progress: 10,
      scan_progress: { ...snapshot, phase: 'discovering', items_total_known: false, files_total_known: false } }, t, now)
    expect(view.indeterminate).toBe(true)
    expect(view.percent).toBe(0)
    expect(view.lines.join(' ')).toContain('19238')
  })
  it('counts logical items and current-file bytes, and ignores lease updated_at for inactivity', () => {
    const view = scanProgressView({ status: 'running', progress: 10, started_at: '2026-10-14T07:00:00Z',
      updated_at: '2026-10-14T08:00:00Z', scan_progress: snapshot }, t, now)
    expect(view.percent).toBe(20)
    expect(view.indeterminate).toBe(false)
    expect(view.stale).toBe(true)
    expect(view.timing).toContain('01:00:00')
    expect(view.timing).toContain('00:40')
    expect(view.lines.join(' ')).toContain('1.0 MiB')
    expect(view.lines.join(' ')).toContain('1.0 GiB')
  })
  it('shows confirmed cleanup batches independently of item processing', () => {
    const view = scanProgressView({ status: 'running', scan_progress: { ...snapshot, operation: 'cleaning_index',
      index_cleanup_total: 205, index_cleanup_completed: 100, index_cleanup_failed: 100 } }, t, now)
    expect(view.percent).toBe(20)
    expect(view.lines.join(' ')).toContain('"completed":100,"total":205,"failed":100')
    expect(view.lines.join(' ')).toContain('operation.cleaning_index')
    expect(view.lines.join(' ')).not.toContain('1.0 MiB')
  })
  it('shows real attribute range reads without changing item or fingerprint progress', () => {
    const run = { status: 'running', scan_progress: { ...snapshot, operation: 'enriching',
      current_range_bytes_read: 229376, current_ranges_read: 4096,
      last_progress_at: new Date(now).toISOString() } }
    const view = scanProgressView(run, t, now)
    expect(view.percent).toBe(20)
    expect(view.stale).toBe(false)
    expect(view.lines.join(' ')).toContain('rangeReads:{"read":"224.0 KiB","ranges":4096}')
    expect(view.lines.join(' ')).not.toContain('1.0 MiB')
    expect(scanProgressView({ ...run, scan_progress: { ...run.scan_progress, operation: 'hashing' } }, t, now).lines.join(' ')).not.toContain('rangeReads')
  })
  it('never reports completion before success or fabricates 100 percent on failure', () => {
    const run = { status: 'running', scan_progress: { ...snapshot, items_completed: 100, items_succeeded: 99 } }
    expect(scanProgressView(run, t).percent).toBe(99)
    expect(scanProgressView({ ...run, status: 'failed' }, t).percent).toBe(99)
    expect(scanProgressView({ ...run, status: 'success' }, t).percent).toBe(100)
    expect(scanProgressView({ status: 'failed', progress: 41 }, t).percent).toBe(41)
    expect(formatScanBytes(0)).toBe('0 B')
    const empty = scanProgressView({ status: 'running', scan_progress: { ...snapshot, items_planned: 0, items_completed: 0 } }, t)
    expect(empty.totalKnown).toBe(true)
    expect(empty.indeterminate).toBe(true)
    expect(empty.percent).toBe(0)
  })
})

describe('Git scan results', () => {
  const run = {
    status: 'success', execution_time_ms: 2788,
    started_at: '2026-10-14T07:59:57.000Z', completed_at: '2026-10-14T08:00:00Z',
    scan_progress: {
      phase: 'finalizing', files_total_known: true, files_discovered: 0, directories_discovered: 1,
      items_total_known: true, items_planned: 0, items_completed: 0, items_failed: 0, items_succeeded: 0,
      git_changes: { added: 0, modified: 0, deleted: 0, unchanged: 71 }
    }
  }
  const translate = (locale) => createI18n({ legacy: false, locale, messages: { zh, en } }).global.t
  it('shows the verified inventory and execution time even when no files need reading', () => {
    const view = scanProgressView(run, translate('zh'), now)
    expect(view.percent).toBe(100)
    expect(view.lines).toEqual(['共 71 个文件', '新增 0，变更 0，删除 0，未变化 71'])
    expect(view.timing).toBe('耗时 2.79 秒')
    expect(scanProgressView(run, translate('en')).lines.join(' ')).toContain('71 unchanged')
  })
  it('excludes deleted paths and explicitly reports files without a comparison baseline', () => {
    const scan_progress = { ...run.scan_progress, git_changes: { added: 2, modified: 1, deleted: 5, unchanged: 3, uncompared: 1 } }
    const view = scanProgressView({ ...run, scan_progress, execution_time_ms: undefined }, translate('zh'))
    expect(view.lines).toEqual(['共 7 个文件', '新增 2，变更 1，删除 5，未变化 3', '无法比较 1 个文件'])
    expect(view.timing).toBe('耗时 3.00 秒')
  })
  it('keeps failed, unfinished and older scans on the progress view', () => {
    for (const status of ['running', 'failed', 'cancelled']) {
      expect(scanProgressView({ ...run, status }, translate('zh')).lines.join(' ')).not.toContain('未变化')
    }
    const legacy = { ...run.scan_progress, git_changes: undefined }
    expect(scanProgressView({ ...run, scan_progress: legacy }, translate('zh')).lines.join(' ')).toContain('文件总数')
  })
})

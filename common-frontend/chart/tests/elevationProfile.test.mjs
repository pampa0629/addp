import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { buildElevationProfileOption, elevationProfileSeries } from '../src/elevationProfile.mjs'

const sample = (line, distance, elevation, status = 'ok') => ({
  route_id: line, distance_m: distance, elevation_m: elevation, sample_status: status,
})

test('renders distinct metric lines with nonuniform distances, gaps and isolated valid points', () => {
  const rows = [
    sample('A', 12.5, 14), sample('B', 7, null, 'outside'), sample('A', 0, -3.048),
    sample('B', 0, 0), sample('A', 5, null, 'nodata'), sample('B', 8, 2),
    sample('A', 2, 0), sample('A', 15, 18),
  ]
  const original = structuredClone(rows)
  const series = elevationProfileSeries(rows, 'route_id')
  assert.deepEqual(series.map(line => [line.name, line.connectNulls, line.showSymbol, line.data]), [
    ['A', false, true, [[0,-3.048],[2,0],[5,null],[12.5,14],[15,18]]],
    ['B', false, true, [[0,0],[7,null],[8,2]]],
  ])
  assert.deepEqual(rows, original)
  const option = buildElevationProfileOption(series, { distance: '沿线距离（m）', elevation: '高程（m）' }, 'zh-cn', {})
  assert.deepEqual([option.xAxis.type, option.xAxis.name, option.xAxis.min, option.yAxis.type, option.yAxis.name],
    ['value','沿线距离（m）',0,'value','高程（m）'])
  assert.equal(option.tooltip.formatter({ seriesName:'A', value:[12.5,14] }), 'A\n沿线距离（m）: 12.5\n高程（m）: 14')
})

test('accepts empty and all-invalid lines and rejects ambiguous or incomplete samples', () => {
  assert.deepEqual(elevationProfileSeries([], 'route_id'), [])
  assert.deepEqual(elevationProfileSeries([sample('A',0,null,'nodata')], 'route_id')[0].data,[[0,null]])
  for (const rows of [
    [sample('',0,2)], [sample('A',1,3)], [sample('A',0,1), sample('A',0,2)],
    [sample('A',0,null)], [sample('A',0,0,'nodata')], [sample('A',0,null,'unknown')],
    [sample('A',0,'5')], [sample('A','0',5)], [sample('A',0,Infinity)],
    [sample(1,0,2), sample('1',0,3)], [sample(2**53,0,3)],
    Array.from({length:1001},(_, i) => sample('A',i,i)),
  ]) assert.equal(elevationProfileSeries(rows, 'route_id'), null)
  assert.equal(elevationProfileSeries([sample('A',0,3)], 'missing'), null)
})

test('profile renderer stays in the shared chart package with one canvas lifecycle', () => {
  const read = path => readFileSync(new URL(path, import.meta.url), 'utf8')
  assert.match(read('../src/index.js'), /export \{ default as ElevationProfileChart \}/)
  const source = read('../src/ElevationProfileChart.vue')
  assert.match(source, /useChartCanvas\(element/)
  assert.match(read('../src/ChartRenderer.vue'), /useChartCanvas\(element/)
  assert.doesNotMatch(source, /\/manager\/preview|useRouter|useAuthStore|echarts\.init/)
  const owner = read('../../../manager/frontend/src/components/explorer/ElevationProfilePreview.vue')
  assert.match(owner, /import\('@common-ui-chart\/ElevationProfileChart.vue'\)/)
  assert.doesNotMatch(owner, /connectNulls|type: 'line'|echarts/)
})

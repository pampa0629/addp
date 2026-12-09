export const ELEVATION_PROFILE_LIMIT = 1000
export const ELEVATION_PROFILE_FIELDS = ['distance_m', 'elevation_m', 'sample_status']

export function elevationProfileSeries(rows, lineField) {
  if (!Array.isArray(rows) || rows.length > ELEVATION_PROFILE_LIMIT || !lineField ||
      ELEVATION_PROFILE_FIELDS.includes(lineField)) return null
  const groups = new Map()
  for (const row of rows) {
    const id = Object.hasOwn(row ?? {}, lineField) ? row[lineField] : null
    const validId = (typeof id === 'string' && id.trim()) || typeof id === 'boolean' ||
      (Number.isFinite(id) && (!Number.isInteger(id) || Number.isSafeInteger(id)))
    const distance = row?.distance_m
    const elevation = row?.elevation_m
    const state = row?.sample_status
    if (!validId || !Number.isFinite(distance) || distance < 0 ||
        !(state === 'ok' ? Number.isFinite(elevation) :
          ['nodata', 'outside'].includes(state) && elevation === null)) return null
    if (!groups.has(id)) groups.set(id, [])
    groups.get(id).push([distance, elevation])
  }
  const series = []
  const names = new Set()
  for (const [id, points] of groups) {
    const name = String(id)
    points.sort((left, right) => left[0] - right[0])
    if (names.has(name) || points[0][0] !== 0 ||
        points.some(([distance], index) => index > 0 && distance === points[index - 1][0])) return null
    names.add(name)
    series.push({ name, type: 'line', connectNulls: false, showSymbol: true, data: points })
  }
  return series
}

export function buildElevationProfileOption(series, labels, locale, theme) {
  const axisStyle = {
    nameTextStyle: { color: theme.secondaryTextColor },
    axisLabel: { color: theme.secondaryTextColor },
    axisLine: { lineStyle: { color: theme.borderColor } },
    splitLine: { lineStyle: { color: theme.splitLineColor } },
  }
  const tooltipNumber = new Intl.NumberFormat(locale, { maximumSignificantDigits: 17 })
  return {
    animation: false,
    textStyle: { color: theme.textColor },
    grid: { top: 25, bottom: 70, left: 42, right: 16, containLabel: true },
    legend: { type: 'scroll', bottom: 0, textStyle: { color: theme.textColor } },
    xAxis: { ...axisStyle, type: 'value', min: 0, name: labels.distance, nameLocation: 'middle', nameGap: 28 },
    yAxis: { ...axisStyle, type: 'value', scale: true, name: labels.elevation, nameLocation: 'middle', nameGap: 40 },
    tooltip: {
      trigger: 'item', renderMode: 'richText', textStyle: { color: theme.textColor },
      backgroundColor: theme.backgroundColor, borderColor: theme.borderColor,
      formatter({ seriesName, value: [distance, elevation] }) {
        return [
          seriesName,
          `${labels.distance}: ${tooltipNumber.format(distance)}`,
          `${labels.elevation}: ${tooltipNumber.format(elevation)}`,
        ].join('\n')
      },
    },
    series,
  }
}

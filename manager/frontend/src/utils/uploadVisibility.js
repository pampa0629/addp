function locatorIdentity(locator) {
  if (!locator) return ''
  try {
    const url = new URL(locator)
    const type = url.searchParams.get('type') || ''
    return `${url.protocol}//${url.host}${url.pathname}?type=${type}`
  } catch {
    return String(locator)
  }
}

export function uploadedLocatorsVisible(children, expectedLocators) {
  const visible = new Set(
    (children || [])
      .map(child => locatorIdentity(child?.locator))
      .filter(Boolean)
  )
  return (expectedLocators || [])
    .map(locatorIdentity)
    .filter(Boolean)
    .every(locator => visible.has(locator))
}

const CHANNEL_NAME = 'addp-auth-session'
const REFRESH_LOCK_NAME = 'addp-auth-refresh'
const CONTEXT_SWITCH_LOCK_NAME = 'addp-auth-context-switch'
const FALLBACK_LOCK_KEY = 'addp-auth-refresh-lock'
const FALLBACK_CONTEXT_SWITCH_LOCK_KEY = 'addp-auth-context-switch-lock'
const PROTOCOL = 'addp-auth/v1'
const ROTATION_MARKER_KEY = 'addp-auth-rotation-marker'
const REFRESH_EARLY_MS = 60_000
const FALLBACK_LOCK_TTL_MS = 15_000
const PARENT_REQUEST_RETRY_MS = 250
const COORDINATOR_REQUEST_TTL_MS = 10_000
const PEER_BOOTSTRAP_WAIT_MS = 50
const PEER_ROTATION_WAIT_MS = 250

let runtimeToken = null
let runtimeExpiresAt = 0
let runtimeRotationMarker = null
const runtimeListeners = new Set()

function now() {
  return Date.now()
}

function randomID() {
  if (globalThis.crypto?.randomUUID) return globalThis.crypto.randomUUID()
  return `${now()}-${Math.random().toString(36).slice(2)}`
}

function isBrowser() {
  return typeof window !== 'undefined' && typeof document !== 'undefined'
}

function isEmbedded() {
  return isBrowser() && window.self !== window.top
}

function parentOrigin() {
  if (!isEmbedded() || !document.referrer) return null
  try {
    return new URL(document.referrer).origin
  } catch {
    return null
  }
}

function notifyRuntimeListeners(source) {
  const snapshot = {
    token: runtimeToken,
    expiresAt: runtimeExpiresAt,
    source
  }
  runtimeListeners.forEach((listener) => listener(snapshot))
}

function applyRuntimeToken(token, expiresAt, source = 'local') {
  runtimeToken = token || null
  runtimeExpiresAt = token ? Number(expiresAt || 0) : 0
  notifyRuntimeListeners(source)
}

export function getAccessToken() {
  return runtimeToken
}

export function getAccessTokenExpiresAt() {
  return runtimeExpiresAt
}

export function subscribeAccessToken(listener) {
  runtimeListeners.add(listener)
  return () => runtimeListeners.delete(listener)
}

export function setRuntimeAccessToken(token, expiresAt = 0) {
  applyRuntimeToken(token, expiresAt, 'runtime-provider')
}

export function clearRuntimeAccessToken() {
  applyRuntimeToken(null, 0, 'runtime-provider')
}

function isUsableToken(token = runtimeToken, expiresAt = runtimeExpiresAt, marginMs = 5_000) {
  return Boolean(token) && (!expiresAt || expiresAt > now() + marginMs)
}

function isAuthFailure(error) {
  return error?.response?.status === 401 || error?.status === 401
}

function errorStatus(error) {
  const status = Number(error?.response?.status || error?.status || 0)
  return Number.isInteger(status) && status > 0 ? status : 0
}

function createSessionError(message, code, status = 0) {
  const error = new Error(message)
  error.code = code
  if (status) error.status = status
  return error
}

function createChannel(onMessage) {
  if (!isBrowser() || typeof BroadcastChannel === 'undefined' || isEmbedded()) return null
  const channel = new BroadcastChannel(CHANNEL_NAME)
  channel.addEventListener('message', (event) => onMessage(event.data))
  return channel
}

function readFallbackLock(key) {
  try {
    const value = localStorage.getItem(key)
    return value ? JSON.parse(value) : null
  } catch {
    return null
  }
}

function writeFallbackLock(key, value) {
  try {
    localStorage.setItem(key, JSON.stringify(value))
    return true
  } catch {
    return false
  }
}

function removeFallbackLock(key, owner) {
  try {
    const current = readFallbackLock(key)
    if (current?.owner === owner) localStorage.removeItem(key)
  } catch {
    // A failed cleanup only leaves an expiring coordination lease.
  }
}

function wait(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

function readRotationMarker() {
  if (!isBrowser()) return null
  try {
    const value = localStorage.getItem(ROTATION_MARKER_KEY)
    if (!value) return null
    const marker = JSON.parse(value)
    if (!Number.isSafeInteger(marker?.sequence) || typeof marker.id !== 'string' || !marker.id) return null
    return marker
  } catch {
    return null
  }
}

function writeRotationMarker(marker) {
  if (!isBrowser()) return
  try {
    localStorage.setItem(ROTATION_MARKER_KEY, JSON.stringify(marker))
  } catch {
    // The marker is an optimization for cross-tab coordination. The refresh lock remains authoritative.
  }
}

function nextRotationMarker() {
  const previous = readRotationMarker()
  const marker = {
    sequence: (previous?.sequence || 0) + 1,
    id: randomID()
  }
  writeRotationMarker(marker)
  return marker
}

function isNewerRotationMarker(candidate, observed) {
  if (!candidate || !Number.isSafeInteger(candidate.sequence) || typeof candidate.id !== 'string') return false
  if (!observed || !Number.isSafeInteger(observed.sequence) || typeof observed.id !== 'string') return true
  return candidate.sequence > observed.sequence || (
    candidate.sequence === observed.sequence && candidate.id > observed.id
  )
}

async function withFallbackLock(key, owner, callback) {
  const deadline = now() + FALLBACK_LOCK_TTL_MS
  while (now() < deadline) {
    const current = readFallbackLock(key)
    if (!current || current.expiresAt <= now()) {
      const lease = { owner, expiresAt: now() + FALLBACK_LOCK_TTL_MS }
      if (writeFallbackLock(key, lease)) {
        await wait(25)
        if (readFallbackLock(key)?.owner === owner) {
          try {
            return await callback()
          } finally {
            removeFallbackLock(key, owner)
          }
        }
      }
    }
    await wait(50)
  }
  throw new Error('auth_refresh_lock_timeout')
}

async function withNamedLock(lockName, fallbackKey, owner, callback) {
  if (isBrowser() && navigator.locks?.request) {
    return navigator.locks.request(lockName, { mode: 'exclusive' }, callback)
  }
  return withFallbackLock(fallbackKey, owner, callback)
}

async function withRefreshLock(owner, callback) {
  return withNamedLock(REFRESH_LOCK_NAME, FALLBACK_LOCK_KEY, owner, callback)
}

async function withContextSwitchLock(owner, callback) {
  return withRefreshLock(owner, () => withNamedLock(
    CONTEXT_SWITCH_LOCK_NAME,
    FALLBACK_CONTEXT_SWITCH_LOCK_KEY,
    owner,
    callback
  ))
}

function moduleConsolePath(moduleName, pathname) {
  const path = pathname || '/'
  if (!moduleName || moduleName === 'console' || path.startsWith('/module-ui/') || path.startsWith('/portal/')) return path
  if (moduleName === 'portal') return path === '/' ? '/portal/' : `/portal${path}`
  if (moduleName === 'workbench' && (path === '/data-apps' || path.startsWith('/data-apps/'))) return path
  return `/module-ui/${moduleName}${path === '/' ? '/' : path}`
}

function redirectToConsoleOwner({ consoleOrigin, moduleName }) {
  if (!isBrowser() || window.self !== window.top || !consoleOrigin || window.location.origin === consoleOrigin) return false
  const target = new URL(window.location.href)
  const owner = new URL(consoleOrigin)
  target.protocol = owner.protocol
  target.host = owner.host
  target.pathname = moduleConsolePath(moduleName, target.pathname)
  target.search = window.location.search
  target.hash = window.location.hash
  window.location.replace(target.toString())
  return true
}

export function createBrowserAuthSession({
  refresh,
  revoke,
  switchContext,
  consoleOrigin = '',
  moduleName = '',
  allowStandalone = false
} = {}) {
  const instanceID = randomID()
  let refreshPromise = null
  let initializePromise = null
  let proactiveTimer = null
  let disposed = false
  let tokenRequestResolvers = new Map()
  let parentRequestResolvers = new Map()

  const broadcast = (message) => channel?.postMessage({ ...message, sender: instanceID })

  const publishToken = (token, expiresAt, source = 'local', broadcastEvent = true, rotationMarker = null) => {
    if (token && rotationMarker) runtimeRotationMarker = rotationMarker
    applyRuntimeToken(token, expiresAt, source)
    scheduleProactiveRefresh()
    if (broadcastEvent && !isEmbedded()) {
      broadcast({ type: 'token', token, expiresAt, ...(rotationMarker ? { rotationMarker } : {}) })
    }
  }

  const clearToken = ({ broadcastEvent = true, source = 'local' } = {}) => {
    applyRuntimeToken(null, 0, source)
    if (proactiveTimer) clearTimeout(proactiveTimer)
    proactiveTimer = null
    if (broadcastEvent && !isEmbedded()) broadcast({ type: 'logout' })
  }

  const publishContextToken = (token, expiresAt) => {
    const rotationMarker = nextRotationMarker()
    runtimeRotationMarker = rotationMarker
    applyRuntimeToken(token, expiresAt, 'context-switch')
    scheduleProactiveRefresh()
    if (!isEmbedded()) broadcast({ type: 'context_changed', token, expiresAt, rotationMarker })
  }

  const onChannelMessage = (message) => {
    if (!message || message.sender === instanceID) return
    if (message.type === 'token' && message.token) {
      if (message.requestId) {
        tokenRequestResolvers.get(message.requestId)?.(
          message.token,
          Number(message.expiresAt || 0),
          false,
          message.rotationMarker || null
        )
        return
      }
      const marker = message.rotationMarker || null
      if (!marker || isNewerRotationMarker(marker, runtimeRotationMarker)) {
        publishToken(message.token, message.expiresAt, 'broadcast', false, marker)
      }
      tokenRequestResolvers.forEach((resolve) => resolve(
        message.token,
        Number(message.expiresAt || 0),
        true,
        marker
      ))
      return
    }
    if (message.type === 'context_changed' && message.token) {
      publishToken(
        message.token,
        message.expiresAt,
        'context-switch-broadcast',
        false,
        message.rotationMarker || null
      )
      if (isBrowser()) window.location.reload()
      return
    }
    if (message.type === 'token-request' && isUsableToken()) {
      broadcast({
        type: 'token',
        requestId: message.requestId,
        token: runtimeToken,
        expiresAt: runtimeExpiresAt,
        ...(runtimeRotationMarker ? { rotationMarker: runtimeRotationMarker } : {})
      })
      return
    }
    if (message.type === 'logout' || message.type === 'session-invalid') {
      clearToken({ broadcastEvent: false, source: 'broadcast' })
    }
  }

  const channel = createChannel(onChannelMessage)

  const clearParentRequestTimers = (pending) => {
    clearTimeout(pending.timer)
    clearInterval(pending.retryTimer)
  }

  const onParentMessage = (event) => {
    const expectedOrigin = parentOrigin()
    if (!isEmbedded() || !expectedOrigin || event.source !== window.parent || event.origin !== expectedOrigin) return
    const message = event.data
    if (!message || message.protocol !== PROTOCOL) return
    if (message.type === 'addp-auth-token' && message.token) {
      publishToken(message.token, message.expiresAt, 'parent', false)
      const pending = parentRequestResolvers.get(message.requestId)
      if (pending) {
        parentRequestResolvers.delete(message.requestId)
        clearParentRequestTimers(pending)
        pending.resolve(message.token)
      }
      return
    }
    if (message.type === 'addp-auth-logout') {
      clearToken({ broadcastEvent: false, source: 'parent' })
      const error = createSessionError(
        'parent_session_unavailable',
        message.error_code || 'authentication_required',
        401
      )
      parentRequestResolvers.forEach((pending) => {
        clearParentRequestTimers(pending)
        const { reject } = pending
        reject(error)
      })
      parentRequestResolvers.clear()
      return
    }
    if (message.type === 'addp-auth-error') {
      const pending = parentRequestResolvers.get(message.requestId)
      if (!pending) return
      parentRequestResolvers.delete(message.requestId)
      clearParentRequestTimers(pending)
      pending.reject(createSessionError(
        'parent_session_refresh_failed',
        message.error_code || 'session_refresh_failed',
        Number(message.status || 0)
      ))
    }
  }

  if (isBrowser()) window.addEventListener('message', onParentMessage)

  function acceptToken(token, expiresInSeconds = 0, { absoluteExpiresAt = 0 } = {}) {
    const expiresAt = absoluteExpiresAt || (expiresInSeconds ? now() + Number(expiresInSeconds) * 1000 : 0)
    publishToken(token, expiresAt, 'local', true, nextRotationMarker())
    return token
  }

  function requestPeerToken(timeoutMs = 150, {
    rotationOnly = false,
    differentFrom = null,
    observedRotationMarker = null
  } = {}) {
    if (!channel) return Promise.resolve(null)
    const requestID = randomID()
    return new Promise((resolve) => {
      const timer = setTimeout(() => {
        tokenRequestResolvers.delete(requestID)
        resolve(null)
      }, timeoutMs)
      tokenRequestResolvers.set(requestID, (token, expiresAt, isRotation, rotationMarker) => {
        const completedRotation = isRotation || isNewerRotationMarker(rotationMarker, observedRotationMarker)
        if (rotationOnly && (!completedRotation || token === differentFrom)) return
        clearTimeout(timer)
        tokenRequestResolvers.delete(requestID)
        if (!isRotation) publishToken(token, expiresAt, 'peer-response', false, rotationMarker)
        resolve(token)
      })
      broadcast({ type: 'token-request', requestId: requestID })
    })
  }

  function requestParentToken({ forceRefresh = false, timeoutMs = 8_000 } = {}) {
    const expectedOrigin = parentOrigin()
    if (!isEmbedded() || !expectedOrigin) return Promise.reject(new Error('trusted_parent_origin_required'))
    const requestID = randomID()
    const request = {
      protocol: PROTOCOL,
      type: forceRefresh ? 'addp-auth-refresh-request' : 'addp-auth-ready',
      requestId: requestID
    }
    return new Promise((resolve, reject) => {
      const sendRequest = () => window.parent.postMessage(request, expectedOrigin)
      const retryTimer = setInterval(sendRequest, PARENT_REQUEST_RETRY_MS)
      const timer = setTimeout(() => {
        const pending = parentRequestResolvers.get(requestID)
        if (pending) clearParentRequestTimers(pending)
        parentRequestResolvers.delete(requestID)
        reject(new Error('parent_auth_timeout'))
      }, timeoutMs)
      parentRequestResolvers.set(requestID, { resolve, reject, timer, retryTimer })
      sendRequest()
    })
  }

  async function refreshAccessToken({ force = false } = {}) {
    if (isEmbedded()) return requestParentToken({ forceRefresh: force })
    if (refreshPromise) return refreshPromise
    const observedToken = runtimeToken
    const observedRotationMarker = runtimeRotationMarker
    const hasUpdatedToken = () => runtimeToken !== observedToken && isUsableToken()
    refreshPromise = withRefreshLock(instanceID, async () => {
      if (!force && isUsableToken()) return runtimeToken
      if (hasUpdatedToken()) return runtimeToken

      if (!force) {
        const peerToken = await requestPeerToken(PEER_ROTATION_WAIT_MS)
        if (peerToken && isUsableToken()) return peerToken
      } else {
        // Web Lock release can arrive before the prior owner's token broadcast.
        // A peer response with a newer rotation marker is a completed rotation and can satisfy this wait.
        await requestPeerToken(PEER_ROTATION_WAIT_MS, {
          rotationOnly: true,
          differentFrom: observedToken,
          observedRotationMarker
        })
        if (hasUpdatedToken()) return runtimeToken
      }
      if (typeof refresh !== 'function') throw new Error('auth_refresh_not_configured')

      try {
        const response = await refresh()
        const payload = response?.data || response
        if (!payload?.access_token) throw new Error('refresh_response_missing_access_token')
        return acceptToken(payload.access_token, payload.expires_in)
      } catch (error) {
        if (isAuthFailure(error)) {
          clearToken({ broadcastEvent: false, source: 'refresh-rejected' })
          broadcast({ type: 'session-invalid' })
        }
        throw error
      }
    }).finally(() => {
      refreshPromise = null
    })
    return refreshPromise
  }

  function scheduleProactiveRefresh() {
    if (proactiveTimer) clearTimeout(proactiveTimer)
    proactiveTimer = null
    if (disposed || isEmbedded() || !runtimeToken || !runtimeExpiresAt) return
    const delay = Math.max(1_000, runtimeExpiresAt - now() - REFRESH_EARLY_MS)
    proactiveTimer = setTimeout(async () => {
      try {
        await refreshAccessToken({ force: true })
      } catch (error) {
        if (!isAuthFailure(error) && runtimeTokenExpiresSoon()) {
          proactiveTimer = setTimeout(() => refreshAccessToken({ force: true }).catch(() => {}), 30_000)
        }
      }
    }, delay)
  }

  function runtimeTokenExpiresSoon() {
    return Boolean(runtimeExpiresAt) && runtimeExpiresAt <= now() + 90_000
  }

  async function initialize() {
    if (!allowStandalone && redirectToConsoleOwner({ consoleOrigin, moduleName })) {
      throw createSessionError('browser session is owned by Console', 'auth_console_owner_redirect')
    }
    if (isUsableToken()) return runtimeToken
    if (initializePromise) return initializePromise
    initializePromise = (async () => {
      if (isEmbedded()) return requestParentToken()
      const peerToken = await requestPeerToken(PEER_BOOTSTRAP_WAIT_MS)
      if (peerToken && isUsableToken()) return peerToken
      return refreshAccessToken({ force: true })
    })().finally(() => {
      initializePromise = null
    })
    return initializePromise
  }

  async function logout() {
    if (isEmbedded()) {
      const expectedOrigin = parentOrigin()
      if (expectedOrigin) {
        window.parent.postMessage({ protocol: PROTOCOL, type: 'addp-auth-logout-request' }, expectedOrigin)
      }
      clearToken({ broadcastEvent: false, source: 'iframe-logout' })
      return
    }
    try {
      if (typeof revoke === 'function') await revoke(runtimeToken)
    } finally {
      clearToken({ broadcastEvent: true, source: 'logout' })
    }
  }

  async function switchContextSession(choice) {
    if (isEmbedded()) throw new Error('context_switch_requires_top_level_console')
    return withContextSwitchLock(instanceID, async () => {
      if (!isUsableToken(runtimeToken, runtimeExpiresAt, 0)) {
        throw createSessionError('authentication_required', 'authentication_required', 401)
      }
      if (typeof switchContext !== 'function') throw new Error('auth_context_switch_not_configured')
      const response = await switchContext(runtimeToken, choice)
      const payload = response?.data || response
      if (!payload?.access_token) throw new Error('context_switch_response_missing_access_token')
      const expiresAt = payload.expires_in ? now() + Number(payload.expires_in) * 1000 : 0
      publishContextToken(payload.access_token, expiresAt)
      return payload
    })
  }

  function dispose() {
    disposed = true
    if (proactiveTimer) clearTimeout(proactiveTimer)
    channel?.close()
    if (isBrowser()) window.removeEventListener('message', onParentMessage)
    tokenRequestResolvers.clear()
    parentRequestResolvers.forEach(clearParentRequestTimers)
    parentRequestResolvers.clear()
  }

  return {
    acceptToken,
    clearToken,
    initialize,
    refreshAccessToken,
    switchContext: switchContextSession,
    logout,
    dispose,
    isEmbedded
  }
}

export function createIframeAuthCoordinator({ allowedOrigins, getToken, getExpiresAt, refreshToken, logout }) {
  if (!isBrowser()) return { dispose() {} }
  const trustedOrigins = new Set(allowedOrigins || [])
  const clients = new Map()
  const requestsByClient = new Map()

  function isTrustedSource(source) {
    return Array.from(document.querySelectorAll('iframe')).some((iframe) => iframe.contentWindow === source)
  }

  function sendToken(target, origin, requestId) {
    const token = getToken()
    if (!token) return false
    target.postMessage({
      protocol: PROTOCOL,
      type: 'addp-auth-token',
      requestId,
      token,
      expiresAt: getExpiresAt()
    }, origin)
    return true
  }

  async function respondToAuthRequest(event, message) {
    if (message.type === 'addp-auth-refresh-request' || !getToken()) {
      try {
        await refreshToken({ force: true })
      } catch (error) {
        if (isAuthFailure(error)) {
          event.source.postMessage({
            protocol: PROTOCOL,
            type: 'addp-auth-logout',
            requestId: message.requestId,
            error_code: 'authentication_required'
          }, event.origin)
        } else {
          const status = errorStatus(error)
          event.source.postMessage({
            protocol: PROTOCOL,
            type: 'addp-auth-error',
            requestId: message.requestId,
            error_code: 'session_refresh_failed',
            ...(status ? { status } : {})
          }, event.origin)
        }
        return
      }
    }
    sendToken(event.source, event.origin, message.requestId)
  }

  function coalesceAuthRequest(event, message) {
    let clientRequests = requestsByClient.get(event.source)
    if (!clientRequests) {
      clientRequests = new Map()
      requestsByClient.set(event.source, clientRequests)
    }
    const existing = clientRequests.get(message.requestId)
    if (existing) return existing.promise

    const promise = respondToAuthRequest(event, message)
    const timer = setTimeout(() => {
      if (clientRequests.get(message.requestId)?.promise === promise) {
        clientRequests.delete(message.requestId)
        if (clientRequests.size === 0) requestsByClient.delete(event.source)
      }
    }, COORDINATOR_REQUEST_TTL_MS)
    clientRequests.set(message.requestId, { promise, timer })
    return promise
  }

  async function handleMessage(event) {
    const message = event.data
    if (!message || message.protocol !== PROTOCOL || !trustedOrigins.has(event.origin) || !isTrustedSource(event.source)) return
    if (message.type === 'addp-auth-ready' || message.type === 'addp-auth-refresh-request') {
      if (typeof message.requestId !== 'string' || !message.requestId) return
      clients.set(event.source, event.origin)
      await coalesceAuthRequest(event, message)
      return
    }
    if (message.type === 'addp-auth-logout-request') await logout()
  }

  window.addEventListener('message', handleMessage)
  const unsubscribe = subscribeAccessToken(({ token }) => {
    clients.forEach((origin, target) => {
      if (token) sendToken(target, origin)
      else target.postMessage({
        protocol: PROTOCOL,
        type: 'addp-auth-logout',
        error_code: 'authentication_required'
      }, origin)
    })
  })

  return {
    dispose() {
      window.removeEventListener('message', handleMessage)
      unsubscribe()
      requestsByClient.forEach((requests) => {
        requests.forEach(({ timer }) => clearTimeout(timer))
      })
      requestsByClient.clear()
      clients.clear()
    }
  }
}

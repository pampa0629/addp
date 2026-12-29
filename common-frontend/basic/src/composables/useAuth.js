import axios from 'axios'
import ModuleAccessDenied from '../components/ModuleAccessDenied.vue'
import { allowsConsoleRoute } from '../authorization/consoleRouteAccess'
import { getCurrentLang } from './useAddpI18n.js'
import { resolveConsoleOrigin } from '../utils/consoleOrigin.js'

import {
  createBrowserAuthSession,
  getAccessToken,
  getAccessTokenExpiresAt,
  subscribeAccessToken
} from '../auth/authSession'

let boundAuthStore = null
const pendingTokenRefreshes = new WeakMap()

// Shared API clients use the same page-owned session as the route guard.
export function getBoundAuthStore() {
  if (!boundAuthStore) throw new Error('auth_store_not_bound')
  return boundAuthStore
}

function resolveAuthStore(authStoreOrGetter) {
  return typeof authStoreOrGetter === 'function'
    ? authStoreOrGetter()
    : authStoreOrGetter
}

function isAuthenticationFailure(error) {
  return error?.response?.status === 401 || error?.status === 401
}

export function buildLoginRedirectURL(location = globalThis.location, baseURL = import.meta.env?.BASE_URL || '/') {
  const base = `/${baseURL.split('/').filter(Boolean).join('/')}`.replace(/\/$/, '')
  const loginPath = `${base}/login`
  const pathname = location?.pathname || '/'
  if (pathname === loginPath) return null
  const routePath = base && pathname.startsWith(`${base}/`) ? pathname.slice(base.length) : pathname
  const redirect = `${routePath}${location?.search || ''}${location?.hash || ''}`
  return `${loginPath}?redirect=${encodeURIComponent(redirect)}`
}

function redirectToLogin() {
  if (typeof window === 'undefined' || window.self !== window.top) return
  const target = buildLoginRedirectURL(window.location)
  if (target) window.location.assign(target)
}

export function collectAuthContextPermissions(authContext, at = Date.now()) {
  const context = authContext?.context
  if (!context || !['platform', 'tenant'].includes(context.type)) return []
  const keys = new Set()
  for (const assignment of authContext?.authorization?.role_assignments || []) {
    if (assignment.valid_until != null && !(Date.parse(assignment.valid_until) > at)) continue
    if (context.type === 'platform' && assignment.scope?.type !== 'platform') continue
    if (context.type === 'tenant' && (
      assignment.scope?.type !== 'tenant' || !context.tenant_id || assignment.scope?.tenant_id !== context.tenant_id
    )) continue
    for (const permission of assignment.permissions || []) keys.add(permission)
  }
  return [...keys].sort()
}

export function createAuthGuard(authStoreOrGetter, config = {}) {
  const {
    loginRouteName = 'Login',
    homeRoute = '/',
    normalizeRedirect = (path) => path,
    moduleName,
    router
  } = config
  const modulePrefix = moduleName === 'Model' ? 'modeling' : moduleName?.toLowerCase()
  const checkPageAccess = router && modulePrefix && modulePrefix !== 'console'
  if (checkPageAccess && !router.hasRoute('AccessDenied')) {
    router.addRoute({
      path: '/forbidden',
      name: 'AccessDenied',
      component: ModuleAccessDenied,
      meta: { requiresAuth: true }
    })
  }

  return async (to, _from, next) => {
    const authStore = resolveAuthStore(authStoreOrGetter)
    try {
      await authStore.initializeSession({ force: authStore.sessionStatus === 'error' })
    } catch (error) {
      if (error?.code === 'auth_console_owner_redirect') return next(false)
      console.error('[Auth] Session initialization failed:', error)
      if (authStore.sessionStatus === 'error') return next()
    }

    const requiresAuth = to.matched.some((record) => record.meta?.requiresAuth !== false)
    const isPublic = to.name === loginRouteName

    if (authStore.isAuthenticated && checkPageAccess && !isPublic) {
      // Token rotation clears candidate permissions; only the current authority may decide access.
      while (authStore.authContextLoadPromise) {
        const token = authStore.token
        const requestId = authStore.authContextRequestId
        try {
          await authStore.authContextLoadPromise
        } catch (error) {
          if (token !== authStore.token || requestId !== authStore.authContextRequestId) continue
          if (!isAuthenticationFailure(error)) return next(false)
          authStore.clearLocalSession()
        }
      }
      if (authStore.isAuthenticated && !authStore.contextType) return next(false)
    }

    if (authStore.isAuthenticated && isPublic) return next(homeRoute)
    if (!authStore.isAuthenticated && requiresAuth && !isPublic) {
      return next({
        name: loginRouteName,
        query: { redirect: normalizeRedirect(to.fullPath) }
      })
    }
    if (authStore.isAuthenticated && checkPageAccess && !to.meta?.handlesForbidden && to.name !== 'AccessDenied' && !isPublic) {
      const route = to.path === '/' && modulePrefix === 'system' ? '/system/account' :
        modulePrefix === 'portal' ? to.path :
          `/${modulePrefix}${to.path === '/' ? '' : to.path}`
      if (!allowsConsoleRoute(route, authStore.contextType, authStore.permissions)) {
        return next({ name: 'AccessDenied', replace: true })
      }
    }
    next()
  }
}

export function createAuthInterceptor(authStoreOrGetter, _moduleName = 'Module') {
  return async (config) => {
    const authStore = resolveAuthStore(authStoreOrGetter)
    const token = getAccessToken() || authStore.token
    if (token) config.headers.Authorization = `Bearer ${token}`
    else delete config.headers.Authorization
    return config
  }
}

function createAuthStoreConfig(storeName, authAPI, options = {}) {
  const { persistUser = true } = options
  if (typeof localStorage !== 'undefined') localStorage.removeItem('token')
  const moduleName = storeName.replace(/-auth$/, '').toLowerCase()
  const consoleOrigin = typeof window !== 'undefined' ? resolveConsoleOrigin(window.location) : ''
  const allowStandalone = import.meta.env?.VITE_ADDP_ALLOW_STANDALONE_AUTH === '1'
  const authSession = createBrowserAuthSession({
    refresh: () => authAPI.refresh(),
    revoke: (token) => authAPI.logout(token),
    switchContext: (token, context) => authAPI.switchContext(token, context),
    consoleOrigin,
    moduleName,
    allowStandalone
  })
  let boundStore = null
  let unsubscribe = null
  let observedToken = null
  let authorizationTimer = null

  function clearAuthorizationTimer() {
    if (authorizationTimer !== null) clearTimeout(authorizationTimer)
    authorizationTimer = null
  }

  function scheduleAuthorizationExpiry(store) {
    clearAuthorizationTimer()
    if (!store.token) return
    const at = Date.now()
    const deadlines = (store.authContext?.authorization?.role_assignments || [])
      .map(assignment => Date.parse(assignment.valid_until))
      .filter(deadline => deadline > at)
    if (!deadlines.length) return
    // Browser timers have a signed 32-bit delay; long grants are checked in chunks.
    const delay = Math.min(Math.min(...deadlines) - at, 2_147_483_647)
    authorizationTimer = setTimeout(checkAuthorizationExpiry, delay)
  }

  function checkAuthorizationExpiry() {
    const store = boundStore
    if (!store) return
    const at = Date.now()
    const assignments = store.authContext?.authorization?.role_assignments || []
    if (assignments.some(assignment => {
      const deadline = Date.parse(assignment.valid_until)
      return deadline > store.authorizationEvaluatedAt && deadline <= at
    })) store.authorizationEvaluatedAt = at
    scheduleAuthorizationExpiry(store)
    const expired = assignments.some(assignment => assignment.valid_until != null && Date.parse(assignment.valid_until) <= at)
    if (!store.token || !expired) return
    const authorizationToken = store.token
    store.fetchAuthContext().catch(async (error) => {
      if (boundStore !== store || store.token !== authorizationToken) return
      if (isAuthenticationFailure(error)) {
        try {
          await store.refreshAuthorization()
          return
        } catch (refreshError) {
          error = refreshError
          if (isAuthenticationFailure(error)) store.clearLocalSession()
        }
      }
      console.warn(`[${storeName}] Role expiry authorization refresh failed:`, error)
    })
  }

  function setAuthContext(store, authContext) {
    store.authorizationEvaluatedAt = Date.now()
    store.authContext = authContext
    scheduleAuthorizationExpiry(store)
  }

  function onAuthorizationResume() {
    if (globalThis.document?.visibilityState === 'hidden') return
    checkAuthorizationExpiry()
  }

  function bindStore(store) {
    boundAuthStore = store
    if (boundStore === store) return
    unsubscribe?.()
    clearAuthorizationTimer()
    boundStore = store
    globalThis.window?.addEventListener('focus', onAuthorizationResume)
    globalThis.document?.addEventListener('visibilitychange', onAuthorizationResume)
    const disposeStore = store.$dispose.bind(store)
    store.$dispose = () => {
      if (boundStore === store) {
        clearAuthorizationTimer()
        store.authContextRequestId += 1
        unsubscribe?.()
        globalThis.window?.removeEventListener('focus', onAuthorizationResume)
        globalThis.document?.removeEventListener('visibilitychange', onAuthorizationResume)
        authSession.dispose()
        boundStore = null
        if (boundAuthStore === store) boundAuthStore = null
      }
      disposeStore()
    }
    unsubscribe = subscribeAccessToken(({ token, expiresAt }) => {
      const previousToken = observedToken
      observedToken = token
      const wasAuthenticated = Boolean(store.token)
      store.token = token
      store.tokenExpiresAt = expiresAt
      if (!token) {
        store.user = null
        setAuthContext(store, null)
        store.sessionStatus = 'anonymous'
        if (persistUser) localStorage.removeItem('user')
        if (wasAuthenticated && store.sessionInitialized && !authSession.isEmbedded() && typeof window !== 'undefined') {
          redirectToLogin()
        }
        return
      }
      if (
        token !== previousToken &&
        store.sessionInitialized &&
        store.sessionStatus === 'authenticated'
      ) {
        const authorizationToken = token
        setAuthContext(store, null)
        store.fetchAuthContext({ force: true }).catch((error) => {
          const currentToken = getAccessToken() || store.token
          if (currentToken !== authorizationToken) return
          if (isAuthenticationFailure(error)) {
            store.clearLocalSession()
            return
          }
          console.warn(`[${storeName}] Authorization refresh failed:`, error)
        })
      }
    })
    store.token = getAccessToken()
    store.tokenExpiresAt = getAccessTokenExpiresAt()
    observedToken = store.token
  }

  async function acceptLoginResult(store, payload) {
    if (!payload || typeof payload.next_action !== 'string') {
      throw new Error('auth_login_response_invalid')
    }
    switch (payload.next_action) {
      case 'session_issued': {
        const session = payload.session
        if (!session?.access_token) throw new Error('auth_login_session_missing_access_token')
        authSession.acceptToken(session.access_token, session.expires_in)
        await store.fetchSessionState()
        store.sessionInitialized = true
        store.sessionStatus = 'authenticated'
        return payload
      }
      case 'verify_mfa':
        if (!payload.mfa?.challenge_token || payload.mfa.method !== 'totp' || !payload.mfa.expires_at) {
          throw new Error('auth_login_mfa_challenge_invalid')
        }
        return payload
      case 'select_context':
        if (!payload.selection?.selection_ticket || !payload.selection.expires_at ||
            !Array.isArray(payload.selection.contexts) || payload.selection.contexts.length === 0) {
          throw new Error('auth_login_context_selection_invalid')
        }
        return payload
      default:
        throw new Error('auth_login_next_action_unsupported')
    }
  }

  return {
    state: () => ({
      token: null,
      tokenExpiresAt: 0,
      user: persistUser ? (() => {
        const stored = localStorage.getItem('user')
        if (!stored) return null
        try {
          return JSON.parse(stored)
        } catch {
          return null
        }
      })() : null,
      authContext: null,
      authorizationEvaluatedAt: Date.now(),
      isLoadingUser: false,
      userLoadPromise: null,
      authContextLoadPromise: null,
      authContextRequestId: 0,
      sessionInitialized: false,
      sessionInitPromise: null,
      sessionStatus: 'idle',
      sessionError: null
    }),

    getters: {
      isAuthenticated: (state) => Boolean(state.token),
      contextType: (state) => state.authContext?.context?.type || null,
      permissions: (state) => collectAuthContextPermissions(state.authContext, state.authorizationEvaluatedAt),
      hasPermission() {
        return (permission) => this.permissions.includes(permission)
      },
      hasAnyPermission() {
        return (permissions) => permissions.some((permission) => this.hasPermission(permission))
      }
    },

    actions: {
      bindAuthSession() {
        bindStore(this)
      },

      async initializeSession({ force = false } = {}) {
        bindStore(this)
        if (this.sessionInitialized && !force) return this.token
        if (this.sessionInitPromise) return this.sessionInitPromise

        this.sessionStatus = 'initializing'
        this.sessionError = null
        this.sessionInitPromise = (async () => {
          try {
            let token = await authSession.initialize()
            if (token) {
              try {
                await this.fetchSessionState()
              } catch (error) {
                if (!isAuthenticationFailure(error)) throw error
                await Promise.allSettled([
                  this.userLoadPromise,
                  this.authContextLoadPromise
                ].filter(Boolean))
                token = await authSession.refreshAccessToken({ force: true })
                await this.fetchSessionState()
              }
              this.sessionStatus = 'authenticated'
            } else {
              this.sessionStatus = 'anonymous'
            }
            return token
          } catch (error) {
            if (error?.code === 'auth_console_owner_redirect') {
              this.sessionStatus = 'redirecting'
              this.sessionError = error
              throw error
            }
            if (isAuthenticationFailure(error)) {
              this.clearLocalSession()
              this.sessionStatus = 'anonymous'
              return null
            }
            this.sessionStatus = 'error'
            this.sessionError = error
            throw error
          } finally {
            this.sessionInitialized = true
            this.sessionInitPromise = null
          }
        })()
        return this.sessionInitPromise
      },

      async login(username, password) {
        bindStore(this)
        const response = await authAPI.login(username, password)
        const payload = response.data || response
        return acceptLoginResult(this, payload)
      },

      async verifyMFA(challengeToken, code) {
        bindStore(this)
        const response = await authAPI.verifyMFA(challengeToken, code)
        return acceptLoginResult(this, response.data || response)
      },

      async selectContext(selectionTicket, context) {
        bindStore(this)
        const response = await authAPI.selectContext(selectionTicket, context)
        const session = response.data || response
        return acceptLoginResult(this, { next_action: 'session_issued', session })
      },

      setToken(token, expiresIn = 0) {
        bindStore(this)
        if (token) authSession.acceptToken(token, expiresIn)
        else authSession.clearToken({ broadcastEvent: false })
      },

      async refreshAccessToken(options = {}) {
        bindStore(this)
        const token = await authSession.refreshAccessToken(options)
        if (token) this.sessionStatus = 'authenticated'
        return token
      },

      async refreshAuthorization() {
        await this.refreshAccessToken({ force: true })
        return this.fetchAuthContext()
      },

      async fetchContextOptions() {
        const token = getAccessToken() || this.token
        if (!token) throw new Error('authentication_required')
        const response = await authAPI.getContextOptions(token)
        const payload = response.data || response
        if (!Array.isArray(payload?.contexts)) throw new Error('auth_context_options_invalid')
        return payload.contexts
      },

      async switchContext(context) {
        bindStore(this)
        const session = await authSession.switchContext(context)
        setAuthContext(this, null)
        this.authContextLoadPromise = null
        await this.fetchSessionState()
        this.sessionStatus = 'authenticated'
        return session
      },

      async fetchUser() {
        if (this.userLoadPromise) return this.userLoadPromise
        const token = getAccessToken() || this.token
        if (!token) {
          this.user = null
          if (persistUser) localStorage.removeItem('user')
          return null
        }

        this.isLoadingUser = true
        this.userLoadPromise = authAPI.getUser(token)
          .then((response) => {
            this.user = response.data || response
            if (persistUser) localStorage.setItem('user', JSON.stringify(this.user))
            return response
          })
          .finally(() => {
            this.isLoadingUser = false
            this.userLoadPromise = null
          })
        return this.userLoadPromise
      },

      async fetchAuthContext({ force = false } = {}) {
        if (this.authContextLoadPromise && !force) return this.authContextLoadPromise
        const token = getAccessToken() || this.token
        if (!token) {
          setAuthContext(this, null)
          return null
        }

        const requestId = this.authContextRequestId + 1
        this.authContextRequestId = requestId
        const request = authAPI.getAuthContext(token)
          .then((response) => {
            const currentToken = getAccessToken() || this.token
            if (requestId !== this.authContextRequestId || currentToken !== token) return null
            setAuthContext(this, response.data || response)
            return this.authContext
          })
          .catch((error) => {
            const currentToken = getAccessToken() || this.token
            if (requestId !== this.authContextRequestId || currentToken !== token) return null
            throw error
          })
          .finally(() => {
            if (this.authContextRequestId === requestId) this.authContextLoadPromise = null
          })
        this.authContextLoadPromise = request
        return request
      },

      async fetchSessionState() {
        const [user] = await Promise.all([this.fetchUser(), this.fetchAuthContext()])
        return user
      },

      async waitForUserLoad() {
        if (this.userLoadPromise) return this.userLoadPromise
        if (this.user) return { data: this.user }
        throw new Error(`${storeName}: user is not loading`)
      },

      clearLocalSession() {
        bindStore(this)
        authSession.clearToken({ broadcastEvent: false })
        this.user = null
        setAuthContext(this, null)
        this.isLoadingUser = false
        this.userLoadPromise = null
        this.authContextLoadPromise = null
        this.sessionStatus = 'anonymous'
        if (persistUser) localStorage.removeItem('user')
      },

      async logout() {
        bindStore(this)
        try {
          await authSession.logout()
        } catch (error) {
          console.warn(`[${storeName}] Remote logout failed:`, error)
        } finally {
          this.clearLocalSession()
          this.sessionInitialized = true
        }
      }
    }
  }
}

function createTokenRefresher(authStoreOrGetter) {
  return async () => {
    const authStore = resolveAuthStore(authStoreOrGetter)
    if (pendingTokenRefreshes.has(authStore)) return pendingTokenRefreshes.get(authStore)
    const pending = Promise.resolve()
      .then(() => authStore.refreshAccessToken({ force: true }))
      .finally(() => {
        pendingTokenRefreshes.delete(authStore)
      })
    pendingTokenRefreshes.set(authStore, pending)
    return pending
  }
}

export function createAuthenticatedFetch(authStoreOrGetter, config = {}) {
  const {
    moduleName,
    fetch: fetchImpl = globalThis.fetch.bind(globalThis),
    onRefreshFailed
  } = config
  if (!moduleName) throw new Error('moduleName is required for createAuthenticatedFetch')

  const refreshToken = createTokenRefresher(authStoreOrGetter)
  return async (input, init = {}) => {
    const isRequest = typeof Request !== 'undefined' && input instanceof Request
    const baseHeaders = new Headers(isRequest ? input.headers : undefined)
    new Headers(init.headers).forEach((value, key) => baseHeaders.set(key, value))
    const withToken = (token) => {
      const headers = new Headers(baseHeaders)
      if (token) headers.set('Authorization', `Bearer ${token}`)
      else headers.delete('Authorization')
      return { ...init, headers }
    }

    const retryInput = isRequest ? input.clone() : input
    const response = await fetchImpl(input, withToken(getAccessToken()))
    if (response.status !== 401) return response

    try {
      const token = await refreshToken()
      return fetchImpl(retryInput, withToken(token))
    } catch (error) {
      if (isAuthenticationFailure(error)) {
        resolveAuthStore(authStoreOrGetter).clearLocalSession()
        onRefreshFailed?.(error)
      }
      throw error
    }
  }
}

export function createRefreshInterceptor(authStoreOrGetter, config = {}) {
  const { axiosInstance, onRefreshFailed } = config
  const refreshToken = createTokenRefresher(authStoreOrGetter)
  const onFulfilled = (response) => response
  const onRejected = async (error) => {
    if (error.response?.status !== 401) return Promise.reject(error)
    const originalRequest = error.config
    if (originalRequest?._retry) {
      resolveAuthStore(authStoreOrGetter).clearLocalSession()
      onRefreshFailed?.(error)
      return Promise.reject(error)
    }
    originalRequest._retry = true
    try {
      const token = await refreshToken()
      originalRequest.headers.Authorization = `Bearer ${token}`
      return axiosInstance(originalRequest)
    } catch (refreshError) {
      if (isAuthenticationFailure(refreshError)) {
        resolveAuthStore(authStoreOrGetter).clearLocalSession()
        onRefreshFailed?.(refreshError)
      }
      return Promise.reject(refreshError)
    }
  }
  return [onFulfilled, onRejected]
}

export function createAuthAPI(client) {
  return {
    login: (username, password) => client.post('/login', { username, password }, { withCredentials: true }),
    verifyMFA: (challengeToken, code) => client.post('/auth/mfa-verifications', {
      challenge_token: challengeToken,
      code
    }, { withCredentials: true }),
    selectContext: (selectionTicket, context) => client.post('/auth/context-selections', {
      selection_ticket: selectionTicket,
      context_type: context.type,
      ...(context.tenant_membership_id
        ? { tenant_membership_id: context.tenant_membership_id }
        : {})
    }, { withCredentials: true }),
    refresh: () => client.post('/refresh', null, { withCredentials: true }),
    logout: (token) => client.post('/logout', null, {
      headers: { Authorization: `Bearer ${token}` },
      withCredentials: true
    }),
    getCurrentUser: () => client.get('/users/me'),
    getUser: (token) => client.get('/users/me', {
      headers: { Authorization: `Bearer ${token}` }
    }),
    getAuthContext: (token) => client.get('/auth/context', {
      headers: { Authorization: `Bearer ${token}` }
    }),
    getContextOptions: (token) => client.get('/auth/context-options', {
      headers: { Authorization: `Bearer ${token}` }
    }),
    switchContext: (token, context) => client.post('/auth/context-switches', {
      context_type: context.type,
      ...(context.tenant_membership_id
        ? { tenant_membership_id: context.tenant_membership_id }
        : {})
    }, {
      headers: { Authorization: `Bearer ${token}` },
      withCredentials: true
    })
  }
}

export function createAuthStore(storeName, authAPI, options = {}) {
  const { persistUser = true, extraGetters = {}, extraActions = {} } = options
  const baseConfig = createAuthStoreConfig(storeName, authAPI, { persistUser })
  return {
    ...baseConfig,
    getters: { ...baseConfig.getters, ...extraGetters },
    actions: { ...baseConfig.actions, ...extraActions }
  }
}

export function createAPIClient(getAuthStore, options = {}) {
  const {
    moduleName,
    baseURL = '/api/v1',
    timeout = 30_000,
    extractData = true,
    enableRefresh = true,
    onRefreshFailed = redirectToLogin
  } = options
  if (!moduleName) throw new Error('moduleName is required for createAPIClient')

  const client = axios.create({ baseURL, timeout })
  const authorize = createAuthInterceptor(getAuthStore, moduleName)
  client.interceptors.request.use((config) => {
    config.headers.set('Accept-Language', getCurrentLang())
    return authorize(config)
  }, (error) => Promise.reject(error))

  if (!enableRefresh) {
    if (extractData) client.interceptors.response.use((response) => response.data, (error) => Promise.reject(error))
    return client
  }

  const [onFulfilled, onRejected] = createRefreshInterceptor(getAuthStore, {
    axiosInstance: client,
    onRefreshFailed
  })
  client.interceptors.response.use(
    (response) => extractData ? onFulfilled(response).data : onFulfilled(response),
    async (error) => {
      return onRejected(error)
    }
  )
  return client
}

import { defineStore } from 'pinia'
import { createAuthStore } from '@common-ui'
import { authAPI } from '../api/auth'
export const useAuthStore = defineStore(
  'knowledge-auth',
  createAuthStore('knowledge-auth', authAPI, { persistUser: true })
)

import { defineStore } from 'pinia'
import { createAuthStore } from '@common-ui'
import { authAPI } from '../api/auth'

export const useAuthStore = defineStore('onemap-auth', createAuthStore('onemap-auth', authAPI, { persistUser: true }))

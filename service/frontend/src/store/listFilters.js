import { defineStore } from 'pinia'

// Keep only list controls while navigating inside the module. Rows are always fetched afresh.
const filters = () => ({ page: 1, limit: 20, search: '' })
export const useListFilters = defineStore('service-list-filters', {
  state: () => ({
    query: filters(), tile: filters(), graph: filters(), registered: filters(),
    map: { ...filters(), status: 'all' }
  })
})

import client from './client'
import {
  createDevTask,
  updateDevTask
} from './devTask'
import { toQueryDevTaskPayload } from '@/utils/queryTaskPayload.mjs'

/**
 * 为所选数据资源获取查询模板
 * @param {number} engineId - 引擎ID
 * @param {string} locator - 所选数据项的标准资源定位符
 * @param {object} [join] - Trino 联查的右表定位符、条件和字段
 * @returns {{ query: string, language: string }}
 */
export const getSampleQuery = (engineId, locator, join) => {
  return client.get(`/develop/engines/${engineId}/sample-query`, {
    params: { ...join, locator }
  })
}

/**
 * 测试数据库连接
 * @param {number} engineId - 数据源ID
 */
export const testConnection = (engineId) => {
  return client.get(`/develop/test/${engineId}`)
}

export const preflightQuery = (payload) => {
  return client.post('/develop/query-preflight', payload)
}

/**
 * 保存 SQL 为任务
 * @param {object} taskData - 任务数据
 */
export const saveQueryTask = (taskData) => {
  return createDevTask(toQueryDevTaskPayload(taskData))
}

/**
 * 更新 SQL 任务
 * @param {number} id - 任务ID
 * @param {object} taskData - 任务数据
 */
export const updateQueryTask = (id, taskData) => {
  return updateDevTask(id, { ...toQueryDevTaskPayload(taskData, false), version: taskData.version })
}

export const getQueryProtectionOptions = (engineId, targetLocator) => client.get('/develop/query-protection-options', {
  params: { engine_id: engineId, target_locator: targetLocator }
})

export const getExportProtectionOptions = (sourceLocator) => client.get('/transfer/source-protection-options', { params: { source_locator: sourceLocator } })

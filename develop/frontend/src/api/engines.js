import client from './client'

/**
 * 获取存储引擎列表
 * @returns {Promise}
 */
export const listEngines = () => {
  return client.get('/develop/engines')
}

export const listMyCreateDirectories = () => client.get('/system/engine-access/my-create-directories')

export const listSourceEngines = targetEngineId => client.get('/develop/source-engines', { params: { target_engine_id: targetEngineId } })

/**
 * 获取工作流引擎列表
 * @returns {Promise}
 */
export const getWorkflowEngines = () => {
  return client.get('/develop/workflow-engines')
}

/**
 * 获取 Spark 运行时列表
 * @returns {Promise}
 */
export const getSparkRuntimes = () => {
  return client.get('/develop/spark-runtimes')
}

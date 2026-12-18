// Publish one complete task type at a time. If a list changes between pages,
// let the panel show its existing load failure instead of a partial tree.
export async function collectTaskPages(fetchPage) {
  const tasks = []
  const seen = new Set()
  let total
  for (let page = 1; ; page++) {
    const data = await fetchPage(page)
    if (page === 1) total = data.total
    if (!Number.isSafeInteger(total) || total < 0 || total !== data.total || !Array.isArray(data.items)) {
      throw new Error('Inconsistent TaskProvider result')
    }
    for (const task of data.items) {
      const key = `${task.task_type}:${task.id}`
      if (seen.has(key)) throw new Error('Repeated TaskProvider task')
      seen.add(key)
      tasks.push(task)
    }
    if (tasks.length === total) return tasks
    if (tasks.length > total || data.items.length === 0) throw new Error('Incomplete TaskProvider page')
  }
}

import { ElMessage, ElMessageBox } from 'element-plus'

export async function confirmDraftReload(t, reload) {
  try {
    await ElMessageBox.confirm(t('develop.revisions.conflict'), t('develop.revisions.changed'), {
      type: 'warning',
      customClass: 'addp-message-box',
      confirmButtonText: t('develop.revisions.reload'),
      cancelButtonText: t('develop.revisions.keep')
    })
    await reload()
  } catch (error) {
    if (error !== 'cancel' && error !== 'close') ElMessage.error(t('develop.revisions.failed'))
  }
}

<template>

    <el-card>
      <template #header>
        <div class="card-header">
          <span>{{ t('system.engine.title') }}</span>
          <div class="header-buttons">
            <el-button :icon="Refresh" :loading="loading" @click="refreshEngines">
              {{ t('system.engine.actions.refresh') }}
            </el-button>
            <el-button type="primary" :icon="Plus" :disabled="storageEngineTypeOptions.length === 0" @click="showAddStorageDialog">{{ t('system.engine.addStorage') }}</el-button>
            <el-button type="warning" :icon="Plus" @click="showAddExtensionDialog">{{ t('system.engine.addExtension') }}</el-button>
          </div>
        </div>
      </template>

      <EngineFilterBar v-model="engineFilters" />

      <el-table :data="engines" v-loading="loading" stripe :row-class-name="tableRowClassName">
        <!-- ID -->
        <el-table-column prop="id" :label="t('system.engine.columns.id')" width="80" />

        <!-- 名称 -->
        <el-table-column prop="name" :label="t('system.engine.columns.name')" min-width="150">
          <template #default="{ row }">
            {{ row.name }}
            <el-tag v-if="row.doris_source_id != null" type="info" size="small">
              {{ replicaLabel(row) }}
            </el-tag>
          </template>
        </el-table-column>

        <!-- 类型 -->
        <el-table-column prop="engine_type" :label="t('system.engine.columns.type')" width="150">
          <template #default="{ row }">
            <el-tag :type="getEngineTypeColor(row.engine_type)">
              {{ getEngineTypeLabel(row.engine_type) }}
            </el-tag>
          </template>
        </el-table-column>

        <!-- 最近连接检测 -->
        <el-table-column :label="t('system.engine.columns.connection')" width="140" align="center">
          <template #default="{ row }">
            <el-tooltip
              :content="getConnectionTooltip(row)"
              placement="top"
            >
              <span class="connection-status-cell">
                <span
                  class="connection-status-icon"
                  :class="getConnectionStatusClass(row.connection_status)"
                ></span>
                <span class="connection-status-label">{{ getConnectionStatusLabel(row.connection_status) }}</span>
              </span>
            </el-tooltip>
          </template>
        </el-table-column>

        <!-- 启用状态 -->
        <el-table-column :label="t('system.engine.columns.status')" width="110">
          <template #default="{ row }">
            <el-tooltip :disabled="!row.deletion_error" :content="row.deletion_error" placement="top">
              <el-tag :type="getLifecycleTagType(row.lifecycle_state)">
                {{ getLifecycleLabel(row.lifecycle_state) }}
              </el-tag>
            </el-tooltip>
          </template>
        </el-table-column>

        <!-- 能力标签 -->
        <el-table-column :label="t('system.engine.columns.capabilities')" min-width="220">
          <template #default="{ row }">
            <el-tag
              v-for="tag in getCapabilitySummaryTags(row)"
              :key="tag.id"
              size="small"
              effect="plain"
              :type="getCapabilityStatusTagType(tag.status)"
              style="margin: 2px"
            >
              {{ getCapabilityViewText(tag) }}
            </el-tag>
          </template>
        </el-table-column>

        <!-- 引擎来源 -->
        <el-table-column :label="t('system.engine.columns.category')" width="100">
          <template #default="{ row }">
            <el-tag :type="row.engine_origin === 'general' ? 'success' : 'warning'" size="small">
              {{ row.engine_origin === 'general' ? t('system.engine.category.general') : t('system.engine.category.extension') }}
            </el-tag>
          </template>
        </el-table-column>

        <!-- 注册/内置标识 -->
        <el-table-column :label="t('system.engine.columns.builtin')" width="100">
          <template #default="{ row }">
            <el-tag v-if="row.is_builtin" type="info" size="small" effect="plain">
              {{ t('system.engine.builtin.builtin') }}
            </el-tag>
            <el-tag v-else type="success" size="small" effect="light">
              {{ t('system.engine.builtin.registered') }}
            </el-tag>
          </template>
        </el-table-column>

        <!-- 创建时间 -->
        <el-table-column :label="t('system.engine.columns.createdAt')" width="160">
          <template #default="{ row }">
            {{ formatDate(row.created_at) }}
          </template>
        </el-table-column>

        <!-- 操作列 -->
        <el-table-column :label="t('system.engine.columns.actions')" width="410" fixed="right">
          <template #default="{ row }">
            <el-button size="small" type="primary" :disabled="['deleting', 'deleted'].includes(row.lifecycle_state)" @click="testConnection(row)">{{ t('system.engine.actions.test') }}</el-button>
            <el-button size="small" @click="viewEngineDetails(row)">{{ t('system.engine.actions.detail') }}</el-button>
            <el-button
              v-if="availableAuthorizationTabs.length"
              size="small"
              :disabled="!hasDeclaredStorageCapability(row) || !applicableAuthorizationTabs(row).length || ['deleting', 'deleted'].includes(row.lifecycle_state)"
              data-testid="engine-authorization-open"
              @click="viewEngineAuthorization(row)"
            >{{ t('system.engine.actions.authorization') }}</el-button>
            <el-button
			v-if="row.lifecycle_state === 'deleted' && authStore.hasPermission('system.engine.update')"
				size="small"
				type="success"
				@click="restoreEngine(row)"
			>
				{{ t('system.engine.actions.restore') }}
			</el-button>
            <el-button
              v-else-if="row.engine_origin === 'extension'"
              size="small"
              type="warning"
              data-testid="engine-disable-open"
              :disabled="!canDisableEngine(row)"
              @click="openDisableEngine(row)"
            >{{ t('system.engine.actions.disable') }}</el-button>
			<el-button
				v-else
              size="small"
              type="warning"
              :icon="Edit"
              :disabled="!canEditEngine(row)"
              @click="editEngine(row)"
            >
              {{ t('system.engine.actions.edit') }}
            </el-button>
            <el-button
              size="small"
              type="danger"
              :icon="Delete"
              :disabled="row.is_builtin"
              @click="deleteEngine(row)"
            >
              {{ row.lifecycle_state === 'deleting' ? t('system.engine.actions.retryDelete') : t('system.engine.actions.delete') }}
            </el-button>
          </template>
        </el-table-column>
      </el-table>

      <el-pagination
        v-model:current-page="currentPage"
        v-model:page-size="pageSize"
        :page-sizes="[10, 20, 50, 100]"
        :total="total"
        layout="total, sizes, prev, pager, next"
        style="margin-top: 20px; justify-content: flex-end"
        @size-change="handlePageSizeChange"
      />

    </el-card>

    <!-- 新增/编辑对话框 -->
    <el-dialog
      v-model="disableVisible"
      :title="t('system.engine.disable.title')"
      width="min(520px, calc(100vw - 32px))"
      :close-on-click-modal="false"
      :close-on-press-escape="!disableBusy"
      :show-close="!disableBusy"
      data-testid="engine-disable-dialog"
    >
      <p>{{ t('system.engine.disable.confirm', { name: disableTarget?.name }) }}</p>
      <p>{{ t('system.engine.disable.effect') }}</p>
      <el-alert v-if="disableError" :title="t(`system.engine.disable.${disableError}`)" type="warning" :closable="false" />
      <template #footer>
        <el-button :disabled="disableBusy" @click="disableVisible = false">{{ t('system.engine.actions.cancel') }}</el-button>
        <el-button v-if="disableNeedsRefresh" data-testid="engine-disable-refresh" :loading="disableBusy" @click="refreshDisableEngine">
          {{ t('system.engine.disable.refresh') }}
        </el-button>
        <el-button type="warning" data-testid="engine-disable-confirm" :loading="disableBusy" :disabled="disableNeedsRefresh || !canDisableEngine(disableTarget)" @click="submitDisableEngine">
          {{ t('system.engine.actions.disable') }}
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="dialogVisible"
      :title="dialogTitle"
      class="addp-dialog"
      width="min(980px, calc(100vw - 24px))"
      @close="resetForm"
    >
      <div class="storage-layout">
        <aside class="engine-type-sidebar">
          <div class="sidebar-title">{{ t('system.engine.registerPanel.title') }}</div>
          <div class="sidebar-subtitle">{{ t('system.engine.registerPanel.subtitle') }}</div>
          <el-input
            v-if="!isEdit"
            v-model="engineTypeSearch"
            :prefix-icon="Search"
            :placeholder="t('system.engine.registerPanel.search')"
            :aria-label="t('system.engine.registerPanel.search')"
            clearable
            class="engine-type-search"
          />
          <div class="engine-type-list">
            <el-collapse v-model="expandedEngineGroups">
              <el-collapse-item
                v-for="group in visibleEngineTypeGroups"
                :key="group.id"
                :name="group.id"
              >
                <template #title>
                  <span class="engine-type-group-title">{{ engineRegistrationGroupLabel(group.id) }}</span>
                  <span class="engine-type-group-count">{{ group.items.length }}</span>
                </template>
                <div class="engine-type-group-items">
                  <el-tooltip
                    v-for="item in group.items"
                    :key="item.value"
                    :content="item.desc"
                    :trigger-keys="[]"
                    placement="right"
                  >
                    <button
                      type="button"
                      class="engine-type-item"
                      :class="{ 'is-active': form.engine_type === item.value }"
                      :aria-pressed="form.engine_type === item.value"
                      :disabled="isEdit"
                      @click="selectStorageEngineType(item.value)"
                    >
                      <EngineTypeIcon :type="item.value" />
                      <span class="engine-type-name">{{ item.label }}</span>
                    </button>
                  </el-tooltip>
                </div>
              </el-collapse-item>
            </el-collapse>
            <el-empty
              v-if="visibleEngineTypeGroups.length === 0"
              :description="t('system.engine.registerPanel.noResults')"
              :image-size="48"
            />
          </div>
          <div v-if="isEdit" class="sidebar-hint">
            {{ t('system.engine.registerPanel.editLockedHint') }}
          </div>
        </aside>

        <section class="storage-form-panel">
          <StorageEngineForm
            ref="storageFormRef"
            v-model="form"
            :is-edit="isEdit"
            :allow-scan-policy="canConfigureScanPolicy"
            :allow-immediate-scan="canExecuteScan"
            :engine-type-descriptors="editableEngineTypeDescriptors"
            :storage-engines="warehouseStorageEngines"
            :show-type-selector="false"
          >
            <template v-if="!isRestore" #scan-unavailable>
              <el-alert type="info" :closable="false"
                :title="t(scanPolicyLoadFailed ? 'system.engine.msg.scanPolicyLoadFailed' : 'system.engine.msg.scanPolicyUnavailable')" />
            </template>
          </StorageEngineForm>
          <section v-if="form.engine_type === 'doris' && !isRestore" data-testid="doris-replica">
            <el-divider content-position="left">{{ t('system.engine.replica.title') }}</el-divider>
            <el-tag v-if="editingEngine?.doris_source_id != null">{{ replicaLabel(editingEngine) }}</el-tag>
            <template v-else>
              <el-tag v-for="item in associatedReplicas" :key="item.id">{{ item.name }} · #{{ item.id }}</el-tag>
              <el-radio-group v-if="canBindReplica" v-model="replicaMode" :aria-label="t('system.engine.replica.title')">
                <el-radio value="none">{{ t('system.engine.replica.none') }}</el-radio>
                <el-radio v-if="authStore.hasPermission('system.engine.create')" value="new">{{ t('system.engine.replica.new') }}</el-radio>
                <el-radio v-if="authStore.hasPermission('system.engine.update')" value="existing">{{ t('system.engine.replica.existing') }}</el-radio>
                <el-radio v-if="!isEdit" value="standalone">{{ t('system.engine.replica.standalone') }}</el-radio>
              </el-radio-group>
              <el-select v-if="replicaMode === 'existing'" v-model="selectedReplica" filterable value-key="id"
                :placeholder="t('system.engine.replica.choose')" :no-data-text="t('system.engine.replica.empty')">
                <el-option v-for="item in eligibleReplicas" :key="item.id" :label="item.name + ' · #' + item.id" :value="item" />
              </el-select>
              <StorageEngineForm v-if="replicaMode === 'new'" ref="replicaFormRef" v-model="replicaForm"
                :engine-type-descriptors="editableEngineTypeDescriptors" :show-type-selector="false" :show-active-switch="false" />
            </template>
            <el-alert v-if="replicaMode !== 'none' || editingEngine?.doris_source_id != null" type="info"
              :closable="false" :title="t('system.engine.replica.notice')" />
          </section>

          <el-form-item v-if="isEdit && !isRestore && isPostgisPublisher(form.engine_type)"
            :label="t('system.engine.postgisOnboarding.title')">
            <div>
              <el-tag :type="postgisDelegationConfigured ? 'success' : 'info'">
                {{ t('system.engine.postgisOnboarding.' + (pendingPostgisDelegation ? 'pendingSave' : postgisDelegationConfigured ? 'configured' : 'missing')) }}
              </el-tag>
              <el-button text type="primary" @click="postgisDelegationInput?.click()">
                {{ t('system.engine.postgisOnboarding.import') }}
              </el-button>
              <input ref="postgisDelegationInput" type="file" accept=".json,application/json" hidden
                @change="importPostgisDelegation" />
            </div>
          </el-form-item>

          <el-collapse
            v-if="showSpatialWorkspacePanel"
            v-model="spatialWorkspaceCollapse"
            class="spatial-workspace-collapse"
          >
            <el-collapse-item
              v-for="workspace in superMapWorkspaces"
              :key="workspaceKey(workspace)"
              :name="workspaceKey(workspace)"
            >
              <template #title>
                <span class="spatial-workspace-title">
                  {{ t(`${workspaceProductKey(workspace)}.title`) }}
                  <el-tag size="small" effect="plain" :type="spatialWorkspaceStateTagType(workspace)">
                    {{ spatialWorkspaceStateText(workspace) }}
                  </el-tag>
                </span>
              </template>

              <el-alert
                class="spatial-workspace-alert"
                :title="t(`${workspaceProductKey(workspace)}.warning`)"
                type="warning"
                show-icon
                :closable="false"
              />

              <div class="spatial-workspace-body">
                <div class="spatial-workspace-meta">
                  <el-tag size="small" effect="plain">SuperMap</el-tag>
                  <el-tag size="small" effect="plain">{{ t(`${workspaceProductKey(workspace)}.title`) }}</el-tag>
                  <el-tag
                    v-if="workspace?.bound_runtime_engine_id"
                    size="small"
                    effect="plain"
                  >
                    {{ t('system.engine.spatialWorkspace.runtime', { id: workspace.bound_runtime_engine_id }) }}
                  </el-tag>
                  <el-tag
                    v-if="workspace?.risk_level"
                    size="small"
                    effect="plain"
                    type="warning"
                  >
                    {{ t('system.engine.spatialWorkspace.risk', { level: spatialWorkspaceRiskText(workspace) }) }}
                  </el-tag>
                </div>

                <el-button
                  type="danger"
                  :loading="enablingSpatialWorkspace"
                  :disabled="!canEnableSuperMapWorkspace(workspace)"
                  @click="enableSuperMapSpatialWorkspace(workspace)"
                >
                  {{ t(`${workspaceProductKey(workspace)}.enable`) }}
                </el-button>
              </div>
            </el-collapse-item>
          </el-collapse>
        </section>
      </div>

      <template #footer>
        <el-button @click="dialogVisible = false">{{ t('system.engine.actions.cancel') }}</el-button>
        <el-button
          type="warning"
          :loading="testing"
          @click="testBeforeCreate"
        >
          {{ t('system.engine.actions.testConnection') }}
        </el-button>
        <el-button type="primary" :loading="submitting" @click="submitForm">{{ t('system.engine.actions.save') }}</el-button>
      </template>
    </el-dialog>

    <!-- 扩展引擎注册弹窗 -->
    <el-dialog
      v-model="extensionDialogVisible"
      :title="t('system.engine.dialog.addExtension')"
      width="760px"
      @close="resetExtensionForm"
    >
      <el-form
        ref="extensionFormRef"
        :model="extensionForm"
        label-width="150px"
        class="extension-form"
      >
        <div class="extension-example-bar">
          <div class="extension-example-info">
            <span>{{ t('system.engine.extensionForm.exampleHint') }}</span>
            <el-tag
              v-if="extensionRuntimeStatus !== 'idle'"
              size="small"
              effect="plain"
              :type="extensionRuntimeStatusTagType"
            >
              {{ extensionRuntimeStatusText }}
            </el-tag>
          </div>
          <div class="extension-example-actions">
            <el-button size="small" type="primary" plain @click="fillSuperMapWorkflowExample">
              {{ t('system.engine.extensionForm.useSuperMapExample') }}
            </el-button>
            <el-button size="small" type="info" plain @click="fillMathWorkflowExample">
              {{ t('system.engine.extensionForm.useMathExample') }}
            </el-button>
            <el-button
              size="small"
              type="primary"
              plain
              :loading="extensionRuntimeChecking"
              @click="checkExtensionRuntimeStatus"
            >
              {{ t('system.engine.extensionForm.checkRuntime') }}
            </el-button>
          </div>
        </div>

        <el-form-item :label="t('system.engine.extensionForm.engineType')" required>
          <el-input
            v-model="extensionForm.engine_type"
            :placeholder="t('system.engine.extensionForm.engineTypePlaceholder')"
          />
        </el-form-item>

        <el-form-item :label="t('system.engine.extensionForm.name')" required>
          <el-input v-model="extensionForm.name" />
        </el-form-item>

        <el-form-item :label="t('system.engine.extensionForm.runtimeProtocol')">
          <el-input :model-value="extensionRuntimeProtocol" disabled />
        </el-form-item>

        <el-form-item :label="t('system.engine.extensionForm.description')">
          <el-input v-model="extensionForm.description" type="textarea" :rows="2" />
        </el-form-item>

        <el-form-item :label="t('system.engine.extensionForm.protocol')" required>
          <el-select v-model="extensionForm.protocol" style="width: 180px">
            <el-option label="http" value="http" />
            <el-option label="https" value="https" />
          </el-select>
        </el-form-item>

        <el-form-item :label="t('system.engine.extensionForm.host')" required>
          <el-input v-model="extensionForm.host" />
        </el-form-item>

        <el-form-item :label="t('system.engine.extensionForm.port')" required>
          <el-input-number v-model="extensionForm.port" :min="1" :max="65535" controls-position="right" />
        </el-form-item>

        <el-form-item :label="t('system.engine.extensionForm.capabilities')">
          <el-input
            v-model="extensionCapabilitiesText"
            type="textarea"
            :rows="8"
            :placeholder="t('system.engine.extensionForm.capabilitiesPlaceholder')"
          />
        </el-form-item>

        <el-alert
          v-if="extensionProbeResult"
          type="success"
          :closable="false"
          show-icon
          class="extension-probe-alert"
        >
          <template #title>
            {{ extensionProbeResult }}
          </template>
        </el-alert>
      </el-form>

      <template #footer>
        <el-button @click="extensionDialogVisible = false">{{ t('system.engine.actions.cancel') }}</el-button>
        <el-button
          type="warning"
          :loading="extensionTesting"
          :disabled="extensionSubmitting"
          @click="testExtensionBeforeCreate"
        >
          {{ t('system.engine.actions.testConnection') }}
        </el-button>
        <el-button
          type="primary"
          :loading="extensionSubmitting"
          :disabled="extensionTesting"
          @click="submitExtensionForm"
        >
          {{ t('system.engine.actions.save') }}
        </el-button>
      </template>
    </el-dialog>

    <!-- 同一引擎对象按公开子视图展示详情或授权，授权不再嵌入详情。 -->
    <el-dialog
      v-model="detailsVisible"
      :title="t(isAuthorizationView ? 'system.engine.dialog.authorization' : 'system.engine.dialog.details', { name: selectedEngine?.name || '' })"
      class="addp-dialog"
      width="min(920px, calc(100vw - 24px))"
      destroy-on-close
      @closed="handleDetailsClosed"
    >
      <div v-loading="detailsLoading || authorizationPending" :aria-busy="authorizationPending" style="min-height: 300px">
        <el-empty v-if="detailError" :description="detailError" />
        <el-tabs v-else-if="selectedEngine && !isAuthorizationView" v-model="detailTab" type="border-card" @tab-change="selectDetailTab">
          <!-- 基本信息标签页 -->
          <el-tab-pane name="basic" :label="t('system.engine.dialog.detailTabs.basic')">
            <el-descriptions :column="2" border>
              <el-descriptions-item :label="t('system.engine.dialog.basicInfo.id')">{{ selectedEngine.id }}</el-descriptions-item>
              <el-descriptions-item :label="t('system.engine.dialog.basicInfo.name')">{{ selectedEngine.name }}</el-descriptions-item>
              <el-descriptions-item :label="t('system.engine.dialog.basicInfo.engineType')">
                <el-tag :type="getEngineTypeColor(selectedEngine.engine_type)">
                  {{ getEngineTypeLabel(selectedEngine.engine_type) }}
                </el-tag>
              </el-descriptions-item>
              <el-descriptions-item :label="t('system.engine.dialog.basicInfo.category')">
                <el-tag :type="selectedEngine.engine_origin === 'general' ? 'success' : 'warning'">
                  {{ selectedEngine.engine_origin === 'general' ? t('system.engine.dialog.basicInfo.generalEngine') : t('system.engine.dialog.basicInfo.extensionEngine') }}
                </el-tag>
              </el-descriptions-item>
              <el-descriptions-item :label="t('system.engine.dialog.basicInfo.registration')">
                <el-tag v-if="selectedEngine.is_builtin" type="info">{{ t('system.engine.dialog.basicInfo.builtinEngine') }}</el-tag>
                <el-tag v-else type="success">{{ t('system.engine.dialog.basicInfo.userRegistered') }}</el-tag>
              </el-descriptions-item>
              <el-descriptions-item :label="t('system.engine.dialog.basicInfo.status')">
                <el-tag :type="getLifecycleTagType(selectedEngine.lifecycle_state)">
                  {{ getLifecycleLabel(selectedEngine.lifecycle_state) }}
                </el-tag>
              </el-descriptions-item>
              <el-descriptions-item v-if="selectedEngine.deletion_error" :label="t('system.engine.dialog.basicInfo.deletionError')" :span="2">
                {{ selectedEngine.deletion_error }}
              </el-descriptions-item>
              <el-descriptions-item v-if="selectedEngine.connection_version" :label="t('system.engine.dialog.basicInfo.connectionVersion')">
                {{ selectedEngine.connection_version }}
              </el-descriptions-item>
              <el-descriptions-item v-if="selectedEngine.server_version" :label="t('system.engine.dialog.basicInfo.serverVersion')" :span="2">
                {{ selectedEngine.server_version }}
              </el-descriptions-item>
              <el-descriptions-item v-if="selectedEngine.server_version_checked_at" :label="t('system.engine.dialog.basicInfo.serverVersionCheckedAt')" :span="2">
                {{ formatDate(selectedEngine.server_version_checked_at) }}
              </el-descriptions-item>
              <el-descriptions-item :label="t('system.engine.dialog.basicInfo.createdAt')" :span="2">
                {{ formatDate(selectedEngine.created_at) }}
              </el-descriptions-item>
              <el-descriptions-item :label="t('system.engine.dialog.basicInfo.updatedAt')" :span="2">
                {{ formatDate(selectedEngine.updated_at) }}
              </el-descriptions-item>
              <el-descriptions-item :label="t('system.engine.dialog.basicInfo.description')" :span="2">
                <span class="engine-description">{{ selectedEngine.description || t('system.engine.dialog.basicInfo.none') }}</span>
              </el-descriptions-item>
            </el-descriptions>
          </el-tab-pane>

          <el-tab-pane v-if="canViewTrinoSources" name="sources" :label="t('system.engine.trinoSources.title')">
            <TrinoSources v-if="detailTab === 'sources' && authorizationReady" :key="authorizationKey" :engine-id="selectedEngine.id" />
          </el-tab-pane>

          <el-tab-pane v-if="supportsEngineInstanceOverview(selectedEngine)" name="overview" :label="t('system.engine.instanceOverview.title')">
            <EngineInstanceOverview v-if="detailTab === 'overview'" :key="String(selectedEngine.id)" :engine="selectedEngine" />
          </el-tab-pane>

          <el-tab-pane v-if="canViewTableStructure" name="structure" :label="t('system.engine.tableStructure.title')">
            <EngineTableStructure v-if="detailTab === 'structure'" :key="String(selectedEngine.id)" :engine="selectedEngine" />
          </el-tab-pane>

          <!-- 连接配置标签页 -->
          <el-tab-pane v-if="selectedEngine.connection_info && Object.keys(selectedEngine.connection_info).length > 0" name="connection" :label="t('system.engine.dialog.detailTabs.connection')">
            <el-descriptions :column="1" border>
              <el-descriptions-item
                v-for="[key, value] in sortedConnectionInfo"
                :key="key"
                :label="key"
              >
                {{ value }}
              </el-descriptions-item>
            </el-descriptions>
          </el-tab-pane>

          <!-- 能力声明标签页 -->
          <el-tab-pane v-if="hasSelectedCapabilitiesView" name="capabilities" :label="t('system.engine.dialog.detailTabs.capabilities')">
            <div class="capability-detail">
              <div class="capability-toolbar">
                <div class="capability-summary">
                  <el-tag
                    v-for="badge in selectedCapabilitiesView.summary"
                    :key="badge.id"
                    size="small"
                    effect="plain"
                    :type="getCapabilityStatusTagType(badge.status)"
                  >
                    {{ getCapabilityViewText(badge) }}
                  </el-tag>
                </div>
                <el-button size="small" @click="jsonViewVisible = true">
                  {{ t('system.engine.capabilityView.actions.viewJson') }}
                </el-button>
              </div>

              <el-empty
                v-if="selectedCapabilitiesView.sections.length === 0"
                :description="t('system.engine.capabilities.none')"
              />

              <div
                v-for="section in selectedCapabilitiesView.sections"
                :key="section.id"
                class="capability-card"
              >
                <div class="capability-card-header">
                  <div>
                    <div class="capability-section-title">{{ translateCapabilityKey(section.title_key, section.id) }}</div>
                    <div v-if="section.description_key" class="capability-section-desc">
                      {{ translateCapabilityKey(section.description_key) }}
                    </div>
                  </div>
                  <el-tag size="small" effect="plain" :type="getCapabilityStatusTagType(section.status)">
                    {{ getCapabilityStatusLabel(section.status) }}
                  </el-tag>
                </div>

                <div v-if="section.path?.length" class="capability-path">
                  <template v-for="(node, index) in section.path" :key="node.id || index">
                    <div class="capability-path-node">
                      <span>{{ getCapabilityPathLabel(node) }}</span>
                      <el-tag
                        v-for="tag in node.tags || []"
                        :key="tag.id"
                        size="small"
                        effect="plain"
                      >
                        {{ getCapabilityTagText(tag) }}
                      </el-tag>
                    </div>
                    <span v-if="index < section.path.length - 1" class="capability-path-arrow">→</span>
                  </template>
                </div>

                <div v-if="section.items?.length" class="capability-items">
                  <div
                    v-for="item in section.items"
                    :key="item.id"
                    class="capability-item"
                  >
                    <div class="capability-item-main">
                      <span class="capability-item-label">{{ getCapabilityItemLabel(item) }}</span>
                      <el-tag size="small" effect="plain" :type="getCapabilityStatusTagType(item.status)">
                        {{ getCapabilityStatusLabel(item.status) }}
                      </el-tag>
                    </div>
                    <div v-if="item.reason_key" class="capability-item-reason">
                      {{ translateCapabilityKey(item.reason_key) }}
                    </div>
                    <div v-if="getCapabilityItemValue(item)" class="capability-item-value">
                      {{ getCapabilityItemValue(item) }}
                    </div>
                    <div v-if="item.tags?.length" class="capability-item-tags">
                      <el-tag
                        v-for="tag in item.tags"
                        :key="tag.id"
                        size="small"
                        effect="plain"
                      >
                        {{ getCapabilityTagText(tag) }}
                      </el-tag>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </el-tab-pane>

        </el-tabs>
        <el-tabs v-else-if="selectedEngine" v-show="authorizationReady" :inert="!authorizationReady || undefined" v-model="detailTab" class="engine-authorization-tabs" type="border-card" @tab-change="selectDetailTab">
          <el-tab-pane v-if="renderedAuthorizationTabs.includes('data-authorization')" :label="t('system.engine.dataAuthorization.title')" name="data-authorization">
            <EngineDataAuthorization v-if="detailTab === 'data-authorization'" :key="selectedEngine.id" :engine="selectedEngine" :authorization-key="authorizationKey" :authorization-ready="authorizationReady" />
          </el-tab-pane>
          <el-tab-pane v-if="renderedAuthorizationTabs.includes('delegations')" :label="t('system.engine.delegations.navigationTitle')" name="delegations">
            <EngineAccessDelegations v-if="detailTab === 'delegations'" :key="selectedEngine.id" :engine-id="selectedEngine.id" />
          </el-tab-pane>
        </el-tabs>
      </div>
      <template #footer>
        <el-button
          v-if="!isAuthorizationView && selectedEngine?.engine_origin === 'general'"
          data-testid="engine-configuration-note"
          :loading="exportingConfiguration"
          :disabled="detailsLoading || Boolean(detailError) || !selectedConnectionDescriptor"
          @click="exportEngineConfiguration"
        >{{ t('system.engine.configurationNote.action') }}</el-button>
        <el-button @click="closeEngineDetails">{{ t('system.engine.dialog.close') }}</el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="deletionDialogVisible"
      :title="t('system.engine.deletionAssessment.title', { name: deletionEngine?.name || '' })"
      width="820px"
      destroy-on-close
      @closed="resetDeletionDialog"
    >
      <el-alert
        v-if="deletionAssessmentError"
        type="error"
        :title="deletionAssessmentError"
        show-icon
        :closable="false"
        class="deletion-alert"
      />
      <el-alert
        v-else-if="deletionImpact.running > 0"
        type="warning"
        :title="t('system.engine.deletionAssessment.runningBlocked', { count: deletionImpact.running })"
        show-icon
        :closable="false"
        class="deletion-alert"
      />

      <div class="deletion-toolbar">
        <span class="deletion-toolbar-label">{{ t('system.engine.deletionAssessment.externalPolicy') }}</span>
        <el-radio-group v-model="deletionExternalPolicy" :disabled="deletionAssessing || deletionSubmitting" @change="runDeletionAssessment">
          <el-radio-button value="delete">{{ t('system.engine.deletionAssessment.deleteExternal') }}</el-radio-button>
          <el-radio-button value="abandon">{{ t('system.engine.deletionAssessment.keepExternal') }}</el-radio-button>
        </el-radio-group>
        <el-button :loading="deletionAssessing" :disabled="deletionSubmitting" @click="runDeletionAssessment">
          {{ t('system.engine.deletionAssessment.refresh') }}
        </el-button>
      </div>

      <div v-loading="deletionAssessing" class="deletion-content">
        <div class="impact-summary">
          <div v-for="item in deletionImpactCards" :key="item.key" class="impact-summary-item">
            <span class="impact-summary-value">{{ item.value }}</span>
            <span class="impact-summary-label">{{ item.label }}</span>
          </div>
        </div>

        <el-table :data="deletionModuleRows" size="small" border empty-text="-">
          <el-table-column :label="t('system.engine.deletionAssessment.module')" min-width="130">
            <template #default="{ row }">{{ cleanupModuleLabel(row.module) }}</template>
          </el-table-column>
          <el-table-column :label="t('system.engine.deletionAssessment.status')" width="110">
            <template #default="{ row }">
              <el-tag size="small" :type="cleanupModuleStatusType(row.status)">
                {{ cleanupModuleStatusLabel(row.status) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="rebindable" :label="t('system.engine.deletionAssessment.rebindable')" width="90" align="right" />
          <el-table-column prop="willDisable" :label="t('system.engine.deletionAssessment.willDisable')" width="90" align="right" />
          <el-table-column prop="willDelete" :label="t('system.engine.deletionAssessment.willDelete')" width="90" align="right" />
          <el-table-column prop="running" :label="t('system.engine.deletionAssessment.running')" width="80" align="right" />
          <el-table-column prop="externalArtifact" :label="t('system.engine.deletionAssessment.externalArtifact')" width="90" align="right" />
          <el-table-column :label="t('system.engine.deletionAssessment.manage')" width="80" align="center">
            <template #default="{ row }">
              <el-link v-if="row.managementPath" :href="row.managementPath" target="_top" type="primary">
                {{ t('system.engine.deletionAssessment.open') }}
              </el-link>
              <span v-else>-</span>
            </template>
          </el-table-column>
        </el-table>

        <div class="deletion-confirmation">
          <div class="deletion-confirmation-label">
            {{ t('system.engine.deletionAssessment.confirmName', { name: deletionEngine?.name || '' }) }}
          </div>
          <el-input
            v-model="deletionConfirmation"
            :placeholder="deletionEngine?.name || ''"
            :disabled="!deletionAssessmentReady || deletionSubmitting"
          />
        </div>
      </div>

      <template #footer>
        <el-button @click="deletionDialogVisible = false">{{ t('system.engine.actions.cancel') }}</el-button>
        <el-button
          type="danger"
          :loading="deletionSubmitting"
          :disabled="!canConfirmEngineDeletion"
          @click="confirmEngineDeletion"
        >
          {{ t('system.engine.actions.cleanupAndDelete') }}
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="jsonViewVisible"
      :title="t('system.engine.capabilityView.actions.viewJson')"
      width="720px"
      append-to-body
      destroy-on-close
    >
      <el-tree
        class="capability-json-tree"
        :data="selectedCapabilitiesView.json_view"
        node-key="key"
        default-expand-all
      >
        <template #default="{ data }">
          <span class="capability-json-node">
            <span class="capability-json-key">{{ data.key }}</span>
            <span v-if="data.value !== undefined && data.value !== ''" class="capability-json-value">
              {{ data.value }}
            </span>
          </span>
        </template>
      </el-tree>
    </el-dialog>
</template>

<script setup>
import { ref, onMounted, onUnmounted, computed, watch } from 'vue'
import { enginesAPI } from '../api/engines'
import { Plus, Edit, Delete, Refresh, Search } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { StorageEngineForm, EngineTypeIcon, requestConsoleBridge, hasDeclaredStorageCapability, hasLiveEngineCatalogCapability, parseCleanupExecutions, saveBlobDownload } from '@common-ui'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { useConsolePageDescriptor } from '@common-ui'
import { createEngineFilters, filterEngineList, getEngineRefreshInterval, paginateEngines } from '../utils/engineList'
import { canDisableExtensionEngine, disabledEngineReadbackMatches } from '../utils/engineLifecycle'
import { hasEngineAddressChanged, switchStorageEngineType } from '../utils/engineForm'
import { compareEngineTypePopularity } from '../utils/engineTypeOrdering'
import { useAuthStore } from '../store/auth'
import { navigateSystemRoute } from '../utils/moduleNavigation'
import { resolveEngineDetailRouteState } from '../utils/routeState'
import EngineAccessDelegations from '../components/engines/EngineAccessDelegations.vue'
import EngineDataAuthorization from '../components/engines/EngineDataAuthorization.vue'
import EngineFilterBar from '../components/engines/EngineFilterBar.vue'
import EngineTableStructure from '../components/engines/EngineTableStructure.vue'
import { supportsEngineTableStructure } from '../utils/engineTableStructure'
import { useEngineAuthorizationSession } from '../utils/engineAuthorizationSession'
import { buildEngineConfigurationNote } from '../utils/engineConfigurationNote'
import { supportsEngineInstanceOverview } from '../utils/engineInstanceOverview'
import TrinoSources from '../components/engines/TrinoSources.vue'
import EngineInstanceOverview from '../components/engines/EngineInstanceOverview.vue'

const { t, te } = useI18n()
const authStore = useAuthStore()
const route = useRoute()
const router = useRouter()

const allEngines = ref([])
const loading = ref(false)
let engineListRequestInFlight = null
const currentPage = ref(1)
const pageSize = ref(10)
const engineFilters = ref(createEngineFilters())
const filteredEngines = computed(() => filterEngineList(allEngines.value, engineFilters.value))
const total = computed(() => filteredEngines.value.length)
const engines = computed(() => paginateEngines(filteredEngines.value, currentPage.value, pageSize.value))
watch(engineFilters, () => { currentPage.value = 1 }, { deep: true })
watch([total, pageSize], () => {
  const lastPage = Math.max(1, Math.ceil(total.value / pageSize.value))
  currentPage.value = Math.min(currentPage.value, lastPage)
})
const disableVisible = ref(false)
const disableTarget = ref(null)
const disableBusy = ref(false)
const disableNeedsRefresh = ref(false)
const disableError = ref('')

const deletionDialogVisible = ref(false)
const deletionEngine = ref(null)
const deletionAssessment = ref(null)
const deletionAssessmentError = ref('')
const deletionAssessmentID = ref('')
const deletionExternalPolicy = ref('delete')
const deletionConfirmation = ref('')
const deletionAssessing = ref(false)
const deletionSubmitting = ref(false)
let deletionAssessmentGeneration = 0

const selectedEngineCapabilityGroup = ref('')

// 资源表单对话框
const dialogVisible = ref(false)
const storageFormRef = ref(null)
const testing = ref(false)
const submitting = ref(false)
const isEdit = ref(false)
const isRestore = ref(false)
const editId = ref(null)
const editingEngine = ref(null)
const spatialWorkspaceCollapse = ref([])
const enablingSpatialWorkspace = ref(false)

// 扩展引擎注册对话框
const extensionDialogVisible = ref(false)
const extensionFormRef = ref(null)
const extensionSubmitting = ref(false)
const extensionTesting = ref(false)
const extensionRuntimeChecking = ref(false)
const extensionRuntimeStatus = ref('idle')
const extensionRuntimeStatusText = ref('')
const extensionProbeResult = ref('')
const extensionCapabilitiesText = ref('')
const extensionRuntimeProtocol = 'addp.workflow/v1'
const extensionForm = ref({
  engine_type: '',
  name: '',
  description: '',
  protocol: 'http',
  host: 'localhost',
  port: 8100
})

const mathWorkflowExample = {
  engine_type: 'math_workflow',
  protocol: 'http',
  host: 'localhost',
  port: 8089
}

const superMapWorkflowExample = {
  engine_type: 'supermap_workflow',
  protocol: 'http',
  host: 'localhost',
  port: 8103
}

const extensionRuntimeStatusTagType = computed(() => {
  const typeMap = {
    online: 'success',
    offline: 'danger',
    checking: 'warning'
  }
  return typeMap[extensionRuntimeStatus.value] || 'info'
})

// 引擎详情弹窗相关
const detailsVisible = ref(false)
const selectedEngine = ref(null)
const { authorizationPending, authorizationReady, authorizationKey } = useEngineAuthorizationSession(authStore, selectedEngine)
const detailTab = ref('basic')
const isAuthorizationView = computed(() => ['data-authorization', 'delegations'].includes(detailTab.value))
useConsolePageDescriptor(router, 'system', {
  title: computed(() => t(isAuthorizationView.value ? 'system.engine.recentAuthorizationTitle' : 'system.engine.recentDetailTitle')),
  subject: computed(() => selectedEngine.value?.name || ''),
  ready: computed(() => Boolean(route.params.id && selectedEngine.value?.name))
})
const detailsLoading = ref(false)
const detailError = ref('')
const jsonViewVisible = ref(false)

const form = ref({
  engine_type: '',
  name: '',
  description: '',
	lifecycle_state: 'active',
  connection_info: {}
})

const replicaMode = ref('none')
const replicaFormRef = ref(null)
const replicaForm = ref({})
const selectedReplica = ref(null)
const canBindReplica = computed(() => authStore.hasPermission('system.engine_access_delegation.create'))
const replicaLabel = row => row.doris_source_id
  ? t('system.engine.replica.bound', { id: row.doris_source_id })
  : t('system.engine.replica.unbound')
const associatedReplicas = computed(() => editingEngine.value
  ? allEngines.value.filter(e => String(e.doris_source_id) === String(editingEngine.value.id) && e.lifecycle_state !== 'deleted')
  : [])
const eligibleReplicas = computed(() => {
  const database = String(form.value.connection_info?.database || '').trim().toLowerCase()
  return allEngines.value.filter(e =>
    String(e.engine_type || '').trim().toLowerCase() === 'doris' &&
    Number(e.doris_source_id) === 0 &&
    e.lifecycle_state === 'active' &&
    String(e.connection_info?.database || '').trim().toLowerCase() === database)
})
const resetReplica = () => {
  selectedReplica.value = null
  replicaForm.value = { engine_type: 'doris', name: '', connection_info: { user: '', database: form.value.connection_info?.database || '' } }
}
watch(replicaMode, resetReplica, { flush: 'sync' })
watch(() => form.value.engine_type, () => { replicaMode.value = 'none' })

const ENGINE_SCAN_POLICY_CHANNEL = 'engine-scan-policy'

const splitEngineAndScanPayload = (value) => {
  const { scan_config, ...enginePayload } = value || {}
  return {
    enginePayload,
    scanConfig: scan_config || null
  }
}

const canExecuteScan = computed(() => authStore.hasPermission('meta.scan_task.execute'))
const scanPolicyLoaded = ref(false)
const scanPolicyLoadFailed = ref(false)

// Console retains disabled PostgreSQL plans and deletes disabled plans for other engines.
const canManageScanPolicy = type => authStore.hasPermission('meta.scan_task.update') &&
  (type === 'postgresql' || authStore.hasPermission('meta.scan_task.delete')) &&
  (!isEdit.value || authStore.hasPermission('meta.scan_task.read'))

const canConfigureScanPolicy = computed(() => !isRestore.value && replicaMode.value !== 'standalone' &&
  editingEngine.value?.doris_source_id == null &&
  canManageScanPolicy(form.value.engine_type) && (!isEdit.value || scanPolicyLoaded.value))

const normalizeScanConfig = (scanConfig) => {
  if (!scanConfig) return null
  const enabled = Boolean(scanConfig.immediate_scan || scanConfig.scheduled_scan)
  return {
    ...scanConfig,
    enabled
  }
}

const engineFromResponse = (response) => response?.data || response

const requestConsoleEngineScanPolicy = (payload) => {
  if (window.parent === window) {
    const scanConfig = normalizeScanConfig(payload.scanConfig)
    if (scanConfig?.enabled) {
      return Promise.reject(new Error('请通过 Console 入口维护元数据扫描计划'))
    }
    return Promise.resolve({})
  }

  return requestConsoleBridge(ENGINE_SCAN_POLICY_CHANNEL, payload, {
    source: 'addp-system',
    timeoutMessage: 'Console 扫描计划编排请求超时'
  })
}

const loadEngineScanConfig = async (engine) => {
  scanPolicyLoaded.value = false
  scanPolicyLoadFailed.value = false
  if (engine.doris_source_id != null || !hasLiveEngineCatalogCapability(engine) || !canManageScanPolicy(engine.engine_type)) return null
  const engineId = engine.id
  try {
    const result = await requestConsoleEngineScanPolicy({
      action: 'load',
      engineId
    })
    scanPolicyLoaded.value = true
    return result.scanConfig || null
  } catch (error) {
    scanPolicyLoadFailed.value = true
    console.warn('load engine scan task failed', error)
    return null
  }
}

const syncEngineScanPolicy = async (engine, scanConfig) => {
  if (!engine?.id || !hasLiveEngineCatalogCapability(engine) || !canConfigureScanPolicy.value ||
    !canManageScanPolicy(engine.engine_type) || !scanConfig) {
    return
  }
  const normalized = normalizeScanConfig({
    ...scanConfig,
    immediate_scan: canExecuteScan.value && scanConfig.immediate_scan
  })
  await requestConsoleEngineScanPolicy({
    action: 'sync',
    engine: {
      id: engine.id,
      name: engine.name,
      engine_type: engine.engine_type
    },
    scanConfig: normalized,
    triggerImmediate: normalized.immediate_scan
  })
}

const syncEngineScanPolicyAfterSave = async (engine, scanConfig) => {
  try {
    await syncEngineScanPolicy(engine, scanConfig)
    return true
  } catch (error) {
    const message = error.response?.data?.error || error.message || t('system.engine.msg.opFailed')
    ElMessage.warning(t('system.engine.msg.scanPolicySyncFailed', { error: message }))
    return false
  }
}

const dialogTitle = computed(() => {
  if (isRestore.value) return t('system.engine.dialog.restore')
  if (isEdit.value) return t('system.engine.dialog.edit')
  return t('system.engine.dialog.addStorage')
})

const engineTypeDescriptors = ref([])
const isPostgisPublisher = type => type === 'geoserver' || type === 'mapserver'
const postgisDelegationInput = ref(null)
const pendingPostgisDelegation = ref(null)
const postgisDelegationConfigured = computed(() => Boolean(
  editingEngine.value?.connection_info?.provision_user && editingEngine.value?.connection_info?.provision_password
))
const editableEngineTypeDescriptors = computed(() => engineTypeDescriptors.value.map(descriptor => {
  if (!isPostgisPublisher(descriptor.type)) return descriptor
  return {
    ...descriptor,
    connection_spec: {
      ...descriptor.connection_spec,
      fields: descriptor.connection_spec.fields.filter(field => !['provision_user', 'provision_password'].includes(field.key))
    }
  }
}))
watch(dialogVisible, () => { pendingPostgisDelegation.value = null })

const matchesPostgisDelegation = config =>
  config?.engine_id === Number(editId.value) &&
  config?.source_engine_id === Number(form.value.connection_info.source_engine_id)

async function importPostgisDelegation(event) {
  const input = event.target
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  pendingPostgisDelegation.value = null
  try {
    if (file.size > 4096) throw new Error()
    const config = JSON.parse(await file.text())
    if (!matchesPostgisDelegation(config) ||
        typeof config.provision_user !== 'string' || !/^addp_gs_delegate_[a-f0-9]{24}$/.test(config.provision_user) ||
        typeof config.provision_password !== 'string' || !/^[A-Za-z0-9_-]{56}$/.test(config.provision_password)) {
      throw new Error()
    }
    pendingPostgisDelegation.value = config
  } catch {
    ElMessage.error(t('system.engine.postgisOnboarding.invalid'))
  }
}


const storageEngineTypeOptions = computed(() => engineTypeDescriptors.value.filter(descriptor =>
  descriptor.type !== 'iceberg_rest' || authStore.hasPermission('system.engine_access_delegation.create')
).map(descriptor => {
  const descriptionKey = `system.engine.registerPanel.types.${descriptor.type}`
  const translatedDescription = t(descriptionKey)
  return {
    value: descriptor.type,
    group: descriptor.registration_group,
    label: getEngineTypeLabel(descriptor.type),
    desc: translatedDescription === descriptionKey ? descriptor.display_name : translatedDescription
  }
}))

const engineTypeSearch = ref('')
const expandedEngineGroups = ref([])
const engineRegistrationGroupOrder = ['tabular', 'compute', 'dynamic_schema', 'key_value', 'graph', 'object', 'file', 'event_stream']
const engineRegistrationGroupLabel = group => {
  const key = `system.engine.registerPanel.groups.${group}`
  return te(key) ? t(key) : group
}
const visibleEngineTypeGroups = computed(() => {
  const search = engineTypeSearch.value.trim().toLocaleLowerCase()
  const groups = new Map(engineRegistrationGroupOrder.map(group => [group, []]))
  for (const item of storageEngineTypeOptions.value) {
    if (isEdit.value && item.value !== form.value.engine_type) continue
    if (!isEdit.value && search && !`${item.label} ${item.value}`.toLocaleLowerCase().includes(search)) continue
    if (!groups.has(item.group)) groups.set(item.group, [])
    groups.get(item.group).push(item)
  }
  return [...groups].filter(([, items]) => items.length).map(([id, items]) => ({
    id, items: items.sort(compareEngineTypePopularity)
  }))
})

watch(engineTypeSearch, () => {
  expandedEngineGroups.value = engineTypeSearch.value.trim()
    ? visibleEngineTypeGroups.value.map(group => group.id)
    : storageEngineTypeOptions.value.filter(item => item.value === form.value.engine_type).map(item => item.group)
})
watch(dialogVisible, visible => {
  if (!visible) return
  engineTypeSearch.value = ''
  expandedEngineGroups.value = storageEngineTypeOptions.value
    .filter(item => item.value === form.value.engine_type).map(item => item.group)
})

const selectedCapabilitiesView = computed(() => {
  const view = selectedEngine.value?.capabilities_view
  if (view && typeof view === 'object') {
    return {
      summary: Array.isArray(view.summary) ? view.summary : [],
      sections: Array.isArray(view.sections) ? view.sections : [],
      json_view: Array.isArray(view.json_view) ? view.json_view : []
    }
  }

  return {
    summary: [],
    sections: [],
    json_view: []
  }
})

const hasSelectedCapabilitiesView = computed(() => {
  const view = selectedCapabilitiesView.value
  return view.summary.length > 0 || view.sections.length > 0 || view.json_view.length > 0
})

const exportingConfiguration = ref(false)
const selectedConnectionDescriptor = computed(() => engineTypeDescriptors.value.find(
  descriptor => descriptor.type === selectedEngine.value?.engine_type && descriptor.connection_spec?.fields
))

const exportEngineConfiguration = async () => {
  const id = selectedEngine.value.id
  exportingConfiguration.value = true
  try {
    const engine = await enginesAPI.getById(id)
    const descriptor = engineTypeDescriptors.value.find(item => item.type === engine.engine_type)
    const view = normalizeCapabilitiesView(engine.capabilities_view)
    const note = buildEngineConfigurationNote({
      engine, descriptor, generatedAt: new Date().toISOString(), t,
      summary: view.summary.map(getCapabilityViewText),
      sections: view.sections.map(section => ({
        title: translateCapabilityKey(section.title_key, section.id),
        description: section.description_key ? translateCapabilityKey(section.description_key) : '',
        status: getCapabilityStatusLabel(section.status),
        rows: (section.items || []).map(item => [getCapabilityItemLabel(item), [
          getCapabilityStatusLabel(item.status), getCapabilityItemValue(item),
          item.reason_key ? translateCapabilityKey(item.reason_key) : '',
          ...(item.tags || []).map(getCapabilityTagText)
        ].filter(Boolean).join(' / ')])
      }))
    })
    saveBlobDownload(new Blob([note.content], { type: 'text/markdown;charset=utf-8' }), note.fileName)
  } catch {
    ElMessage.error(t('system.engine.configurationNote.failed'))
  } finally {
    exportingConfiguration.value = false
  }
}

const superMapWorkspaces = computed(() => findSuperMapSpatialWorkspaces(editingEngine.value))

const showSpatialWorkspacePanel = computed(() => {
  return Boolean(
    isEdit.value &&
    superMapWorkspaces.value.length > 0
  )
})

const workspaceProductKey = (workspace) => {
  return String(workspace?.kind || '').toLowerCase() === 'sdx_postgresql'
    ? 'system.engine.spatialWorkspace.postgresql'
    : 'system.engine.spatialWorkspace.postgis'
}

const workspaceKey = (workspace) => `supermap-${String(workspace?.kind || 'unknown').toLowerCase()}`

const canEnableSuperMapWorkspace = (workspace) => {
  const kind = String(workspace?.kind || '').toLowerCase()
  return Boolean(workspace?.can_enable && (kind === 'sdx_postgis' || workspace?.bound_runtime_engine_id))
}

const spatialWorkspaceStateText = (workspace) => {
  const state = workspace?.state || 'unknown'
  return translateCapabilityKey(`system.engine.capabilityView.values.${capabilityKeySegment(state)}`, state)
}

const spatialWorkspaceRiskText = (workspace) => {
  const risk = workspace?.risk_level || 'unknown'
  return translateCapabilityKey(`system.engine.capabilityView.values.${capabilityKeySegment(risk)}`, risk)
}

const spatialWorkspaceStateTagType = (workspace) => {
  const state = String(workspace?.state || '').toLowerCase()
  if (state === 'detected' || state === 'enabled') return 'success'
  if (state === 'not_detected') return 'warning'
  return 'warning'
}

// 对连接配置字段进行排序显示
const sortedConnectionInfo = computed(() => {
  if (!selectedEngine.value?.connection_info) {
    return []
  }

  const fieldOrder = ['host', 'port', 'database', 'user', 'password', 'sslmode']
  const connectionInfo = selectedEngine.value.connection_info
  const entries = Object.entries(connectionInfo)

  const sorted = entries.sort((a, b) => {
    const [keyA] = a
    const [keyB] = b
    const indexA = fieldOrder.indexOf(keyA)
    const indexB = fieldOrder.indexOf(keyB)

    if (indexA !== -1 && indexB === -1) return -1
    if (indexA === -1 && indexB !== -1) return 1
    if (indexA !== -1 && indexB !== -1) return indexA - indexB
    return keyA.localeCompare(keyB)
  })

  return sorted
})

const normalizeCapabilitiesView = (view) => {
  if (!view || typeof view !== 'object') {
    return { summary: [], sections: [], json_view: [] }
  }
  return {
    summary: Array.isArray(view.summary) ? view.summary : [],
    sections: Array.isArray(view.sections) ? view.sections : [],
    json_view: Array.isArray(view.json_view) ? view.json_view : []
  }
}

const normalizeCapabilitiesObject = (capabilities) => {
  if (!capabilities) return null
  if (typeof capabilities === 'string') {
    try {
      return JSON.parse(capabilities)
    } catch {
      return null
    }
  }
  return typeof capabilities === 'object' ? capabilities : null
}

const spatialWorkspacesFromEngine = (engine) => {
  const capabilities = normalizeCapabilitiesObject(engine?.capabilities)
  const workspaces = capabilities?.extensions?.spatial_workspaces
  return Array.isArray(workspaces) ? workspaces : []
}

const findSuperMapSpatialWorkspaces = (engine) => {
  return spatialWorkspacesFromEngine(engine).filter(workspace => (
    String(workspace?.ecosystem || '').toLowerCase() === 'supermap' &&
    ['sdx_postgis', 'sdx_postgresql'].includes(String(workspace?.kind || '').toLowerCase())
  ))
}

const getCapabilitySummaryTags = (engine) => {
  const summary = normalizeCapabilitiesView(engine.capabilities_view).summary
  return summary.length > 0
    ? summary
    : [{ id: 'none', label_key: 'system.engine.capabilities.none', status: 'unknown' }]
}

const handlePageSizeChange = () => {
  currentPage.value = 1
}

const getEngineTypeLabel = (type, engine = null) => {
  const labelKey = `system.engine.typeNames.${type}`
  if (te(labelKey)) return t(labelKey)
  return engineTypeDescriptors.value.find(descriptor => descriptor.type === type)?.display_name || humanizeCapabilityValue(type)
}

const getEngineTypeColor = (type) => {
  return type ? 'info' : 'info'
}

const canEditEngine = (row) => {
	return ((row.engine_type !== 'iceberg_rest' && row.doris_source_id == null) || authStore.hasPermission('system.engine_access_delegation.create')) && authStore.hasPermission('system.engine.update') && !row.is_builtin && row.engine_origin === 'general' && !['deleting', 'deleted'].includes(row.lifecycle_state)
}

const warehouseStorageEngines = computed(() => allEngines.value.filter(engine =>
  !engine.is_builtin && engine.lifecycle_state === 'active' && ['minio', 's3', 'rustfs'].includes(engine.engine_type)
))

const getLifecycleTagType = (state) => ({
	active: 'success',
	disabled: 'info',
	deleting: 'warning',
	deleted: 'danger'
}[state] || 'info')

const getLifecycleLabel = (state) => t(`system.engine.status.${state || 'disabled'}`)

const formatDate = (dateString) => {
  return new Date(dateString).toLocaleString()
}

const translateCapabilityKey = (key, fallback = '') => {
  if (!key) return humanizeCapabilityValue(fallback)
  const translated = t(key)
  if (translated && translated !== key) return translated
  return humanizeCapabilityValue(fallback || key.split('.').pop())
}

const humanizeCapabilityValue = (value) => {
  if (value === undefined || value === null || value === '') return '-'
  return String(value)
    .replace(/[_-]+/g, ' ')
    .replace(/\b\w/g, char => char.toUpperCase())
}

const getCapabilityStatusTagType = (status) => {
  const typeMap = {
    available: 'success',
    engine_unavailable: 'info',
    installed: 'success',
    not_installed: 'info'
  }
  return typeMap[status] || 'info'
}

const getCapabilityStatusLabel = (status) => {
  const key = `system.engine.capabilityView.status.${status || 'unknown'}`
  return translateCapabilityKey(key, status || 'unknown')
}

const getCapabilityViewText = (item) => {
  if (!item) return '-'
  const base = item.value_key
    ? translateCapabilityKey(item.value_key, item.value)
    : translateCapabilityKey(item.label_key, item.value || item.id)
  if (item.value && item.value_key && base !== item.value) {
    return base
  }
  return item.value && !item.value_key ? `${base}: ${item.value}` : base
}

const getCapabilityPathLabel = (node) => {
  if (!node) return '-'
  return translateCapabilityKey(node.label_key, node.value || node.id)
}

const getCapabilityItemLabel = (item) => {
  return translateCapabilityKey(item.label_key, item.value || item.id)
}

const getCapabilityItemValue = (item) => {
  if (!item) return ''
  if (item.value_key) return translateCapabilityKey(item.value_key, item.value)
  return item.value || ''
}

const translateCapabilityTagValue = (tag) => {
  if (!tag?.value || !tag?.id) return tag?.value || ''
  const prefix = String(tag.id).endsWith(`_${tag.value}`)
    ? String(tag.id).slice(0, -String(tag.value).length - 1)
    : ''
  if (prefix) {
    const key = `system.engine.capabilityView.${capabilityKeyNamespace(prefix)}.${capabilityKeySegment(tag.value)}`
    const translated = t(key)
    if (translated && translated !== key) return translated
  }
  if (String(tag.id) === 'default_language') {
    const key = `system.engine.capabilityView.language.${capabilityKeySegment(tag.value)}`
    const translated = t(key)
    if (translated && translated !== key) return translated
  }
  return tag.value
}

const capabilityKeyNamespace = (prefix) => {
  return String(prefix).replace(/_([a-z])/g, (_, char) => char.toUpperCase())
}

const capabilityKeySegment = (value) => {
  return String(value).replace(/[_-]+([a-zA-Z0-9])/g, (_, char) => char.toUpperCase())
}

const getCapabilityTagText = (tag) => {
  if (!tag) return '-'
  if (tag.label_key) {
    const label = translateCapabilityKey(tag.label_key, tag.value || tag.id)
    if (tag.value && tag.label_key.includes('.values.')) {
      return `${label}: ${translateCapabilityTagValue(tag)}`
    }
    return label
  }
  return translateCapabilityTagValue(tag) || humanizeCapabilityValue(tag.id)
}

// 获取最近检测结果标签
const getConnectionStatusLabel = (status) => {
  const labelMap = {
    'online': t('system.engine.connection.online'),
    'offline': t('system.engine.connection.offline'),
    'unknown': t('system.engine.connection.unknown'),
    'checking': t('system.engine.connection.checking')
  }
  return labelMap[status] || t('system.engine.connection.notChecked')
}

// 获取最近检测结果图标 CSS class
const getConnectionStatusClass = (status) => {
  const classMap = {
    'online': 'status-online',
    'offline': 'status-offline',
    'unknown': 'status-unknown',
    'checking': 'status-checking'
  }
  return classMap[status] || 'status-unknown'
}

// 获取最近检测结果提示信息
const getConnectionTooltip = (row) => {
  if (!row.connection_status) return t('system.engine.connection.notChecked')

  let tooltip = t('system.engine.connection.statusLine', { status: getConnectionStatusLabel(row.connection_status) })

  if (row.last_check_at) {
    tooltip += `\n${t('system.engine.connection.lastCheck', { time: formatDate(row.last_check_at) })}`
  }

  if (row.check_message) {
    tooltip += `\n${t('system.engine.connection.detail', { msg: row.check_message })}`
  }

  return tooltip
}

const syncSelectedEngineProjection = (response) => {
  if (!selectedEngine.value) return
  const latest = response.find(engine => String(engine.id) === String(selectedEngine.value.id))
  if (!latest) return
  const { connection_info: _maskedConnectionInfo, ...latestProjection } = latest
  selectedEngine.value = { ...selectedEngine.value, ...latestProjection }
}

const loadEngines = ({ silent = false } = {}) => {
  if (engineListRequestInFlight) return Promise.resolve(false)
  if (!silent) loading.value = true
  engineListRequestInFlight = (async () => {
    try {
      const response = await enginesAPI.list()
      if (!Array.isArray(response)) throw new TypeError('System engine list response must be an array')
      allEngines.value = response
      syncSelectedEngineProjection(response)
      return true
    } catch {
      if (!silent) ElMessage.error(t('system.engine.msg.loadFailed'))
      return false
    } finally {
      if (!silent) loading.value = false
      engineListRequestInFlight = null
    }
  })()
  return engineListRequestInFlight
}

const canDisableEngine = engine => canDisableExtensionEngine(engine, authStore.hasPermission('system.engine.update'))

const openDisableEngine = engine => {
  if (!canDisableEngine(engine)) return
  // Freeze the user's observed version; background polling cannot advance this baseline.
  disableTarget.value = { id: engine.id, name: engine.name, version: engine.version, engine_origin: engine.engine_origin, lifecycle_state: engine.lifecycle_state }
  disableError.value = ''
  disableNeedsRefresh.value = false
  disableVisible.value = true
}

const readDisableEngine = async () => {
  // Drain any older poll before starting the canonical list readback.
  if (engineListRequestInFlight) await engineListRequestInFlight
  const [loaded, detail] = await Promise.all([loadEngines({ silent: true }), enginesAPI.getById(disableTarget.value.id)])
  const listed = allEngines.value.find(engine => String(engine.id) === String(disableTarget.value.id))
  if (!loaded || !detail || String(detail.id) !== String(disableTarget.value.id)) throw new Error('Engine readback failed')
  return { detail, listed }
}

const completeDisableEngine = () => {
  disableVisible.value = false
  ElMessage.success(t('system.engine.disable.success'))
}

const refreshDisableEngine = async () => {
  if (disableBusy.value) return
  disableBusy.value = true
  try {
    const { detail, listed } = await readDisableEngine()
    if (disabledEngineReadbackMatches(disableTarget.value, detail, listed)) {
      completeDisableEngine()
      return
    }
    if (!canDisableEngine(detail) || detail.version < disableTarget.value.version || !listed || listed.version !== detail.version || listed.lifecycle_state !== detail.lifecycle_state) throw new Error('Engine readback is not actionable')
    // Only this explicit read establishes a new confirmation baseline.
    disableTarget.value = { id: detail.id, name: detail.name, version: detail.version, engine_origin: detail.engine_origin, lifecycle_state: detail.lifecycle_state }
    disableNeedsRefresh.value = false
    disableError.value = ''
  } catch {
    disableNeedsRefresh.value = true
    disableError.value = 'readFailed'
  } finally {
    disableBusy.value = false
  }
}

const submitDisableEngine = async () => {
  if (disableBusy.value || disableNeedsRefresh.value || !canDisableEngine(disableTarget.value)) return
  disableBusy.value = true
  disableError.value = ''
  // Any uncertain write outcome requires an explicit read, never an automatic retry.
  disableNeedsRefresh.value = true
  let written = false
  try {
    const target = disableTarget.value
    const response = await enginesAPI.update(target.id, { version: target.version, lifecycle_state: 'disabled' })
    written = true
    if (!disabledEngineReadbackMatches(target, response, response) || response.version <= target.version) throw new Error('Invalid engine update response')
    disableTarget.value = { ...target, version: response.version }
    allEngines.value = allEngines.value.map(engine => String(engine.id) === String(target.id) ? { ...engine, version: response.version, lifecycle_state: response.lifecycle_state } : engine)
    syncSelectedEngineProjection([response])
    const { detail, listed } = await readDisableEngine()
    if (!disabledEngineReadbackMatches({ ...target, version: response.version }, detail, listed)) throw new Error('Engine disable not confirmed')
    completeDisableEngine()
  } catch (error) {
    disableError.value = written ? 'readFailed' : error.response?.data?.error_code === 'resource_version_conflict' ? 'conflict' : 'failed'
  } finally {
    disableBusy.value = false
  }
}

const loadEngineTypeDescriptors = async () => {
  try {
    const response = await enginesAPI.listTypes()
    if (!Array.isArray(response) || response.some(descriptor =>
      !descriptor || typeof descriptor.type !== 'string' || !descriptor.type.trim() ||
      typeof descriptor.registration_group !== 'string' || !descriptor.registration_group.trim()
    )) {
      engineTypeDescriptors.value = []
      return
    }
    engineTypeDescriptors.value = response
  } catch (error) {
    engineTypeDescriptors.value = []
    console.error(error)
  }
}

const refreshEngines = async () => {
  const [loaded] = await Promise.all([loadEngines(), loadEngineTypeDescriptors()])
  if (loaded) ElMessage.success(t('system.engine.msg.refreshed'))
}

const selectStorageEngineType = (engineType) => {
  if (isEdit.value) return
  if (form.value.engine_type === engineType) return

  form.value = switchStorageEngineType(form.value, engineType)
}

const showAddStorageDialog = () => {
  isEdit.value = false
  scanPolicyLoadFailed.value = false
  isRestore.value = false
  editId.value = null
  selectedEngineCapabilityGroup.value = 'storage'
  resetForm()
  form.value = {
    ...form.value,
    engine_type: storageEngineTypeOptions.value[0]?.value || ''
  }
  dialogVisible.value = true
}

const showAddExtensionDialog = () => {
  resetExtensionForm()
  extensionDialogVisible.value = true
}

const fillMathWorkflowExample = () => {
  extensionForm.value = {
    ...mathWorkflowExample,
    name: t('system.engine.extensionForm.mathExampleName'),
    description: t('system.engine.extensionForm.mathExampleDescription')
  }
  extensionCapabilitiesText.value = ''
  extensionProbeResult.value = ''
  resetExtensionRuntimeStatus()
}

const fillSuperMapWorkflowExample = () => {
  extensionForm.value = {
    ...superMapWorkflowExample,
    name: t('system.engine.extensionForm.superMapExampleName'),
    description: t('system.engine.extensionForm.superMapExampleDescription')
  }
  extensionCapabilitiesText.value = JSON.stringify({
    ...buildDefaultWorkflowCapabilities('supermap_workflow'),
    compute: { workflow: {
      ...buildDefaultWorkflowCapabilities('supermap_workflow').compute.workflow,
      storage_access: { read_engine_types: ['postgresql', 'nfs'], write_engine_types: ['postgresql', 'nfs'] }
    } }
  }, null, 2)
  extensionProbeResult.value = ''
  resetExtensionRuntimeStatus()
}

const parseExtensionCapabilities = () => {
  const text = extensionCapabilitiesText.value.trim()
  if (!text) return null

  try {
    return JSON.parse(text)
  } catch (error) {
    ElMessage.error(t('system.engine.msg.capabilitiesJsonInvalid'))
    return false
  }
}

const buildDefaultWorkflowCapabilities = (engineType) => ({
  schema_version: 'engine.capabilities/v1',
  engine_type: engineType,
  engine_family: 'workflow',
  compute: {
    workflow: {
      supported: true,
      runtime_api: extensionRuntimeProtocol,
      dynamic_operators: true,
      supported_operator_mode: ['workflow', 'direct']
    }
  }
})

const extensionCreateSuccessMessage = (probe) => {
  const operatorsCount = Number(probe?.operators_count)
  if (Number.isFinite(operatorsCount)) {
    return t('system.engine.msg.extensionCreateSuccessWithProbe', { count: operatorsCount })
  }
  return t('system.engine.msg.createSuccess')
}

const extensionProbeSuccessMessage = (probe) => {
  const operatorsCount = Number(probe?.operators_count)
  if (Number.isFinite(operatorsCount)) {
    return t('system.engine.msg.extensionProbeSuccessWithOperators', { count: operatorsCount })
  }
  return t('system.engine.msg.extensionProbeSuccess')
}

const buildExtensionPayload = () => {
  const engineType = String(extensionForm.value.engine_type || '').trim()
  const name = String(extensionForm.value.name || '').trim()
  const host = String(extensionForm.value.host || '').trim()
  const protocol = String(extensionForm.value.protocol || 'http').trim()
  const port = Number(extensionForm.value.port)

  if (!engineType || !name || !host || !protocol || !Number.isInteger(port) || port <= 0) {
    ElMessage.warning(t('system.engine.msg.fillRequired'))
    return null
  }

  const capabilities = parseExtensionCapabilities()
  if (capabilities === false) {
    return null
  }

  const payload = {
    engine_type: engineType,
    engine_origin: 'extension',
    name,
    description: extensionForm.value.description,
    connection_info: {
      protocol,
      host,
      port
    }
  }
  payload.capabilities = capabilities || buildDefaultWorkflowCapabilities(engineType)
  return payload
}

const probeExtensionPayload = async (payload) => {
  const probeResponse = await enginesAPI.testConnectionBeforeCreate(payload)
  if (!probeResponse?.success) {
    throw new Error(probeResponse?.error || probeResponse?.message || t('system.engine.msg.opFailed'))
  }
  return probeResponse
}

const testExtensionBeforeCreate = async () => {
  const payload = buildExtensionPayload()
  if (!payload) return

  extensionTesting.value = true
  try {
    const probeResponse = await probeExtensionPayload(payload)
    extensionProbeResult.value = extensionProbeSuccessMessage(probeResponse.probe)
    setExtensionRuntimeOnline(probeResponse.probe)
    ElMessage.success(extensionProbeResult.value)
  } catch (error) {
    extensionProbeResult.value = ''
    setExtensionRuntimeOffline(error)
    ElMessage.error(t('system.engine.msg.testFailed', { error: error.response?.data?.error || error.message }))
  } finally {
    extensionTesting.value = false
  }
}

const setExtensionRuntimeOnline = (probe) => {
  extensionRuntimeStatus.value = 'online'
  extensionRuntimeStatusText.value = extensionProbeSuccessMessage(probe)
}

const setExtensionRuntimeOffline = (error) => {
  extensionRuntimeStatus.value = 'offline'
  const message = error?.response?.data?.error || error?.message || t('system.engine.msg.opFailed')
  extensionRuntimeStatusText.value = t('system.engine.extensionForm.runtimeOffline', { error: message })
}

const resetExtensionRuntimeStatus = () => {
  extensionRuntimeStatus.value = 'idle'
  extensionRuntimeStatusText.value = ''
}

const checkExtensionRuntimeStatus = async () => {
  const payload = buildExtensionPayload()
  if (!payload) return

  extensionRuntimeChecking.value = true
  extensionRuntimeStatus.value = 'checking'
  extensionRuntimeStatusText.value = t('system.engine.extensionForm.runtimeChecking')
  try {
    const probeResponse = await probeExtensionPayload(payload)
    setExtensionRuntimeOnline(probeResponse.probe)
  } catch (error) {
    setExtensionRuntimeOffline(error)
  } finally {
    extensionRuntimeChecking.value = false
  }
}

const submitExtensionForm = async () => {
  const payload = buildExtensionPayload()
  if (!payload) return

  extensionSubmitting.value = true
  try {
    const probeResponse = await probeExtensionPayload(payload)
    await enginesAPI.create(payload)
    ElMessage.success(extensionCreateSuccessMessage(probeResponse.probe))
    extensionDialogVisible.value = false
    await loadEngines()
  } catch (error) {
    ElMessage.error(error.response?.data?.error || error.message || t('system.engine.msg.opFailed'))
  } finally {
    extensionSubmitting.value = false
  }
}

const editEngine = async (row) => {
  if (!canEditEngine(row)) {
    ElMessage.warning(t('system.engine.msg.extensionEditUnsupported'))
    return
  }

  isEdit.value = true
  isRestore.value = false
  editId.value = row.id
  editingEngine.value = row
  spatialWorkspaceCollapse.value = []

  selectedEngineCapabilityGroup.value = 'storage'

  const scanConfig = await loadEngineScanConfig(row)
  form.value = {
    engine_type: row.engine_type,
    name: row.name,
    description: row.description,
		lifecycle_state: row.lifecycle_state,
    connection_info: { ...row.connection_info },
    ...(scanConfig ? { scan_config: scanConfig } : {})
  }

  dialogVisible.value = true
}

const restoreEngine = (row) => {
	isEdit.value = true
	isRestore.value = true
	editId.value = row.id
	editingEngine.value = row
	selectedEngineCapabilityGroup.value = 'storage'
	form.value = {
		engine_type: row.engine_type,
		name: row.name,
		description: row.description,
		lifecycle_state: row.lifecycle_state,
		connection_info: { ...row.connection_info }
	}
	dialogVisible.value = true
}

const enableSuperMapSpatialWorkspace = async (workspace) => {
  if (!canEnableSuperMapWorkspace(workspace)) {
    ElMessage.warning(t(`${workspaceProductKey(workspace)}.unavailable`))
    return
  }

  try {
    await ElMessageBox.confirm(
      t(`${workspaceProductKey(workspace)}.confirmMessage`),
      t(`${workspaceProductKey(workspace)}.confirmTitle`),
      {
        confirmButtonText: t(`${workspaceProductKey(workspace)}.enable`),
        cancelButtonText: t('system.engine.actions.cancel'),
        type: 'error'
      }
    )
  } catch {
    return
  }

  enablingSpatialWorkspace.value = true
  try {
    const response = await enginesAPI.enableSpatialWorkspace(editId.value, workspace.ecosystem, workspace.kind)
    const updatedEngine = engineFromResponse(response)
    if (updatedEngine) {
      editingEngine.value = updatedEngine
    }
    ElMessage.success(t(`${workspaceProductKey(workspace)}.enableSuccess`))
    await loadEngines()
  } catch (error) {
    ElMessage.error(error.response?.data?.error || error.message || t('system.engine.msg.opFailed'))
  } finally {
    enablingSpatialWorkspace.value = false
  }
}

const testBeforeCreate = async () => {
  const formRef = storageFormRef.value
  const valid = await formRef?.validate()
  if (!valid) {
    ElMessage.warning(t('system.engine.msg.fillRequired'))
    return
  }

  testing.value = true
  try {
    const response = isEdit.value && !isRestore.value
      ? await enginesAPI.testExistingConnection(editId.value, { connection_info: form.value.connection_info })
      : await enginesAPI.testConnection(splitEngineAndScanPayload(form.value).enginePayload)

    if (response.success) {
      ElMessage.success(t('system.engine.msg.testSuccess'))
    } else {
      ElMessage.error(t('system.engine.msg.testFailed', { error: response.error || response.message }))
    }
  } catch (error) {
    ElMessage.error(t('system.engine.msg.testFailed', { error: error.response?.data?.error || error.message }))
  } finally {
    testing.value = false
  }
}

const testConnection = async (row) => {
  try {
    const response = await enginesAPI.testExistingConnection(row.id)
    if (response.success) {
      ElMessage.success(t('system.engine.msg.testSuccess'))
      await loadEngines()
    } else {
      ElMessage.error(t('system.engine.msg.testFailed', { error: response.error || response.message }))
      await loadEngines()
    }
  } catch (error) {
    ElMessage.error(t('system.engine.msg.testFailed', { error: error.response?.data?.error || error.message }))
    await loadEngines()
  }
}

const submitForm = async () => {
  const formRef = storageFormRef.value
  const valid = await formRef?.validate()
  if (!valid) return

  const { enginePayload, scanConfig } = splitEngineAndScanPayload(form.value)
  const submitData = { ...enginePayload }
  if (form.value.engine_type === 'doris' && !isRestore.value && replicaMode.value !== 'none') {
    if (!canBindReplica.value) return
    if (replicaMode.value === 'standalone') submitData.doris_read_only = true
    if (replicaMode.value === 'new') {
      if (!await replicaFormRef.value?.validate()) return
      const { name, description, connection_info } = replicaFormRef.value.formState
      submitData.doris_replica = { name, description, connection_info }
    }
    if (replicaMode.value === 'existing') {
      const selected = selectedReplica.value
      if (!eligibleReplicas.value.some(item => item.id === selected?.id && item.version === selected.version)) {
        ElMessage.warning(t('system.engine.replica.choose'))
        return
      }
      submitData.doris_replica = { engine_id: Number(selected.id), version: selected.version }
    }
  }
  if (pendingPostgisDelegation.value) {
    const config = pendingPostgisDelegation.value
    if (!matchesPostgisDelegation(config)) {
      ElMessage.error(t('system.engine.postgisOnboarding.invalid'))
      return
    }
    submitData.connection_info = {
      ...enginePayload.connection_info,
      provision_user: config.provision_user,
      provision_password: config.provision_password
    }
  }

  if (isEdit.value) {
    submitData.version = editingEngine.value.version
  }
  if (isEdit.value && editingEngine.value) {
    const descriptor = engineTypeDescriptors.value.find(item => item.type === editingEngine.value.engine_type)
    if (hasEngineAddressChanged(descriptor, editingEngine.value.connection_info, submitData.connection_info)) {
      try {
        await ElMessageBox.confirm(
          t('system.engine.msg.relocateConfirm', { id: editId.value }),
          t('system.engine.msg.relocateTitle'),
          { type: 'warning', confirmButtonText: t('system.engine.actions.save'), cancelButtonText: t('system.engine.actions.cancel') }
        )
      } catch {
        return
      }
      submitData.confirm_same_engine = true
    }
  }

  submitting.value = true
  try {
    if (isRestore.value) {
      await enginesAPI.restore(editId.value, submitData)
      ElMessage.success(t('system.engine.msg.restoreSuccess'))
    } else if (isEdit.value) {
      const response = await enginesAPI.update(editId.value, submitData)
      if (scanConfig) {
        await syncEngineScanPolicyAfterSave(engineFromResponse(response) || { id: editId.value, name: submitData.name }, scanConfig)
      }
      ElMessage.success(t('system.engine.msg.updateSuccess'))
    } else {
      const response = await enginesAPI.create(submitData)
      await syncEngineScanPolicyAfterSave(engineFromResponse(response), scanConfig)
      ElMessage.success(t('system.engine.msg.createSuccess'))
    }
    dialogVisible.value = false
    loadEngines()
  } catch (error) {
    ElMessage.error(error.response?.data?.error || error.message || t('system.engine.msg.opFailed'))
  } finally {
    submitting.value = false
  }
}

const deleteEngine = async (row) => {
  if (row.is_builtin) {
    ElMessage.warning(t('system.engine.msg.builtinCannotDelete'))
    return
  }

	deletionEngine.value = row
	deletionExternalPolicy.value = 'delete'
	deletionConfirmation.value = ''
	deletionDialogVisible.value = true
	await runDeletionAssessment()
}

const unwrapAPIData = (value) => value?.data || value

const waitForDeletionAssessment = async (engineID, assessmentID, generation) => {
	for (let attempt = 0; attempt < 45; attempt += 1) {
		if (generation !== deletionAssessmentGeneration || !deletionDialogVisible.value) return
		const response = await enginesAPI.getDeletionAssessment(engineID, assessmentID)
		const assessment = unwrapAPIData(response)
    if (generation !== deletionAssessmentGeneration || !deletionDialogVisible.value) return
    parseCleanupExecutions(assessment)
		deletionAssessment.value = assessment
		if (['success', 'failed', 'timeout', 'cancelled'].includes(assessment?.status)) {
			if (assessment.status !== 'success') {
				deletionAssessmentError.value = t('system.engine.deletionAssessment.failedStatus', { status: assessment.status })
			}
			return
		}
		await new Promise(resolve => window.setTimeout(resolve, 1000))
	}
	throw new Error(t('system.engine.deletionAssessment.timeout'))
}

const runDeletionAssessment = async () => {
	if (!deletionEngine.value?.id) return
	const generation = ++deletionAssessmentGeneration
	deletionAssessing.value = true
	deletionAssessment.value = null
	deletionAssessmentID.value = ''
	deletionAssessmentError.value = ''
	deletionConfirmation.value = ''
	try {
		const response = await enginesAPI.createDeletionAssessment(deletionEngine.value.id, {
			request_id: crypto.randomUUID(),
      external_artifact_policy: deletionExternalPolicy.value
		})
    if (generation !== deletionAssessmentGeneration || !deletionDialogVisible.value) return
		const assessmentID = unwrapAPIData(response)?.assessment_id
		if (!assessmentID) throw new Error(t('system.engine.deletionAssessment.invalidResponse'))
		deletionAssessmentID.value = assessmentID
		await waitForDeletionAssessment(deletionEngine.value.id, assessmentID, generation)
	} catch (error) {
		if (generation !== deletionAssessmentGeneration) return
    deletionAssessment.value = null
		deletionAssessmentError.value = error.response?.data?.error || error.message || t('system.engine.msg.opFailed')
	} finally {
		if (generation === deletionAssessmentGeneration) deletionAssessing.value = false
	}
}

const deletionImpact = computed(() => deletionAssessment.value?.summary?.impact || {})
const deletionModuleRows = computed(() => (deletionAssessment.value?.module_executions || []).map(row => ({
  module: row.module, status: row.status,
  rebindable: row.receipt ? row.receipt.impact?.rebindable ?? 0 : '—',
  willDisable: row.receipt ? row.receipt.impact?.will_disable ?? 0 : '—',
  willDelete: row.receipt ? row.receipt.impact?.will_delete ?? 0 : '—',
  running: row.receipt ? row.receipt.impact?.running ?? 0 : '—',
  externalArtifact: row.receipt ? row.receipt.impact?.external_artifact ?? 0 : '—',
  managementPath: ''
})))

const deletionImpactCards = computed(() => ([
	{ key: 'rebindable', label: t('system.engine.deletionAssessment.rebindable'), value: deletionImpact.value.rebindable ?? '—' },
	{ key: 'willDisable', label: t('system.engine.deletionAssessment.willDisable'), value: deletionImpact.value.will_disable ?? '—' },
	{ key: 'willDelete', label: t('system.engine.deletionAssessment.willDelete'), value: deletionImpact.value.will_delete ?? '—' },
	{ key: 'running', label: t('system.engine.deletionAssessment.running'), value: deletionImpact.value.running ?? '—' },
	{ key: 'externalArtifact', label: t('system.engine.deletionAssessment.externalArtifact'), value: deletionImpact.value.external_artifact ?? '—' }
]))

const deletionAssessmentReady = computed(() => {
 const value=deletionAssessment.value
 const rows=value?.module_executions
 return value?.status === 'success' && !deletionAssessmentError.value && Array.isArray(rows) && rows.length > 0 &&
  rows.length === value.task?.expected_modules?.length && value.task.expected_modules.every(owner => rows.some(row => row.module===owner)) &&
  Boolean(value.summary?.impact_digest) && rows.every(row => row.status==='success' && row.receipt?.status==='success' && row.receipt?.impact && (row.receipt.impact.running ?? 0)===0)
})

const canConfirmEngineDeletion = computed(() => (
	deletionAssessmentReady.value &&
	deletionConfirmation.value === deletionEngine.value?.name &&
	!deletionSubmitting.value
))

const cleanupModuleLabel = (module) => {
	const key = `system.cleanup.modules.names.${module}`
	const label = t(key)
	return label === key ? module : label
}

const cleanupModuleStatusLabel = (status) => {
	const key = `system.engine.deletionAssessment.statuses.${status || 'pending'}`
	const label = t(key)
	return label === key ? status : label
}

const cleanupModuleStatusType = (status) => ({
	success: 'success',
	failed: 'danger',
	partial_success: 'danger',
	timeout: 'danger',
	running: 'warning',
	pending: 'info'
}[status] || 'info')

const confirmEngineDeletion = async () => {
	if (!canConfirmEngineDeletion.value) return
	deletionSubmitting.value = true
	try {
		await enginesAPI.delete(deletionEngine.value.id, {
			version: deletionEngine.value.version,
			assessment_id: deletionAssessmentID.value,
			confirmation_token: deletionConfirmation.value,
			external_artifact_policy: deletionExternalPolicy.value
		})
		ElMessage.success(t('system.engine.msg.deleteStarted'))
		deletionDialogVisible.value = false
		await loadEngines()
	} catch (error) {
		deletionAssessmentError.value = error.response?.data?.error || error.message || t('system.engine.msg.opFailed')
	} finally {
		deletionSubmitting.value = false
	}
}

const resetDeletionDialog = () => {
	deletionAssessmentGeneration += 1
	deletionEngine.value = null
	deletionAssessment.value = null
	deletionAssessmentError.value = ''
	deletionAssessmentID.value = ''
	deletionExternalPolicy.value = 'delete'
	deletionConfirmation.value = ''
	deletionAssessing.value = false
}

watch(() => [authStore.token, authStore.authContext, authStore.permissions.join('|')], () => {
 deletionDialogVisible.value = false; resetDeletionDialog()
}, { flush: 'sync' })
watch(deletionDialogVisible, visible => { if (!visible) resetDeletionDialog() }, { flush: 'sync' })
onUnmounted(resetDeletionDialog)

const availableAuthorizationTabs = computed(() => {
  if (selectedEngine.value?.doris_source_id != null) return []
  const tabs = []
  if (['create', 'read', 'revoke', 'approve'].some(action => authStore.hasPermission(`system.engine_access_grant.${action}`))) tabs.push('data-authorization')
  if (['read', 'create', 'revoke'].some(action => authStore.hasPermission(`system.engine_access_delegation.${action}`))) tabs.push('delegations')
  return tabs
})

const applicableAuthorizationTabs = (engine, tabs = availableAuthorizationTabs.value) => tabs

const settledAuthorizationTabs = ref([])
watch([authorizationReady, availableAuthorizationTabs], ([ready, tabs]) => {
  if (ready) settledAuthorizationTabs.value = [...tabs]
}, { immediate: true })
const renderedAuthorizationTabs = computed(() => {
  if (!hasDeclaredStorageCapability(selectedEngine.value)) return []
  return applicableAuthorizationTabs(selectedEngine.value, authorizationPending.value ? settledAuthorizationTabs.value : availableAuthorizationTabs.value)
})

const canViewTrinoSources = computed(() => selectedEngine.value?.engine_type === 'trino' && authStore.hasPermission('develop.task.read'))
const canViewTableStructure = computed(() => authStore.hasPermission('system.engine_catalog.read') && supportsEngineTableStructure(selectedEngine.value))
const availableDetailTabs = computed(() => {
  const tabs = ['basic']
  if (canViewTrinoSources.value) tabs.push('sources')
  if (supportsEngineInstanceOverview(selectedEngine.value)) tabs.push('overview')
  if (canViewTableStructure.value) tabs.push('structure')
  if (selectedEngine.value?.connection_info && Object.keys(selectedEngine.value.connection_info).length > 0) {
    tabs.push('connection')
  }
  if (hasSelectedCapabilitiesView.value) tabs.push('capabilities')
  if (hasDeclaredStorageCapability(selectedEngine.value)) tabs.push(...applicableAuthorizationTabs(selectedEngine.value))
  return tabs
})

const restoreDetailTab = async () => {
  if (!route.params.id || !selectedEngine.value) return
  if (!authStore.authContext || authStore.authContextLoadPromise) return
  const routeState = resolveEngineDetailRouteState(availableDetailTabs.value, route.query)
  detailTab.value = routeState.activeTab
  if (routeState.changed) {
    await navigateSystemRoute(router, {
      name: 'EngineDetail',
      params: { id: String(route.params.id) },
      query: routeState.query
    }, { history: 'replace' })
  }
}

const loadEngineDetails = async (engineID) => {
  detailsLoading.value = true
  detailsVisible.value = true
  detailError.value = ''
  detailTab.value = 'basic'
  jsonViewVisible.value = false
  selectedEngine.value = null

  try {
    const response = await enginesAPI.getById(engineID)
    selectedEngine.value = response
    await restoreDetailTab()
  } catch (error) {
    detailError.value = t('system.engine.msg.detailFailed')
    console.error(error)
  } finally {
    detailsLoading.value = false
  }
}

const restoreEngineDetails = async () => {
  const engineID = String(route.params.id || '').trim()
  if (!engineID) {
    detailsVisible.value = false
    selectedEngine.value = null
    detailError.value = ''
    return
  }
  if (String(selectedEngine.value?.id || '') !== engineID) {
    await loadEngineDetails(engineID)
    return
  }
  detailsVisible.value = true
  await restoreDetailTab()
}

const viewEngineDetails = async (row) => {
  await navigateSystemRoute(router, {
    name: 'EngineDetail',
    params: { id: String(row.id) }
  })
}

const viewEngineAuthorization = async (row) => {
  if (!hasDeclaredStorageCapability(row) || ['deleting', 'deleted'].includes(row.lifecycle_state)) return
  const tab = applicableAuthorizationTabs(row)[0]
  if (!tab) return
  await navigateSystemRoute(router, {
    name: 'EngineDetail',
    params: { id: String(row.id) },
    query: { tab }
  })
}

const selectDetailTab = async (tab) => {
  const tabName = String(tab || '')
  if (!route.params.id || !availableDetailTabs.value.includes(tabName)) return
  detailTab.value = tabName
  await navigateSystemRoute(router, {
    name: 'EngineDetail',
    params: { id: String(route.params.id) },
    query: tabName === 'basic' ? {} : { tab: tabName }
  }, { history: 'replace' })
}

const closeEngineDetails = () => {
  detailsVisible.value = false
}

const handleDetailsClosed = async () => {
  if (!route.params.id) return
  await navigateSystemRoute(router, { name: 'Engines' }, { history: 'replace' })
}

// 表格行样式
const tableRowClassName = ({ row }) => {
  return row.is_builtin ? 'builtin-engine-row' : ''
}

const resetForm = () => {
  replicaMode.value = 'none'
  resetReplica()
	isRestore.value = false
	form.value = {
    engine_type: '',
    name: '',
    description: '',
		lifecycle_state: 'active',
    connection_info: {}
  }
  editingEngine.value = null
  spatialWorkspaceCollapse.value = []
  enablingSpatialWorkspace.value = false
  storageFormRef.value?.formRef?.clearValidate()
}

const resetExtensionForm = () => {
  extensionForm.value = {
    engine_type: '',
    name: '',
    description: '',
    protocol: 'http',
    host: 'localhost',
    port: 8100
  }
  extensionCapabilitiesText.value = ''
  extensionProbeResult.value = ''
  resetExtensionRuntimeStatus()
  extensionFormRef.value?.clearValidate?.()
}

watch(extensionForm, () => {
  extensionProbeResult.value = ''
  resetExtensionRuntimeStatus()
}, { deep: true })

watch(extensionCapabilitiesText, () => {
  extensionProbeResult.value = ''
  resetExtensionRuntimeStatus()
})

let engineRefreshTimer = null
let engineRefreshStopped = false

const scheduleEngineRefresh = () => {
  if (engineRefreshStopped) return
  if (engineRefreshTimer) window.clearTimeout(engineRefreshTimer)
  engineRefreshTimer = window.setTimeout(async () => {
    await loadEngines({ silent: true })
    scheduleEngineRefresh()
  }, getEngineRefreshInterval(allEngines.value))
}

onMounted(() => {
	engineRefreshStopped = false
	Promise.all([loadEngines(), loadEngineTypeDescriptors()])
		.catch(error => {
			ElMessage.error(t('system.engine.msg.loadFailed'))
			console.error(error)
		})
		.finally(scheduleEngineRefresh)
	restoreEngineDetails()
})

watch(() => [route.params.id, route.query.tab], restoreEngineDetails)
watch([availableDetailTabs, () => Boolean(authStore.authContextLoadPromise)], restoreDetailTab)

onUnmounted(() => {
	engineRefreshStopped = true
	if (engineRefreshTimer) window.clearTimeout(engineRefreshTimer)
})
</script>

<style scoped>
.engine-description {
  white-space: pre-line;
}
.deletion-alert {
  margin-bottom: 16px;
}

.deletion-toolbar {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}

.deletion-toolbar-label {
  color: var(--addp-text-secondary);
}

.deletion-content {
  min-height: 260px;
}

.impact-summary {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  border: 1px solid var(--addp-border-color);
  margin-bottom: 16px;
}

.impact-summary-item {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  padding: 12px 8px;
  border-right: 1px solid var(--addp-border-color-light);
}

.impact-summary-item:last-child {
  border-right: 0;
}

.impact-summary-value {
  color: var(--addp-text-primary);
  font-size: 20px;
  font-weight: 600;
}

.impact-summary-label {
  color: var(--addp-text-secondary);
  font-size: 12px;
  text-align: center;
}

.deletion-confirmation {
  margin-top: 18px;
}

.deletion-confirmation-label {
  margin-bottom: 8px;
  color: var(--addp-text-primary);
}

@media (max-width: 900px) {
  .impact-summary {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .impact-summary-item {
    border-bottom: 1px solid var(--addp-border-color-light);
  }
}

.card-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-weight: 600;
}

.header-buttons {
  display: flex;
  gap: 10px;
}

/* 通用存储引擎注册双栏布局 */
.storage-layout {
  display: flex;
  gap: 12px;
  align-items: flex-start;
}

.engine-type-sidebar {
  width: 240px;
  max-height: min(60vh, 560px);
  box-sizing: border-box;
  flex-shrink: 0;
  border: 1px solid var(--addp-border-color);
  border-radius: 10px;
  background: var(--addp-bg-secondary);
  padding: 12px;
  display: flex;
  flex-direction: column;
}

.sidebar-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--addp-text-primary);
}

.sidebar-subtitle {
  margin-top: 4px;
  margin-bottom: 8px;
  font-size: 12px;
  color: var(--addp-text-secondary);
}

.engine-type-search {
  margin-bottom: 10px;
}

.engine-type-list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding-right: 2px;
}

.engine-type-list :deep(.el-collapse) {
  --el-collapse-header-height: 36px;
}

.engine-type-list :deep(.el-collapse-item__header),
.engine-type-list :deep(.el-collapse-item__wrap) {
  background: transparent;
}

.engine-type-list :deep(.el-collapse-item__content) {
  padding-bottom: 10px;
}

.engine-type-group-title {
  flex: 1;
  text-align: left;
  min-width: 0;
  line-height: 1.4;
  padding: 8px 0;
  color: var(--addp-text-primary);
  font-weight: 600;
}

.engine-type-group-count {
  margin: 0 8px;
  color: var(--addp-text-secondary);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.engine-type-group-items {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.engine-type-item {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  border: 1px solid var(--addp-border-color);
  border-radius: 6px;
  background: var(--addp-bg-primary);
  color: var(--addp-text-primary);
  text-align: left;
  padding: 8px 10px;
  cursor: pointer;
  transition: border-color 0.2s ease, background-color 0.2s ease;
}

.engine-type-item:hover,
.engine-type-item:focus-visible {
  border-color: var(--el-color-primary);
}

.engine-type-item:focus-visible {
  outline: 2px solid var(--el-color-primary);
  outline-offset: -2px;
}

.engine-type-item.is-active {
  border-color: var(--el-color-primary);
  background: var(--el-color-primary-light-9);
}

.engine-type-item:disabled {
  cursor: not-allowed;
}

.engine-type-name {
  flex: 1;
  min-width: 0;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  line-height: 1.4;
  overflow-wrap: anywhere;
}

@media (max-width: 700px) {
  .storage-layout {
    flex-direction: column;
  }

  .engine-type-sidebar,
  .storage-form-panel {
    width: 100%;
  }

  .engine-type-list {
    max-height: 240px;
  }
}

.sidebar-hint {
  margin-top: 10px;
  font-size: 12px;
  color: var(--el-color-warning);
}

.storage-form-panel {
  flex: 1;
  min-width: 0;
}

.spatial-workspace-collapse {
  margin-top: 12px;
  border: 1px solid var(--addp-border-color-light);
  border-radius: 8px;
  overflow: hidden;
}

.engine-authorization-tabs :deep(.el-tabs__content) {
  overflow: visible;
}

.spatial-workspace-title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  font-size: 13px;
  font-weight: 600;
  color: var(--addp-text-primary);
}

.spatial-workspace-alert {
  margin-bottom: 12px;
}

.spatial-workspace-body {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.spatial-workspace-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.extension-form {
  padding-right: 12px;
}

.extension-example-bar {
  margin-left: 150px;
  margin-bottom: 16px;
  width: calc(100% - 150px);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  color: var(--addp-text-secondary);
  font-size: 12px;
}

.extension-example-info,
.extension-example-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.extension-example-info {
  min-width: 0;
  flex-wrap: wrap;
}

.extension-example-actions {
  flex-shrink: 0;
}

.extension-probe-alert {
  margin-left: 150px;
  width: calc(100% - 150px);
}

.capability-detail {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.capability-toolbar {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.capability-summary {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}

.capability-card {
  border: 1px solid var(--addp-border-color);
  border-radius: 8px;
  background: var(--addp-bg-primary);
  padding: 14px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.capability-card-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 12px;
}

.capability-section-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--addp-text-primary);
}

.capability-section-desc,
.capability-item-reason,
.capability-item-value {
  margin-top: 4px;
  font-size: 12px;
  color: var(--addp-text-secondary);
  line-height: 1.5;
}

.capability-path {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 10px;
  border-radius: 6px;
  background: var(--addp-bg-secondary);
}

.capability-path-node {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-height: 28px;
  padding: 4px 8px;
  border: 1px solid var(--addp-border-color-light);
  border-radius: 6px;
  color: var(--addp-text-primary);
  background: var(--addp-bg-primary);
  font-size: 12px;
}

.capability-path-arrow {
  color: var(--addp-text-tertiary);
}

.capability-items {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 10px;
}

.capability-item {
  min-width: 0;
  padding: 10px;
  border: 1px solid var(--addp-border-color-light);
  border-radius: 6px;
  background: var(--addp-bg-secondary);
}

.capability-item-main {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 8px;
}

.capability-item-label {
  font-size: 13px;
  font-weight: 600;
  color: var(--addp-text-primary);
  line-height: 1.5;
}

.capability-item-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  margin-top: 8px;
}

.capability-json-tree {
  max-height: 60vh;
  overflow: auto;
  padding: 8px;
  border: 1px solid var(--addp-border-color);
  border-radius: 8px;
  background: var(--addp-bg-primary);
}

.capability-json-node {
  display: inline-flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
  font-size: 12px;
}

.capability-json-key {
  font-weight: 600;
  color: var(--addp-text-primary);
}

.capability-json-value {
  color: var(--addp-text-secondary);
  word-break: break-all;
}

/* 内置引擎行样式 */
:deep(.builtin-engine-row) {
  background-color: var(--addp-bg-secondary);
}

:deep(.builtin-engine-row:hover) {
  background-color: var(--addp-bg-primary) !important;
}

/* 最近检测结果图标样式 */
.connection-status-icon {
  display: inline-block;
  width: 12px;
  height: 12px;
  border-radius: 50%;
  cursor: help;
  transition: all 0.3s;
}

.connection-status-cell {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  white-space: nowrap;
}

.connection-status-label {
  color: var(--addp-text-secondary);
  font-size: 12px;
}

.connection-status-icon:hover {
  transform: scale(1.2);
}

.status-online {
  background-color: var(--el-color-success);
  box-shadow: 0 0 6px rgba(103, 194, 58, 0.6);
}

.status-offline {
  background-color: var(--el-color-danger);
  box-shadow: 0 0 6px rgba(245, 108, 108, 0.6);
}

.status-unknown {
  background-color: var(--addp-text-tertiary);
  box-shadow: 0 0 6px rgba(144, 147, 153, 0.6);
}

.status-checking {
  background-color: var(--el-color-warning);
  box-shadow: 0 0 6px rgba(230, 162, 60, 0.6);
  animation: pulse 1.5s ease-in-out infinite;
}

@keyframes pulse {
  0%, 100% {
    opacity: 1;
  }
  50% {
    opacity: 0.5;
  }
}

/* 引擎类型选择对话框样式 */
.engine-type-selection {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 20px;
  padding: 20px 0;
}

.type-card {
  cursor: pointer;
  transition: all 0.3s;
  text-align: center;
  padding: 20px;
}

.type-card:hover {
  transform: translateY(-5px);
  border-color: var(--el-color-primary);
}

.type-icon {
  font-size: 48px;
  margin-bottom: 16px;
}

.type-card h3 {
  margin: 16px 0 8px;
  font-size: 18px;
  font-weight: 600;
  color: var(--addp-text-primary);
}

.type-card p {
  margin: 0 0 16px;
  font-size: 14px;
  color: var(--addp-text-secondary);
  line-height: 1.5;
}

.type-card ul {
  list-style: none;
  padding: 0;
  margin: 0;
  font-size: 13px;
  color: var(--addp-text-tertiary);
}

.type-card ul li {
  padding: 4px 0;
}
</style>

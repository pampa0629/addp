<template>
  <!-- 在 Console 中：只显示内容，不显示导航 -->
  <div v-if="isInIframe" class="content-only">
    <router-view :key="pageKey" />
  </div>

  <!-- 独立访问时：显示完整布局 -->
  <div v-else class="layout">
    <el-header class="header">
      <div class="header-left">
        <h1>{{ t('service.layout.title') }}</h1>
      </div>
      <div class="header-right">
        <el-dropdown @command="handleCommand">
          <span class="user-dropdown">
            <el-icon><User /></el-icon>
            {{ authStore.user?.username || t('service.layout.user') }}
            <el-icon class="el-icon--right"><ArrowDown /></el-icon>
          </span>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="logout">
                <el-icon><SwitchButton /></el-icon>
                {{ t('service.layout.logout') }}
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </el-header>

    <el-container class="main-container">
      <el-aside class="sidebar" width="200px">
        <el-menu
          :default-active="activeMenu"
          router
          class="sidebar-menu"
        >
          <el-menu-item v-if="authStore.hasPermission('service.definition.read')" index="/query-services">
            <el-icon><Upload /></el-icon>
            <span>{{ t('service.nav.queryService') }}</span>
          </el-menu-item>

          <el-menu-item v-if="authStore.hasPermission('service.definition.read')" index="/maps">
            <el-icon><MapLocation /></el-icon>
            <span>{{ t('service.nav.mapService') }}</span>
          </el-menu-item>

          <el-menu-item v-if="authStore.hasPermission('service.definition.read')" index="/tile">
            <el-icon><Grid /></el-icon>
            <span>{{ t('service.nav.tileService') }}</span>
          </el-menu-item>

          <el-menu-item v-if="authStore.hasPermission('service.definition.read')" index="/graph-services">
            <el-icon><Share /></el-icon>
            <span>{{ t('service.nav.graphService') }}</span>
          </el-menu-item>

          <el-menu-item v-if="authStore.hasPermission('service.external_registration.read')" index="/services">
            <el-icon><Connection /></el-icon>
            <span>{{ t('service.nav.registeredService') }}</span>
          </el-menu-item>

          <el-menu-item v-if="authStore.hasAnyPermission(['service.definition.read', 'service.external_registration.read'])" index="/catalog">
            <el-icon><FolderOpened /></el-icon>
            <span>{{ t('service.nav.catalog') }}</span>
          </el-menu-item>
        </el-menu>
      </el-aside>

      <el-main class="content">
        <router-view :key="pageKey" />
      </el-main>
    </el-container>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useAuthStore } from '../store/auth'
import { useI18n } from 'vue-i18n'
import {
  User,
  ArrowDown,
  SwitchButton,
  Upload,
  Connection,
  Share,
  FolderOpened,
  Grid,
  MapLocation
} from '@element-plus/icons-vue'

const { t } = useI18n()

const router = useRouter()
const route = useRoute()
const authStore = useAuthStore()
const isInIframe = window.self !== window.top

// 不同列表类型和按 ID 初始化的详情各自持有页面状态，编辑表单复用原实例。
const pageKey = computed(() => ['QueryServiceDetail', 'GraphQueryServiceDetail', 'MapServices'].includes(route.name)
  ? route.path : route.name)
const activeMenu = computed(() => `/${route.path.split('/')[1]}`)

const handleCommand = (command) => {
  if (command === 'logout') {
    authStore.logout()
    router.push('/login')
  }
}
</script>

<style scoped>
.content-only {
  width: 100%;
  height: auto;
  min-height: 0;
  overflow: visible;
}

.layout {
  height: 100vh;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.header {
  background: var(--addp-bg-primary);
  border-bottom: 1px solid var(--addp-border-color);
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 20px;
  height: 60px;
}

.header-left h1 {
  margin: 0;
  font-size: 20px;
  font-weight: 600;
  color: var(--addp-text-primary);
}

.header-right {
  display: flex;
  align-items: center;
  gap: 16px;
}

.user-dropdown {
  display: flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  color: var(--addp-text-secondary);
  font-size: 14px;
}

.user-dropdown:hover {
  color: var(--el-color-primary);
}

.main-container {
  flex: 1;
  overflow: hidden;
}

.sidebar {
  background: var(--addp-bg-primary);
  border-right: 1px solid var(--addp-border-color);
  overflow-y: auto;
}

.sidebar-menu {
  border-right: none;
}

.content {
  background: var(--addp-bg-secondary);
  overflow: auto;
  padding: 0;
}

.sidebar::-webkit-scrollbar {
  width: 6px;
}

.sidebar::-webkit-scrollbar-track {
  background: var(--addp-bg-secondary);
}

.sidebar::-webkit-scrollbar-thumb {
  background: var(--addp-border-secondary);
  border-radius: 3px;
}

.sidebar::-webkit-scrollbar-thumb:hover {
  background: var(--addp-text-tertiary);
}
</style>

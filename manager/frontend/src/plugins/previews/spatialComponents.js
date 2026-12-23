import { defineAsyncComponent } from 'vue'

// 插件注册和快速预览共用异步组件，注册时不加载三维渲染器。
export const GaussianSplatPreview = defineAsyncComponent(() => import('@/components/explorer/GaussianSplatPreview.vue'))
export const Model3DPreview = defineAsyncComponent(() => import('@/components/explorer/Model3DPreview.vue'))
export const PointCloudPreview = defineAsyncComponent(() => import('@/components/explorer/PointCloudPreview.vue'))
export const ThreeDTilesPreview = defineAsyncComponent(() => import('@/components/explorer/ThreeDTilesPreview.vue'))
export const S3MPreview = defineAsyncComponent(() => import('@/components/explorer/S3MPreview.vue'))

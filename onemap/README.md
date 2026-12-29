# OneMap 一张图

OneMap 是 ADDP 面向服务消费者的独立空间数据应用入口。当前切片提供同源登录、模块入口、二维地图工作区和受控服务消费适配边界，正式入口为 `/module-ui/onemap/`。

当前二维工作区不直接调用瓦片服务。页面通过 Service Consumer Catalog 读取已授权的 Tile 服务摘要和消费描述，同时读取 Portal 的“我的申请”投影，用于补充申请中、需重新申请、已失效和已撤销记录。申请记录只用于显示状态和跳回 Portal，Service Consumer Catalog 仍是当前可消费服务的唯一依据。`src/map/serviceAdapter.js` 只接收服务消费摘要、描述和申请动作的注入实现，`src/map/layerState.js` 只维护当前会话的图层状态。适配器不拼接服务 URL、不保存凭据，也不替代 Service 的授权判定。

三维场景、服务发现和真实图层加载会在后续切片中接入。当前壳层明确展示已授权、需申请、申请处理中、已失效、已撤销和暂不可用等消费状态。只有已授权服务可以读取 Consumer Descriptor，其他状态只提供 Portal 导航，不会发起瓦片请求。

## 验证

```bash
make test-onemap-frontend
```

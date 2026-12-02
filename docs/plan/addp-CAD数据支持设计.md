# ADDP CAD 后续路线

原设计日期为 2026-09-03。本页跟踪 CAD→GIS 导入、外部资源验收与格式扩展。

## 一、当前稳定边界

现行范围为单文件二维 DWG／DXF。Meta 负责候选识别和文件头复核，Manager 经受控源文件流提供浏览器预览，Transfer 仅做 encoded raw copy。扫描和基础预览独立于工作流 Runtime 与 SuperMap。具体规则见[CAD 格式规范](../spec/builtin-formats/CAD.md#dwg--dxf)及[预览与源文件权限](../../manager/docs/数据预览语义协议.md#cad-源文件预览与读取权限)。

- 格式身份与元数据见[类型和格式体系图](../concepts/addp数据类型和格式体系图.md) · [内置格式规范](../spec/addp内置数据类型与文件格式规范.md) · [attributes 规范](../spec/addp元数据attributes规范.md)。
- 相邻职责见[快显规范](../../manager/docs/快显实现规范.md) · [SuperMap Runtime 说明](../../engines/supermap-workflow/README.md)。

## 二、CAD→GIS 导入

`cad.import` 尚未实现，Provider 待选。按[任务体系规范](../spec/addp任务体系规范.md)先确认以下事项。

| 待决项 | 要明确的范围 |
| --- | --- |
| Owner 与生命周期 | 确认由 Develop、Transfer 还是独立数据准备能力持有定义、执行、重试与结果。扫描和预览沿各自入口，导入独立管理。 |
| 输入与选择 | Public／Adapter／Runtime Operator Spec 明确源 CAD item、目标父资源与名称，以及 entity／layer／layout／block 选择。ADDP locator 由上层解析。 |
| GIS 映射 | 定义点、线、面、文本、标注与块引用映射，处理本地坐标、单位和可选 CRS。缺少可靠 CRS 时不得填写推测的 EPSG。字段规则覆盖重名、空值、颜色、线型、图层与块属性。 |
| 失败与成果 | 明确不支持或三维实体、异常几何何时整项失败或跳过，并定义报告。成功输出新 `data_type=table + capabilities.spatial` item，按目标 locator 触发 Meta 扫描，源 CAD item 保持原样。 |

## 三、外部引用、字体与资源预算

Xref 与 SHX／TTF 准入沿[格式约束](../spec/builtin-formats/CAD.md#格式约束)。放宽预览输入范围前，补齐跨存储验收。

- 验证同目录／同 prefix 相对引用和平台受控只读字体目录。核对缺失字体、缺失／循环 Xref、路径越界及跨租户引用时的拒绝与提示。
- 对象存储输入只物化到任务私有临时目录。核对整个 Xref 集合的路径和容量约束，验证异常退出后的清理。
- 实测超大图纸的文件大小、解析时限、layout／layer／Xref 数量和浏览器 Worker 内存上限。

## 四、扩展格式与交互

有明确业务需求及真实样例后，分别设计 DGN、三维 CAD／B-Rep／装配体／参数化模型、entity 拾取、查询、筛选与属性交互，以及编辑、标注修改和原格式回写。

## 五、收口条件

待 `cad.import` 的 Owner、算子契约与产物登记进入正式规范，外部资源及预算验收完成并回写正式规范与 Engine／Manager 文档，所选扩展转入独立专题后删除本文。缺少明确价值的候选移出待办。

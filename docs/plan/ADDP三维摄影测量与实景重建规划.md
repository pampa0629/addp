# ADDP 三维摄影测量与实景重建规划

## 1. 规划目的

本规划用于建设从无人机多视角照片生成可复核三维成果的独立能力体系。典型场景是围绕塔体、建筑物或设施采集多角度照片，恢复相机姿态和三维几何，并生成点云、网格、纹理模型以及可选的 Gaussian Splatting 展示成果。

本体系与[栅格算子体系后续专题](栅格算子体系后续专题.md)并列。它不把空中三角测量、稠密多视图重建、网格重建或高斯训练登记为栅格算子，也不把三维模型成果误称为 COG 或 DEM。

## 2. 与栅格计算引擎的边界

### 2.1 三维重建体系负责

- 照片项目登记、照片质量检查和拍摄覆盖检查
- 相机内参、外方位和稀疏三维结构恢复
- 稠密深度、稠密点云和法向计算
- 三角网格、纹理和模型导出
- 尺度恢复、地理配准和控制点检查
- Gaussian Splatting 训练、导出和三维浏览配置
- 三维重建质量报告、参数冻结、失败清理和成果血缘

### 2.2 栅格体系继续负责

- 已有 COG、DEM、DSM、正射影像的栅格计算
- 从三维重建成果派生出的 DSM、DTM、正射影像的后续栅格处理
- 栅格统计、地形分析、水文分析、裁剪、重投影和格式转换

### 2.3 两个体系的交汇处

两个体系通过平台工作流、统一执行状态、输入读取授权、成果保存授权、血缘和结果引用衔接。三维引擎的内部中间文件和 GPU 训练过程不进入栅格算子目录。只有明确声明为栅格成果的 DSM、DTM 或正射影像，才进入现有栅格算子链。

```mermaid
flowchart LR
    P[无人机照片与EXIF] --> Q[照片质检]
    Q --> S[SfM空三]
    S --> M[MVS稠密重建]
    M --> G[网格与纹理]
    S --> R[尺度与地理配准]
    M --> R
    R --> O[正射影像 / DSM / DTM]
    G --> V[三维模型浏览]
    S --> SP[Gaussian Splatting]
    SP --> V
    O --> T[现有栅格算子体系]
    S -.平台工作流、授权、血缘.-> T
    G -.统一成果契约.-> T
```

## 3. 端到端处理链

### 3.1 照片项目和质量检查

输入包括照片文件、EXIF、可选 GPS、相机信息、可选 GCP 和检查点。质检至少检查以下内容：

- 文件可读性、重复文件和损坏文件
- 分辨率、焦距、传感器信息和曝光异常
- 模糊、过曝、欠曝和明显遮挡
- 照片间重叠和拍摄序列是否存在断裂
- GPS 是否存在、精度如何、是否只作为初始约束
- 塔体顶部、底部和侧面是否有足够覆盖
- 低纹理、反光、重复纹理和天空背景的风险

质检报告只描述输入质量，不代替空三成功结论。

### 3.2 空中三角测量和 SfM

SfM 从照片特征、匹配关系和相机模型恢复相机姿态与稀疏三维点。可接入 COLMAP 等成熟实现。COLMAP 官方流程支持特征提取、图像匹配、增量式建图、束调整和相机参数输出。[COLMAP 官方文档](https://colmap.github.io/) · [COLMAP 教程](https://colmap.github.io/tutorial.html)

应保留：

- 每张照片的注册状态
- 相机内参和畸变模型
- 相机外方位
- 稀疏点云
- 重投影误差
- 连通组件和未注册照片
- SfM 软件、版本和参数

### 3.3 稠密多视图重建

MVS 根据已恢复的相机姿态估计深度和法向，再融合为稠密点云。可接入 OpenMVS 等成熟实现。OpenMVS 覆盖稠密点云、网格、纹理和模型导出阶段。[OpenMVS 模块说明](https://github.com/cdcseacave/openMVS/blob/develop/docs/wiki/Modules.md)

应保留深度图、点云、法向、置信度和融合参数的版本关系。低纹理、反光和遮挡区域必须保留质量标记，不能用自动补洞结果掩盖原始不可判定区域。

### 3.4 网格和纹理

稠密点云可生成三角网格、UV 和纹理图集，输出 OBJ、GLB 或其他正式支持的模型格式。纹理成果必须记录原始照片引用、视图选择和纹理版本。现有模型成果展示能力可以复用，但不能据此宣称已经具备照片重建能力。

### 3.5 尺度和地理配准

仅有普通照片和低精度 GPS 时，结果可能只有相对坐标和相对尺度。测量级成果需要明确使用以下一种或多种依据：

- 地面控制点 GCP
- 独立检查点
- 已知距离或已知尺寸
- RTK 或其他高精度定位
- 目标 CRS 和垂直基准

尺度恢复、坐标变换和质量检查应形成独立阶段。拟合点与检查点必须分开，报告水平误差、高程误差、残差和适用范围。

### 3.6 正射影像、DSM 和 DTM

这些是三维重建体系向栅格体系输出的正式交汇成果。输出时需要明确：

- 像元大小和生成方法
- CRS、仿射变换和垂直单位
- NoData、mask 和透明度
- DSM 与 DTM 的语义区别
- 正射影像的颜色合成和接缝规则
- 生成参数和上游点云、网格血缘

输出为 COG、GeoPackage 或点云文件时，分别遵循对应成果契约，不把格式名称混为同一保存链。

### 3.7 Gaussian Splatting

Gaussian Splatting 适合实时浏览和沉浸式展示。通常以 SfM 相机姿态和稀疏点初始化，再优化三维高斯的位置、尺度、方向、颜色和透明度。官方 3D Gaussian Splatting 实现采用稀疏点初始化、各向异性高斯优化和密度控制。[官方实现](https://github.com/graphdeco-inria/gaussian-splatting)

Nerfstudio 也提供基于 COLMAP 结果的 Splat 训练和导出流程。[Nerfstudio Splat 文档](https://github.com/nerfstudio-project/nerfstudio/blob/main/docs/nerfology/methods/splat.md)

首期应把 Gaussian Splatting 定位为可视化成果，不把它当作测量级 DSM、DTM 或替代网格。必须记录训练数据、相机姿态来源、坐标系、尺度、训练参数、软件版本和导出格式。

## 4. 建议的独立引擎能力

建议以独立的三维重建引擎族登记，不复用 GeoPython 栅格计算引擎的算子目录。首期实现继续复用统一的 `addp.workflow/v1`、Develop Workflow、Execution Authorization、Meta 扫描和 Manager 预览能力。

| 能力标识 | 规划阶段 | 主要成果 |
| --- | --- | --- |
| `photogrammetry_quality` | 照片质检和项目准备 | 项目清单、质量报告 |
| `photogrammetry_sfm` | 空三和稀疏重建 | 相机姿态、稀疏点云 |
| `photogrammetry_mvs` | 稠密深度和点云 | 深度图、稠密点云、法向 |
| `photogrammetry_mesh` | 网格和纹理 | OBJ、GLB、纹理图集 |
| `photogrammetry_georef` | 尺度和地理配准 | CRS、变换参数、GCP/检查点报告 |
| `photogrammetry_ortho` | 第二阶段 | COG、点云或栅格成果 |
| `photogrammetry_splat` | 网格闭环稳定后的独立阶段 | Splat 文件、预览配置 |

首期不实现自研 SfM、MVS 或高斯训练算法，也不在首期接入 `photogrammetry_ortho` 或 `photogrammetry_splat`。优先建设引擎适配器、参数冻结、工作流状态、资源限制、授权、成果保存、质量报告和血缘。

## 5. 首期试点建议

首期选择一个塔体照片项目，目标是形成可复核的网格模型闭环，不同时承诺大范围测绘和高斯模型生产。

### 输入

- 一组同一塔体的多角度照片
- 原始照片及 EXIF
- 已知尺度信息
- 若要求地理坐标，则提供 GCP 或明确控制点
- 目标 CRS 和高程单位

### 处理

1. 照片质量检查
2. SfM 空三和相机姿态恢复
3. 稀疏点云
4. 稠密点云
5. 网格和纹理
6. 可选 GLB 或 OBJ 导出
7. 质量报告
8. 完整输入、参数、软件版本和成果血缘

### 首期成果

- GLB 纹理网格，作为首期正式主成果
- JSON 质量报告，作为独立正式 DataItem
- 参数和软件版本清单，写入质量报告
- 照片、控制点、标定资源到 GLB 和报告的血缘关系

`capture_manifest.json`、相机内外方位、稀疏点云、稠密点云和临时网格属于执行私有成果。用户显式保存点云时，优先通过 PointCloud Workflow 发布 COPC 或 LAZ，不由摄影测量 Runtime 复制点云发布逻辑。

### 首期暂缓

- 大范围无人机测绘
- 多架次联合平差
- 自动地面点分类
- 大规模分块重建
- 三维瓦片服务
- 在线多人编辑
- 自动修补严重遮挡和纹理缺失
- Gaussian Splatting 作为首期测量成果

## 6. 验收边界

首期验收至少应检查：

- 原始照片数量、字节和摘要不变
- 每张照片注册状态明确
- 相机内外方位完整
- 稀疏点云和稠密点云可读取
- 网格拓扑和纹理引用完整
- GCP 与独立检查点误差可复核
- 尺度、CRS 和高程单位明确
- 失败时不发布不完整的最终模型
- 中间成果和失败原因可作为诊断证据保留
- 参数、软件版本和输入可重现
- 成果可追溯到原始照片和具体执行

塔体试点还应报告过曝比例、可注册照片比例、连通组件数量、顶部与底部覆盖情况、遮挡区和纹理缺口。低纹理对象不能以空三通过替代表面质量判断。

## 7. 分阶段路线

### 阶段一：项目和空三

冻结照片项目契约、输入授权、质量报告、SfM 参数和稀疏成果。先证明照片可以被完整发现、读取和追溯。

### 阶段二：稠密点云和网格

接入 MVS、点云融合、网格和纹理，明确 GPU/CPU 资源、临时磁盘和失败清理，形成可复核网格成果。

### 阶段三：尺度和地理配准

接入 GCP、检查点、尺度恢复和 CRS 输出，独立报告平面和高程误差。

### 阶段四：GIS 成果衔接

输出正射影像、DSM、DTM 和点云，复用现有成果契约进入栅格处理链。三维引擎只负责生成和声明成果，栅格算子继续负责后续分析。

### 阶段五：Gaussian Splatting

在网格闭环稳定后接入高斯训练和导出，首期以浏览和展示为目标，单独验证训练资源、模型大小、渲染质量和坐标一致性。

## 8. 需要后续确认的事项

后续正式立项前只需确认以下业务范围：

1. 首期对象是单塔体还是包含周边场景。
2. 首期目标是相对三维模型还是带 CRS 的测量成果。
3. 是否有 GCP、RTK、已知距离或其他尺度依据。
4. 首期是否同时交付 Gaussian Splatting，还是先交付网格和纹理。
5. 目标浏览格式是 GLB、OBJ，还是需要兼容其他三维格式。

本规划先作为独立设计入口，不改变现有栅格算子契约、GeoPython Runtime、权限模型或 Hosted 验收范围。正式实现前，按上述业务选择再拆分模块、引擎适配和验收任务。

## 9. 参考资料

- [COLMAP](https://colmap.github.io/)
- [COLMAP Tutorial](https://colmap.github.io/tutorial.html)
- [OpenMVS Modules](https://github.com/cdcseacave/openMVS/blob/develop/docs/wiki/Modules.md)
- [OpenDroneMap Outputs](https://docs.opendronemap.org/outputs/)
- [3D Gaussian Splatting 官方实现](https://github.com/graphdeco-inria/gaussian-splatting)
- [Nerfstudio Splat 文档](https://github.com/nerfstudio-project/nerfstudio/blob/main/docs/nerfology/methods/splat.md)

## 10. 首期冻结补充

### 10.1 用户入口和固定阶段

首期从 Develop Workflow 提供受控模板 `photogrammetry_reconstruct`。用户不直接编辑底层工具节点，Runtime 内部固定执行以下阶段：

```text
photo_preflight
  -> camera_solve
  -> dense_reconstruction
  -> mesh_reconstruct
  -> texture_bake
  -> validate_mesh
  -> publish_glb
```

首期公开参数只包含 `source_locator`、`coordinate_policy`、可选控制点和相机标定资源、`quality_profile`、`mesh_profile`、`target_parent_locator`、`target_name` 和 `write_mode`。`write_mode` 只允许 `create`。Runtime 接收 Develop 根据 Meta 事实派生的执行期 access plan 和冻结 manifest，不解析公开 locator，不接受凭据、物理路径、Runtime 地址或临时目录。

### 10.2 坐标和报告

默认坐标策略为 `prefer_source`，报告区分 `georeferenced`、`local_scaled` 和 `local_unscaled`。没有外部坐标或尺度约束时允许发布局部模型，但不得虚构 EPSG 或测量级精度。

报告采用 `addp.photogrammetry-report/v1`，至少记录输入照片数量、注册率、未注册原因、相机模型、重投影误差、点云和网格统计、纹理覆盖率、空洞、非流形边、坐标来源、CRS、单位、垂直基准、Runtime 版本、工具版本、镜像 digest、参数摘要、警告和失败阶段。

### 10.3 公开样例和首期验证顺序

首期样例按以下顺序使用：

1. [ETH3D door](https://www.eth3d.net/data/door_dslr_jpg.7z) 只做协议、manifest 和预检烟囱。该归档有 7 张照片，约 60 MB。
2. [ETH3D statue](https://www.eth3d.net/data/statue_dslr_jpg.7z) 作为首个完整小规模重建样例。该归档有 11 张照片，约 94 MB。
3. [COLMAP South Building](https://github.com/colmap/colmap/releases/download/3.11.1/south-building.zip) 用于建筑立面、屋顶、纹理和 GLB 预览。
4. [ETH3D courtyard](https://www.eth3d.net/datasets) 用于扫描参考、网格误差、空洞和纹理覆盖率验证。

ETH3D 页面标明数据采用 CC BY-NC-SA 4.0。COLMAP 下载包和页面条款在完成单独复核前只用于内部技术验证。公开样例不提交仓库。

### 10.4 质量门禁和失败处理

首期正式成果只包含 GLB 和质量报告。点云、深度图、临时网格和纹理缓存默认保留在执行私有目录。`smoke` 允许较多警告，`standard` 用于普通建筑技术验证，`engineering` 需要控制点、尺度或外部坐标，并以业务误差门槛作为最终验收依据。

首期错误码候选包括 `PHOTOGRAMMETRY_INVALID_MANIFEST`、`PHOTO_DECODE_FAILED`、`PHOTO_REGISTRATION_INSUFFICIENT`、`CONTROL_POINT_INVALID`、`COORDINATE_SOURCE_INVALID`、`DENSE_RECONSTRUCTION_FAILED`、`MESH_VALIDATION_FAILED`、`TEXTURE_COVERAGE_LOW`、`TARGET_ALREADY_EXISTS`、`PHOTOGRAMMETRY_PUBLISH_FAILED` 和 `RUNTIME_CAPACITY_EXCEEDED`。发布结果未知时先核验目标和 Meta 事实，不盲目重试。

### 10.5 当前验证证据和缺口

已核验 ETH3D door 和 statue 的公开归档、文件数量、图像分辨率、相机型号和 `THIN_PRISM_FISHEYE` 标定参考。两个样例都没有可用 GPS，因此适合验证 `prefer_source` 回退到 `local_unscaled` 的行为。

本机 Apple M5 Max 已完成 ETH3D statue 的低分辨率 smoke。COLMAP 4.2.1 完成 11/11 张照片注册，生成 1,960 个稀疏点，平均重投影误差为 0.548840 像素。OpenMVS 2.4.0 的本机 ARM64 构建使用 Apple Metal 完成稠密深度和融合，生成 155,329 个稠密点，随后生成 99,674 个顶点和 199,210 个三角面的网格，并导出 GLB。GLB 结构核验显示版本为 2，包含 1 个 mesh、1 个 material、1 个 texture 和 1 个 image，声明长度与文件长度一致。

该 smoke 使用 1600×1066 的照片副本，坐标状态为 `local_unscaled`，没有控制点、GPS 或已知尺度。OpenMVS 只用于本机研究验证，不能作为 ADDP 生产依赖或许可结论。完整稠密 Runtime 仍需在 Linux GPU 环境中固定 AliceVision 版本、CUDA 兼容范围、资源预算和质量阈值。真实塔体数据到达后，直接复用同一验收矩阵，不重新讨论总体架构。

### 10.6 真实塔体数据本机验证

用户提供的大觉寺白塔倾斜摄影数据已完成本机完整 smoke。原始数据包含 200 张 DJI FC2103 照片，原片统一为 4056×3040，总字节数为 1,216,460,649。每张照片均有 EXIF 和 GPS，纬度范围为 40.05–40.05027777777777，经度范围为 116.06138888888889–116.06166666666667，高度范围为 4.0–12.9 米。原片没有改写，逐张 SHA-256 已写入执行期 source manifest。

本机使用 1600×1199 工作副本完成 COLMAP 4.2.1 CPU-only SfM。200/200 张照片注册，生成 108,759 个稀疏点和 607,738 个观测，平均轨迹长度为 5.587933，平均重投影误差为 1.035925 像素。OpenMVS 2.4.0 ARM64 使用 Apple Metal 完成稠密重建，生成 2,608,603 个稠密点。完整网格包含 1,109,609 个顶点和 2,218,971 个三角面。

为得到可快速复核的纹理成果，最终 smoke 使用 0.25 抽稀比例和 2048 纹理图集上限，导出 17,853,296 字节的 GLB。GLB 版本为 2，包含 1 个 mesh、3 个 primitive、3 个材质、3 个纹理和 3 个图像，最终网格为 554,639 个三角面，声明长度与实际文件长度一致。GLB SHA-256 为 `3584047b45033e1b2cce783109a801dd4402b4b94bea6ce46816ac340f25905b`。

虽然照片带有 GPS，当前模型仍标记为 `local_unscaled`。SfM 没有使用控制点、RTK 或已知距离完成地理配准，照片 GPS 的水平值存在粗粒度重复。基于相机中心拟合的相似变换残差约为 11 米，不能据此宣称 `georeferenced` 或测量级精度。后续提供 GCP、RTK 或已知距离后，应单独执行尺度和 CRS 配准，并把独立检查点误差写入质量报告。

完整 1.1M 顶点网格的纹理路径在视图分配后形成 363,077 个 patch，运行约 11 分钟仍未写出图集，已停止并保留日志。该结果不影响稠密点云和完整网格的有效性。当前轻量 GLB 只用于本机 smoke 和协议验证，生产 Runtime 仍应在 Linux GPU 上固定 AliceVision 版本、CUDA 兼容范围、资源预算、纹理策略和质量阈值。证据文件位于 `/tmp/addp-colmap-runs/baida_temple_20261228_110956_81489/evidence.json`。

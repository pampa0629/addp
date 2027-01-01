# 用 Python 写一个 ADDP 格式插件

一个仪器把深度记录在 `.field` 文件里。我们要让 ADDP 识别它、读出字段和单位，再按页查看数值。整个示例只需 Python，无需 ADDP 源码、GeoPython 或专用镜像。

## 先看看读出来的结果

[样本 sample.field](sample.field) 首行是文件头，其后每行一个深度值，单位为米。`NA` 表示缺测，`0` 表示实际测量值。

```text
FIELD/1
0
0.25
NA
0.75
1
```

在解压后的目录中执行以下命令。建议使用 Python 3.11 或更新版本。

```bash
python3 -m venv .venv
source .venv/bin/activate
python -m pip install -r requirements.txt
python check.py
```

Windows PowerShell 可用 `py -3 -m venv .venv` 创建环境，再用 `.\.venv\Scripts\Activate.ps1` 激活。安装依赖后，自检可离线运行，不上传样本。

[check.py](check.py) 模拟 ADDP 的调用顺序，每页读取两行。最后一页只剩一行，缺测值显示为 Python 的 `None`。

```text
发现  field.sample v2 → field_sample
识别  正确样本命中，错误文件头被排除
结构  DEPTH · double · m · 5 行
第 1 页  [0.0, 0.25]
第 2 页  [None, 0.75]
第 3 页  [1.0]
PASS  发现、识别、元数据、Arrow 分页和异常输入检查通过
```

想看 Runtime 实际返回的清单，可执行 `python reader.py`，用浏览器打开终端打印的本机地址。按 Ctrl+C 退出。此地址仅供本地演示。

## 读懂核心代码

打开 [reader.py](reader.py)，先看开头三个部分。

| ADDP 发起的请求 | 示例做了什么 | 换成自己的格式时改哪里 |
| --- | --- | --- |
| `GET /api/formats` | 声明插件 `field.sample`、发布版本 `2`、格式 `field_sample` 和候选扩展名 `.field` | 修改声明常量 |
| `probe` | 对最多 8192 字节的前缀检查完整首行 `FIELD/1` | 在 `matches()` 中定义内容特征 |
| `inspect` | 返回字段 `DEPTH`、类型 `double`、单位和精确行数 | 修改 `COLUMN`、`UNIT` 和解析规则 |
| `read` | 按从零开始的 `offset` 和可选 `limit` 返回 Arrow 数据流 | 在 `decode()` 中处理数值和缺测值 |

例如第二页用 `offset=2&limit=2`，跳过前两条记录，得到缺测值和 0.75。识别只看前缀，实际读取还会重新校验文件头和数值。文件头里的 `1` 表示文件格式版本，发布版本 `2` 标识这份读取器代码。

## 动手改成温度插件

复制一份示例目录，在副本里完成以下步骤。

1. 把 `sample.field` 改名为 `sample.temp`，将首行改成 `TEMP/1`，五个示例数值保持不变。
2. 把 `reader.py` 顶部的声明改成下面这组值。两种文件都按行记录数字，所以解析函数可以共用。
3. 在 `check.py` 中将样本名改为 `sample.temp`，将 `column, unit` 改为 `"TEMP", "°C"`。重新运行 `python check.py`，应看到 `sensor.temperature v1 → temperature_sample` 和 `TEMP · double · °C · 5 行`。

```python
PLUGIN_ID = "sensor.temperature"
VERSION = "1"
FORMAT_ID = "temperature_sample"
EXTENSION = ".temp"
HEADER = b"TEMP/1"
COLUMN = "TEMP"
UNIT = "°C"
```

如果真实仪器用 `-9999` 表示缺测，要同时修改 `decode()`、样本和预期结果。新格式应使用独立 ID。已发布的读取器如变更代码或声明，需递增发布版本并重新核准。

## 接入 ADDP

仅体验示例可停在本地自检。实际登记需要可控的公网 HTTPS 地址、可信证书和平台管理权限。

1. **部署方**在部署环境安装依赖，把 WSGI 应用 `reader:app` 放在 HTTPS 反向代理后，仅允许 ADDP 的出口访问。若部署制品就是单个 `reader.py` 文件，可在该文件所在目录执行以下命令。若部署的是镜像或其他制品，应从发布系统获取对应制品摘要。

   ```bash
   export FORMAT_ARTIFACT_DIGEST="$(python -c 'import hashlib, pathlib; print("sha256:" + hashlib.sha256(pathlib.Path("reader.py").read_bytes()).hexdigest())')"
   python -m waitress --listen=127.0.0.1:9080 reader:app
   ```

2. **平台管理员**在 System 的「格式插件」选择「登记 Runtime」，填写 HTTPS 地址，例如 `https://formats.example.org`。地址不带 `/api/formats`。发现插件后，从部署方独立取得并核对摘要，选择「核准发布」。
3. **租户管理员**在「用户插件」中找到该发布并启用。启用插件不会授予文件读取权限。
4. **有权限的用户**将样本放入受支持的存储位置，让 Meta 深度扫描，再通过 Manager 预览。核对行数、缺测值和单位。暂停插件后新预览应被拒绝，恢复后可再次读取。

本示例限 1 MiB 以内的单文件、单表、单列，只读。每次读取都会解析完整文件，再截取窗口。多列格式需一起调整字段清单、Arrow 列及自检。接入前请确认数据允许由目标 Runtime 处理，先用非敏感样本验证。

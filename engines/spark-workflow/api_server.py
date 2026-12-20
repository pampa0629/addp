"""
Spark 工作流引擎 Flask API Server
提供 REST API 接口供 Develop 和 Orchestrator 调用
"""

from addp_common.workflow_runtime.health import health_dependency, runtime_health

from flask import Flask, request, jsonify
from flask_cors import CORS
import json
import asyncio
import httpx
from addp_common.auth import resolve_authorization_context
from spark_connector import master_endpoint_url
from storage_adapters import STORAGE_ACCESS
import logging
import uuid
from datetime import datetime, timezone
from decimal import Decimal
import os
import time

# Native start.sh has already selected this process's environment.
if os.getenv("ADDP_DEV_ENV_READY") != "1":
    from dotenv import load_dotenv, find_dotenv
    load_dotenv(find_dotenv())

from workflow_process import SQL_RELATION_NOT_FOUND, execute_workflow
from workflow_result import serialize_json_value, serialize_workflow_value
from addp_common.workflow_runtime import (
    ExecutionRegistry, ExecutionSnapshot, WorkflowValidationError, validate_execution_authorization,
)
from operators import list_operators
from operators import OPERATORS as OPERATOR_REGISTRY
from pyspark import __version__ as SPARK_VERSION
from importlib.metadata import version as package_version

try:
    SEDONA_VERSION = package_version('apache-sedona')
except Exception:
    SEDONA_VERSION = ""


# 配置日志
logging.basicConfig(
    level=logging.INFO,
    format='%(asctime)s - %(name)s - %(levelname)s - %(message)s'
)
logger = logging.getLogger(__name__)

app = Flask(__name__)
CORS(app)  # 启用跨域

# One synchronous query route in this same runtime; no independent query service.
from query_http import register_query_routes
register_query_routes(app)

# 启动时间（用于计算 uptime）
start_time = datetime.now()

# Runtime 快照只属于当前 HTTP worker，业务历史由平台持有。
executions = ExecutionRegistry()

_DRIVER_MESSAGES = {
    'failed': {'zh-cn': 'Spark 工作流执行失败。', 'en': 'Spark workflow execution failed.'},
    'timeout': {'zh-cn': 'Spark 工作流执行超时。', 'en': 'Spark workflow execution timed out.'},
}


def localize_driver_failure(result):
    reason = result.pop('driver_failure', None)
    if reason in _DRIVER_MESSAGES:
        language = request.accept_languages.best_match(['zh-cn', 'en']) or 'zh-cn'
        result['error'] = _DRIVER_MESSAGES[reason][language]
    return result


# ========================================
# 标准错误码（符合 ADDP 工作流计算引擎接口规范）
# ========================================

class ErrorCode:
    """标准错误码"""
    OPERATOR_NOT_FOUND = "OPERATOR_NOT_FOUND"      # 算子不存在
    INVALID_PARAMS = "INVALID_PARAMS"              # 参数错误
    EXECUTION_FAILED = "EXECUTION_FAILED"          # 执行失败
    WORKFLOW_INVALID = "WORKFLOW_INVALID"          # 工作流定义无效
    DIRECT_NOT_SUPPORTED = "DIRECT_NOT_SUPPORTED"  # 算子不支持 direct 调用
    EXECUTION_NOT_FOUND = "EXECUTION_NOT_FOUND"    # 执行记录不存在
    INTERNAL_ERROR = "INTERNAL_ERROR"              # 内部错误


def error_response(error_code: str, message: str, details: str = None):
    """构造标准错误响应"""
    response = {
        "status": "failed",
        "error": message,
        "error_code": error_code
    }
    if details:
        response["details"] = details
    return response



class SparkDispatchError(Exception):
    def __init__(self, status, code):
        self.status = status
        self.code = code


def authenticated_master(runtime):
    header = request.headers.get('Authorization', '').split()
    if len(header) != 2 or header[0] != 'Bearer':
        raise SparkDispatchError(401, 'UNAUTHENTICATED')
    try:
        identity = asyncio.run(resolve_authorization_context(os.getenv('SYSTEM_URL', 'http://localhost:8180'), header[1]))
    except httpx.HTTPStatusError as exc:
        if exc.response.status_code == 401:
            raise SparkDispatchError(401, 'UNAUTHENTICATED') from None
        raise SparkDispatchError(503, 'AUTH_UNAVAILABLE') from None
    except (httpx.HTTPError, ValueError):
        raise SparkDispatchError(503, 'AUTH_UNAVAILABLE') from None
    now = datetime.now(timezone.utc)
    if identity.expires_at <= now:
        raise SparkDispatchError(401, 'UNAUTHENTICATED')
    if (identity.token_type != 'service_access_token' or identity.principal_type != 'service_principal'
            or identity.client_id != 'addp-develop' or identity.context_type != 'tenant'
            or 'addp.api' not in identity.audiences):
        raise SparkDispatchError(403, 'DISPATCH_FORBIDDEN')
    if not isinstance(runtime, dict) or type(runtime.get('tenant_id')) is not int or runtime['tenant_id'] != identity.tenant_id:
        raise SparkDispatchError(403, 'DISPATCH_FORBIDDEN')
    cluster = runtime.get('spark_cluster')
    if not isinstance(cluster, dict) or set(cluster) != {'execution_id', 'expires_at', 'host', 'port'}:
        raise SparkDispatchError(400, 'INVALID_DISPATCH')
    try:
        execution = uuid.UUID(cluster['execution_id'])
        deadline = datetime.fromisoformat(cluster['expires_at'])
        if not execution.int or str(execution) != cluster['execution_id'] or deadline.tzinfo is None:
            raise ValueError()
        master_endpoint_url(cluster['host'], cluster['port'])
    except (ValueError, TypeError, AttributeError):
        raise SparkDispatchError(400, 'INVALID_DISPATCH') from None
    if deadline <= now:
        raise SparkDispatchError(403, 'DISPATCH_EXPIRED')
    return {'host': cluster['host'], 'port': cluster['port']}


# ========================================
# 健康检查
# ========================================

@app.route('/health', methods=['GET'])
def health_check():
    def probe():
        import shutil
        java = os.path.join(os.environ["JAVA_HOME"], "bin", "java") if os.getenv("JAVA_HOME") else shutil.which("java")
        java_available = bool(java and os.path.isfile(java) and os.access(java, os.X_OK))
        return {
            "operators_count": len(OPERATOR_REGISTRY),
            "dependencies": {
                "pyspark": health_dependency(True, version=SPARK_VERSION),
                "sedona": health_dependency(bool(SEDONA_VERSION), version=SEDONA_VERSION),
                "java": health_dependency(java_available, details="" if java_available else "Java executable is unavailable"),
            },
        }

    body, code = runtime_health(
        "spark-workflow-engine", "1.0.0", int((datetime.now() - start_time).total_seconds()), probe,
    )
    return jsonify(body), code

@app.route('/api/operators', methods=['GET'])
def get_operators():
    """
    获取所有空间算子列表 (Common 模块标准接口)
    供 Develop Backend OperatorDiscoveryService 使用

    Query Parameters:
        category (optional): 按分类过滤

    Response:
        {
            "status": "success",
            "operators": [...],
            "count": 35
        }
    """
    try:
        category = request.args.get('category')

        # 导入算子元数据定义
        from operator_metadata import get_operator_metadata

        operators = get_operator_metadata()

        # 按分类过滤
        if category:
            operators = [op for op in operators if op.get('category') == category]

        return jsonify({
            "status": "success",
            "operators": operators,
            "count": len(operators)
        }), 200

    except Exception as e:
        logger.error(f"Failed to list operators: {e}", exc_info=True)
        return jsonify(error_response(
            ErrorCode.INTERNAL_ERROR,
            f"获取算子列表失败: {str(e)}"
        )), 500


# ========================================
# 即时执行 (供 Develop 使用)
# ========================================

@app.route('/api/workflow', methods=['POST'])
def execute_workflow_endpoint():
    """
    即时执行工作流
    供 Develop 模块即时执行使用

    Request Body:
        {
            "engine_id": 34,           # Spark引擎ID
            "workflow_def": {
                "tasks": [...]
            },
            "input_data": {...}  # 可选
        }

    Response:
        {
            "status": "success",
            "execution_id": "...",
            "message": "...",
            "task_order": [...]
        }
    """
    start = time.time()
    execution_id = None
    try:
        data = request.get_json(silent=True) or {}
        engine_id = data.get('engine_id')
        workflow_def = data.get('workflow_def')
        input_data = data.get('input_data', {})

        if type(engine_id) is not int or engine_id <= 0:
            response = error_response(
                ErrorCode.INVALID_PARAMS,
                "请求体缺少 'engine_id' 字段"
            )
            response["execution_time_ms"] = (time.time() - start) * 1000
            return jsonify(response), 400

        if not workflow_def:
            response = error_response(
                ErrorCode.INVALID_PARAMS,
                "请求体缺少 'workflow_def' 字段"
            )
            response["execution_time_ms"] = (time.time() - start) * 1000
            return jsonify(response), 400

        from operator_metadata import get_operator_metadata
        operators = {
            op["id"]: op["effects"]
            for op in get_operator_metadata()
            if "workflow" in op.get("execution_modes", [])
        }
        validate_execution_authorization(
            workflow_def,
            operator_effects=operators,
            runtime=data.get("runtime"),
        )
        master = authenticated_master(data.get("runtime"))
        tenant_id = data["runtime"]["tenant_id"]

        # 执行工作流
        execution_id = str(uuid.uuid4())
        logger.info(f"Executing workflow {execution_id} on Spark engine {engine_id}")

        started_at = datetime.now().isoformat()
        executions.record(ExecutionSnapshot(execution_id=execution_id, status="running", started_at=started_at))
        result = localize_driver_failure(execute_workflow(engine_id, tenant_id, workflow_def, input_data, master))
        execution_time = (time.time() - start) * 1000
        final_result = serialize_workflow_value(result.get('final_result'))
        all_results = serialize_workflow_value(result.get('all_results', {}))

        executions.record(ExecutionSnapshot(
            execution_id=execution_id, status=result['status'], progress=100,
            result=final_result, all_results=all_results, task_order=result.get('task_order', []),
            error=result.get('error', ''), error_code=result.get('error_code', ''),
            details=result.get('details', ''), started_at=started_at, execution_time_ms=execution_time,
        ))

        response = {
            "status": result['status'],
            "execution_id": execution_id,
            "execution_time_ms": execution_time
        }

        if result['status'] == 'success':
            response['final_result'] = final_result
            response['all_results'] = all_results
            response['message'] = result.get('message')
            response['task_order'] = result.get('task_order')
        else:
            error_code = result.get('error_code')
            if error_code == ErrorCode.WORKFLOW_INVALID:
                response.update(error_response(
                    ErrorCode.WORKFLOW_INVALID,
                    result.get('error', '工作流定义无效')
                ))
                return jsonify(response), 400
            response.update(error_response(
                SQL_RELATION_NOT_FOUND if error_code == SQL_RELATION_NOT_FOUND else ErrorCode.EXECUTION_FAILED,
                result.get('error', '工作流执行失败')
            ))

        status_code = 200 if result['status'] == 'success' else 500
        return jsonify(response), status_code

    except SparkDispatchError as exc:
        language = request.accept_languages.best_match(['zh-cn', 'en']) or 'zh-cn'
        message = 'Spark 工作流派发未获准。' if language == 'zh-cn' else 'Spark workflow dispatch rejected.'
        response = error_response(exc.code, message)
        response['execution_time_ms'] = (time.time() - start) * 1000
        return jsonify(response), exc.status

    except WorkflowValidationError as e:
        response = error_response(ErrorCode.WORKFLOW_INVALID, str(e))
        response["execution_time_ms"] = (time.time() - start) * 1000
        return jsonify(response), 400

    except Exception as e:
        execution_time = (time.time() - start) * 1000 if 'start' in locals() else 0
        logger.error(f"Workflow execution failed: {e}", exc_info=True)
        if execution_id:
            executions.record(ExecutionSnapshot(
                execution_id=execution_id, status="failed", progress=100,
                error=f"工作流执行失败: {str(e)}", error_code=ErrorCode.EXECUTION_FAILED,
                details=str(e), started_at=started_at, execution_time_ms=execution_time,
            ))
        response = error_response(
            ErrorCode.EXECUTION_FAILED,
            f"工作流执行失败: {str(e)}"
        )
        if execution_id:
            response["execution_id"] = execution_id
        response["execution_time_ms"] = execution_time
        return jsonify(response), 500


@app.route('/api/operators/<operator_name>/invoke', methods=['POST'])
def invoke_operator_endpoint(operator_name):
    start = time.time()
    if operator_name not in OPERATOR_REGISTRY:
        status = 404
        response = error_response(ErrorCode.OPERATOR_NOT_FOUND, f"算子 '{operator_name}' 不存在",
                                  details=f"可用算子: {', '.join(OPERATOR_REGISTRY.keys())}")
    else:
        status = 403
        response = error_response(ErrorCode.DIRECT_NOT_SUPPORTED, f"算子 '{operator_name}' 不支持 direct 调用")
    response["execution_time_ms"] = (time.time() - start) * 1000
    return jsonify(response), status


# ========================================
# 执行状态查询
# ========================================

@app.route('/api/executions/<execution_id>', methods=['GET'])
def get_execution_status(execution_id):
    """
    查询执行状态
    供 Orchestrator 轮询使用

    Response:
        {
            "status": "success",
            "execution_id": "...",
            "message": "...",
            "task_order": [...],
            "progress": 100
        }
    """
    execution = executions.get(execution_id)
    if execution is None:
        return jsonify(error_response(
            ErrorCode.EXECUTION_NOT_FOUND,
            "Execution not found"
        )), 404
    return jsonify(execution.to_dict()), 200


# ========================================
# System 注册 (自动注册到 System Backend)
# ========================================

def register_to_system():
    """
    向 System Backend 自注册（创建或更新引擎记录）
    """
    from addp_common.client import register_runtime_engine, runtime_advertised_port

    system_url = os.getenv('SYSTEM_URL', 'http://localhost:8180')
    client_secret = os.getenv('SPARK_WORKFLOW_SERVICE_CLIENT_SECRET', '')

    # 读取自身配置
    port = int(os.getenv('PORT', 8098))
    protocol = os.getenv('PROTOCOL', 'http')
    runtime_host = os.getenv('RUNTIME_HOST', 'localhost').strip()
    connection_info = {"protocol": protocol, "port": runtime_advertised_port(port)}
    if runtime_host:
        connection_info["host"] = runtime_host

    # 构建注册请求
    payload = {
        "engine_type": "spark_workflow",
        "name": "Spark 工作流引擎",
        "description": "基于 Apache Spark 的分布式工作流执行引擎",
        "connection_info": connection_info,
        "capabilities": {
            "schema_version": "engine.capabilities/v1",
            "engine_type": "spark_workflow",
            "engine_family": "workflow",
            "compute": {
                "query": {
                    "supported": True,
                    "languages": ["sql"],
                    "default_language": "sql",
                    "identifier_quotes": {"sql": "`"},
                    "result_kinds": ["table", "scalar"],
                    "read_only": True,
                    "federation": {
                        "supported": True,
                        "runtime_api": "addp.query-runtime/v1",
                        "execution_audience": "spark",
                        "target_engine_types": ["spark"],
                        "source_engine_types": ["postgresql", "mysql", "iceberg_rest"]
                    }
                },
                "workflow": {
                    "supported": True,
                    "runtime_api": "addp.workflow/v1",
                    "dynamic_operators": True,
                    "storage_access": STORAGE_ACCESS
                }
            }
        },
        "is_builtin": True  # 内置引擎，对所有租户可见
    }

    try:
        status_code, body = register_runtime_engine(
            system_url, "addp-spark", client_secret, payload
        )
        if status_code == 202:
            from addp_common.httpmetrics.runtime import start_workflow_metrics
            start_workflow_metrics("spark", system_url, client_secret, body, start_time, executions)
            logger.info("✅ Successfully registered to System Backend")
            return True
        else:
            logger.warning(f"⚠️  Failed to register: {status_code} - {body}")
            return False

    except Exception as e:
        logger.warning(f"⚠️  Failed to register to System: {e}")
        return False


def register_to_system_with_retry():
    from addp_common.client import retry_runtime_registration

    retry_runtime_registration(register_to_system, "spark_workflow", logger)


# ========================================
# 主入口
# ========================================

if __name__ == '__main__':
    from runtime_server import run
    run()

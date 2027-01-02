from __future__ import annotations

import logging
import json
import os
import time
import uuid
from datetime import datetime
from typing import Any

from addp_common.workflow_runtime.health import runtime_health

from flask import Flask, jsonify, request
from flask_cors import CORS

from addp_common.workflow_access import WorkflowAccessError
from addp_common.workflow_runtime import ExecutionRegistry, ExecutionSnapshot, WorkflowRunner, WorkflowValidationError, validate_execution_authorization, validate_workflow_def
import gim_reader
from operators import ConverterError, converter_dependencies, get_operator, invoke_operator, list_operators


app = Flask(__name__)
CORS(app)

logging.basicConfig(level=logging.INFO, format="%(asctime)s - %(name)s - %(levelname)s - %(message)s")
logger = logging.getLogger(__name__)

start_time = datetime.now()
executions = ExecutionRegistry()


class ErrorCode:
    OPERATOR_NOT_FOUND = "OPERATOR_NOT_FOUND"
    INVALID_PARAMS = "INVALID_PARAMS"
    WORKFLOW_INVALID = "WORKFLOW_INVALID"
    EXECUTION_FAILED = "EXECUTION_FAILED"
    EXECUTION_NOT_FOUND = "EXECUTION_NOT_FOUND"
    INTERNAL_ERROR = "INTERNAL_ERROR"


def error_response(error_code: str, message: str, details: str | None = None) -> dict[str, Any]:
    response: dict[str, Any] = {
        "status": "failed",
        "error": message,
        "error_code": error_code,
    }
    if details:
        response["details"] = details
    return response


@app.route("/health", methods=["GET"])
def health():
    body, code = runtime_health(
        "model3d-workflow-engine", "1.0.0", int((datetime.now() - start_time).total_seconds()),
        lambda: {"operators_count": len(list_operators()), "dependencies": converter_dependencies()},
    )
    return jsonify(body), code

@app.route("/api/operators", methods=["GET"])
def get_operators():
    category = request.args.get("category")
    operators = list_operators(request.accept_languages.best_match(["zh-cn", "en"]) or "zh-cn")
    if category:
        operators = [operator for operator in operators if operator.get("category") == category]
    return jsonify({"status": "success", "operators": operators, "count": len(operators)}), 200


@app.route("/api/workflow", methods=["POST"])
def execute_workflow():
    start = time.time()
    data = request.get_json(silent=True) or {}
    workflow_def = data.get("workflow_def")
    input_data = data.get("input_data")
    if not isinstance(input_data, dict):
        input_data = {}
    operator_ids = {operator["id"] for operator in list_operators() if "workflow" in operator.get("execution_modes", [])}
    try:
        validate_workflow_def(workflow_def, operator_ids=operator_ids)
        validate_execution_authorization(
            workflow_def,
            operator_effects={
                operator["id"]: operator["effects"]
                for operator in list_operators()
                if "workflow" in operator.get("execution_modes", [])
            },
            runtime=data.get("runtime"),
        )
    except WorkflowValidationError as exc:
        response = error_response(ErrorCode.WORKFLOW_INVALID, str(exc))
        response["execution_time_ms"] = (time.time() - start) * 1000
        return jsonify(response), 400
    timeout_seconds = _timeout_seconds(data.get("timeout_seconds"))
    runner = WorkflowRunner(
        operator_ids,
        lambda operator, params: invoke_operator(operator, params, timeout_seconds=timeout_seconds),
    )
    snapshot = executions.submit(runner, workflow_def, input_data)
    return jsonify({
        "status": snapshot.status,
        "execution_id": snapshot.execution_id,
        "execution_time_ms": (time.time() - start) * 1000,
    }), 202


@app.route("/api/operators/<name>/invoke", methods=["POST"])
def invoke_single_operator(name: str):
    started = time.time()
    execution_id = str(uuid.uuid4())
    if name in gim_reader.OPERATORS and (not request.content_length or request.content_length > gim_reader.MAX_REQUEST):
        return jsonify(error_response(ErrorCode.INVALID_PARAMS, "Invalid GIM request length")), 413
    data = request.get_json(silent=True) or {}
    params = data.get("params") if isinstance(data, dict) else None
    if not isinstance(params, dict):
        response = error_response(ErrorCode.INVALID_PARAMS, "request body must contain object field 'params'")
        response["execution_id"] = execution_id
        response["execution_time_ms"] = (time.time() - started) * 1000
        executions.record(_execution_snapshot(execution_id, "failed", response))
        return jsonify(response), 400

    timeout_seconds = _timeout_seconds(data.get("timeout_seconds"))

    try:
        operator = get_operator(name)
        if operator and "direct" not in operator["execution_modes"]:
            raise ConverterError("DIRECT_NOT_SUPPORTED", "Operator requires workflow execution", http_status=403)
        extra = {"binary_payload": data.get("binary_payload")} if name in gim_reader.OPERATORS else {}
        result = invoke_operator(name, params, timeout_seconds=timeout_seconds, **extra)
        execution_time_ms = (time.time() - started) * 1000
        response = {
            "status": "success",
            "execution_id": execution_id,
            "result": result,
            "execution_time_ms": execution_time_ms,
        }
        executions.record(ExecutionSnapshot(
            execution_id=execution_id,
            status="success",
            progress=100,
            # Inventory data belongs to the current authorized request only.
            result={} if name == "gim_inventory" else result,
            started_at=datetime.now().isoformat(),
            execution_time_ms=execution_time_ms,
        ))
        return jsonify(response), 200
    except ConverterError as exc:
        execution_time_ms = (time.time() - started) * 1000
        response = error_response(exc.error_code, exc.message, exc.details)
        response["execution_id"] = execution_id
        response["execution_time_ms"] = execution_time_ms
        executions.record(_execution_snapshot(execution_id, "failed", response))
        return jsonify(response), exc.http_status
    except WorkflowAccessError as exc:
        execution_time_ms = (time.time() - started) * 1000
        response = error_response(ErrorCode.INVALID_PARAMS, str(exc))
        response["execution_id"] = execution_id
        response["execution_time_ms"] = execution_time_ms
        executions.record(_execution_snapshot(execution_id, "failed", response))
        return jsonify(response), 400
    except Exception as exc:
        logger.exception("model3d operator invocation failed")
        execution_time_ms = (time.time() - started) * 1000
        response = error_response(ErrorCode.INTERNAL_ERROR, "internal model3d workflow error", str(exc))
        response["execution_id"] = execution_id
        response["execution_time_ms"] = execution_time_ms
        executions.record(_execution_snapshot(execution_id, "failed", response))
        return jsonify(response), 500


@app.route("/api/executions/<execution_id>", methods=["GET"])
def get_execution_status(execution_id: str):
    execution = executions.get(execution_id)
    if execution is None:
        return jsonify(error_response(ErrorCode.EXECUTION_NOT_FOUND, "Execution not found")), 404
    return jsonify(
        {
            "status": execution.status,
            "execution_id": execution_id,
            "result": execution.result,
            "all_results": execution.all_results,
            "task_order": execution.task_order,
            "current_task": execution.current_task,
            "error": execution.error,
            "error_code": execution.error_code,
            "details": execution.details,
            "progress": execution.progress,
            "logs": execution.logs,
            "started_at": execution.started_at,
            "execution_time_ms": execution.execution_time_ms,
        }
    ), 200


def register_to_system() -> bool:
    from addp_common.client import register_runtime_engine

    system_url = os.getenv("SYSTEM_URL", "http://localhost:8180")
    client_secret = os.getenv("MODEL3D_WORKFLOW_SERVICE_CLIENT_SECRET", "")
    port = int(os.getenv("PORT", 8101))
    protocol = os.getenv("PROTOCOL", "http")
    runtime_host = os.getenv("RUNTIME_HOST", "localhost").strip()
    connection_info = {"protocol": protocol, "port": port}
    if runtime_host:
        connection_info["host"] = runtime_host

    payload = {
        "engine_type": "model3d_workflow",
        "name": "Model3D 工作流引擎",
        "description": "三维建模与格式转换工作流运行时，转换算子支持受控 direct 调用",
        "connection_info": connection_info,
        "capabilities": {
            "schema_version": "engine.capabilities/v1",
            "engine_type": "model3d_workflow",
            "engine_family": "workflow",
            "compute": {
                "workflow": {
                    "supported": True,
                    "runtime_api": "addp.workflow/v1",
                    "dynamic_operators": True,
                }
            },
        },
        "is_builtin": True,
    }

    try:
        status_code, body = register_runtime_engine(
            system_url, "addp-model3d", client_secret, payload
        )
        if status_code == 202:
            from addp_common.httpmetrics.runtime import start_workflow_metrics
            start_workflow_metrics("model3d", system_url, client_secret, body, start_time, executions)
            logger.info("model3d_workflow registered to System")
            return True
        logger.warning("failed to register model3d_workflow: %s - %s", status_code, body)
        return False
    except Exception as exc:
        logger.warning("failed to register model3d_workflow: %s", exc)
        return False


def register_to_system_with_retry() -> None:
    from addp_common.client import retry_runtime_registration

    retry_runtime_registration(register_to_system, "model3d_workflow", logger)


def _execution_snapshot(execution_id: str, status: str, response: dict[str, Any]) -> ExecutionSnapshot:
    return ExecutionSnapshot(
        execution_id=execution_id,
        status=status,
        progress=100 if status in {"success", "failed"} else 0,
        result=response.get("result"),
        error=response.get("error") or "",
        error_code=response.get("error_code") or "",
        details=response.get("details") or "",
        started_at=datetime.now().isoformat(),
        execution_time_ms=response.get("execution_time_ms"),
    )


def _timeout_seconds(value: Any) -> int | None:
    if isinstance(value, bool):
        return None
    if isinstance(value, (int, float)) and value > 0:
        return int(value)
    return None


if __name__ == "__main__":
    import threading
    from addp_common.client.runtime_registration import register_after_listener

    port = int(os.getenv("PORT", 8101))

    registration_thread = threading.Thread(target=register_after_listener, args=(register_to_system_with_retry, port), daemon=True)
    registration_thread.start()

    bind_host = os.getenv("WORKFLOW_BIND_HOST", "0.0.0.0")
    logger.info("Model3D Workflow Engine listening on http://%s:%s", bind_host, port)
    logger.info("Operators: %s", len(list_operators()))
    app.run(host=bind_host, port=port, debug=False)

"""addp.workflow/v1 application. No anonymous or self-authorized execution path."""
from time import monotonic
from pathlib import Path
from tempfile import mkdtemp

from flask import Flask, jsonify, request
from osgeo import gdal

from addp_common.workflow_runtime import ExecutionRegistry
from addp_common.workflow_runtime.admission import AdmissionLimits, ExecutionAdmission, RuntimeBusy
from addp_common.workflow_runtime.health import health_dependency, runtime_health
from detection import DetectionModel
from segmentation import PromptModel
from workflow import Pipeline, operators, validate
from land_conversion import LandConversionPipeline, is_land_conversion_workflow, validate_land_conversion_workflow
from runtime_host import Unavailable


def create_app(authorize, require_dispatcher):
    """The host must authenticate the dispatcher and resolve the exact execution
    independently of the request. Status reads require that same execution scope.
    """
    app = Flask(__name__)
    app.config["MAX_CONTENT_LENGTH"] = 1 << 20
    registry = ExecutionRegistry()
    scopes = {}
    admission = ExecutionAdmission(AdmissionLimits(1, 4), AdmissionLimits(1, 1))
    started = monotonic()

    def language():
        return "en" if request.accept_languages.best_match(["zh-cn", "en"]) == "en" else "zh-cn"

    def failure(code, status):
        return jsonify(status="failed", error_code=code, error=code), status

    @app.errorhandler(Unavailable)
    def unavailable(_error):
        return failure("RUNTIME_UNAVAILABLE", 503)

    @app.get("/health")
    def health():
        def probe():
            return {"operators_count": len(operators()), "dependencies": {
                "gdal": health_dependency(gdal.GetDriverByName("GTiff") is not None and
                                          gdal.GetDriverByName("VRT") is not None, version=gdal.VersionInfo("RELEASE_NAME"))
            }}
        body, status = runtime_health("ai-workflow-engine", "1.0.0", int(monotonic()-started), probe)
        return jsonify(body), status

    @app.get("/api/operators")
    def catalog():
        category = request.args.get("category")
        items = [item for item in operators(language()) if not category or item["category"] == category]
        return jsonify(status="success", operators=items, count=len(items))

    @app.post("/api/operators/<name>/invoke")
    def direct(name):
        if name not in {op["id"] for op in operators()}:
            return failure("OPERATOR_NOT_FOUND", 404)
        return failure("DIRECT_NOT_SUPPORTED", 403)

    @app.post("/api/workflow")
    def submit():
        start = monotonic()
        body = request.get_json(silent=True)
        if (not isinstance(body, dict) or body.get("input_data", {}) != {} or "engine_id" in body
                or not isinstance(body.get("runtime"), dict) or not isinstance(body.get("workflow_def"), dict)):
            return failure("WORKFLOW_INVALID", 400)
        definition, runtime = body["workflow_def"], body["runtime"]
        try:
            if is_land_conversion_workflow(definition):
                # Land conversion is a deterministic, non-model workflow. It
                # uses the generic execution authorization and its own runtime
                # scope instead of borrowing semantic/detection profile auth.
                from addp_common.workflow_runtime import validate_execution_authorization
                validate_execution_authorization(
                    definition,
                    operator_effects={
                        "land_conversion_load": ["read"],
                        "land_conversion_review": ["read"],
                        "land_conversion_save": ["write"],
                    },
                    runtime=runtime,
                )
                if not isinstance(runtime.get("land_conversion_execution"), dict):
                    raise ValueError("land conversion execution binding is required")
                validate_land_conversion_workflow(definition, runtime)
                authorize(request)
                runner = LandConversionPipeline(runtime, Path(mkdtemp(prefix="addp-land-")))
                snapshot = registry.submit(runner, definition, admission=admission, tenant_id=runtime["tenant_id"])
                scopes[snapshot.execution_id] = (runtime["tenant_id"], lambda: None, "land_conversion")
                return jsonify(status=snapshot.status, execution_id=snapshot.execution_id,
                               execution_time_ms=(monotonic()-start)*1000), 202
            execution = authorize(request)
            if execution is None:
                raise PermissionError
            validate(definition, runtime, execution)
            # Develop bounds the live attempt. A multiview detector can take
            # longer than two minutes, but never outlive the authorization cap.
            operation = ("prompt" if isinstance(execution.model, PromptModel) else
                         "detection" if isinstance(execution.model, DetectionModel) else "semantic")
            timeout = 120 if operation == "semantic" else 3600
            runner = Pipeline(execution, runtime, language(), start + timeout)
            snapshot = registry.submit(runner, definition, admission=admission, tenant_id=execution.tenant_id)
            scopes[snapshot.execution_id] = (execution.tenant_id, execution.check, operation)
        except PermissionError:
            return failure("FORBIDDEN", 403)
        except ValueError:
            return failure("WORKFLOW_INVALID", 400)
        except RuntimeBusy:
            return failure("RUNTIME_BUSY", 503)
        return jsonify(status=snapshot.status, execution_id=snapshot.execution_id,
                       execution_time_ms=(monotonic()-start)*1000), 202

    @app.get("/api/executions/<execution_id>")
    def status(execution_id):
        scope = scopes.get(execution_id)
        if scope is None:
            return failure("EXECUTION_NOT_FOUND", 404)
        try:
            tenant, check, operation = scope
            require_dispatcher(request, tenant, operation)
            check()
        except PermissionError:
            return failure("EXECUTION_NOT_FOUND", 404)
        snapshot = registry.get(execution_id)
        if snapshot is None:
            return failure("EXECUTION_NOT_FOUND", 404)
        response = jsonify(snapshot.to_dict())
        response.headers["Cache-Control"] = "no-store"
        return response

    return app

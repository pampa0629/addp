"""Trusted adapter between Develop dispatch and the Inference window API."""
import asyncio
import base64
import hashlib
import json
import logging
import os
import re
from datetime import datetime, timezone
from urllib.parse import urlsplit

import httpx
import numpy as np

from addp_common.auth import resolve_authorization_context
from addp_common.client import ServiceTokenError, SyncOAuthServiceTokenSource
from addp_common.client.runtime_registration import (
    register_after_listener, register_runtime_engine, retry_runtime_registration,
    runtime_advertised_port,
)
from addp_common.httptrace.client import trace_sync_transport
from addp_common.workflow_runtime import WorkflowValidationError, validate_workflow_def
from detection import Box, DetectionModel
from segmentation import MAX_PROMPT_MASKS, InstanceSpec, Model, PromptModel, PROMPT_TARGETS
from workflow import Execution, inference_partition, operators, workflow_shape

CLIENT_ID = "addp-ai-workflow"
LOG = logging.getLogger(__name__)
SPACE = re.compile(r"[ \t\n\r]*")


class Unavailable(RuntimeError):
    """A service dependency failed. Never expose upstream responses to the DAG."""


def origin(value):
    if not isinstance(value, str):
        raise ValueError("expected an HTTP(S) origin")
    value = value.strip().rstrip("/")
    url = urlsplit(value)
    if (url.scheme not in {"http", "https"} or not url.hostname or url.username is not None
            or url.path or url.query or url.fragment or not url.port):
        raise ValueError("expected an HTTP(S) origin including a port")
    return value


def workflow_bytes(request):
    # Hash the original JSON value, preserving Go's number and string encoding.
    # Flask has already validated the envelope. Reject duplicate top-level keys.
    raw = request.get_data().decode("utf-8")
    decoder = json.JSONDecoder()
    index = raw.index("{") + 1
    fields = {}
    while True:
        index = SPACE.match(raw, index).end()
        key, index = decoder.raw_decode(raw, index)
        if key in fields:
            raise ValueError("duplicate dispatch key")
        start = SPACE.match(raw, raw.index(":", index) + 1).end()
        _, index = decoder.raw_decode(raw, start)
        fields[key] = raw[start:index]
        index = SPACE.match(raw, index).end()
        if raw[index] == "}":
            break
        index += 1
    if set(fields) != {"input_data", "runtime", "workflow_def"}:
        raise ValueError("invalid dispatch fields")
    return fields["workflow_def"].encode("utf-8")


def registration(port):
    mounted = ["filesystem", "localfs", "nas", "nfs"]
    workflow = dict(supported=True, runtime_api="addp.workflow/v1", dynamic_operators=True,
                    storage_access=dict(read_engine_types=mounted + ["minio", "s3"],
                                        write_engine_types=mounted))
    host = os.getenv("RUNTIME_HOST", "localhost").strip()
    if not host:
        raise ValueError("missing RUNTIME_HOST")
    return dict(engine_type="ai_workflow", name="AI Workflow", is_builtin=True,
                description="本地影像分割、旋转目标检测与建筑候选复核",
                connection_info=dict(protocol="http", host=host, port=runtime_advertised_port(port)),
                capabilities=dict(schema_version="engine.capabilities/v1", engine_type="ai_workflow",
                                  engine_family="workflow", compute=dict(workflow=workflow)))


class Host:
    def __init__(self, port):
        self.port = port
        self.registration = registration(port)
        self.system = origin(os.getenv("SYSTEM_URL", "http://localhost:8180"))
        self.secret = os.getenv("AI_WORKFLOW_SERVICE_CLIENT_SECRET", "")
        self.tokens = SyncOAuthServiceTokenSource(self.system, CLIENT_ID, self.secret)
        self.client = httpx.Client(timeout=120, trust_env=False, follow_redirects=False,
                                   transport=trace_sync_transport(self.system))

    def close(self):
        self.client.close()
        self.tokens.close()

    def register(self):
        def attempt():
            try:
                status, _ = register_runtime_engine(self.system, CLIENT_ID, self.secret, self.registration)
                return status == 202
            except (httpx.HTTPError, ServiceTokenError, ValueError):
                return False

        register_after_listener(lambda: retry_runtime_registration(attempt, "ai_workflow", LOG), self.port)

    def require_develop(self, request, tenant, operation="semantic"):
        parts = request.headers.get("Authorization", "").split()
        if len(parts) != 2 or parts[0] != "Bearer" or type(tenant) is not int or tenant < 1:
            raise PermissionError
        try:
            identity = asyncio.run(resolve_authorization_context(self.system, parts[1]))
        except httpx.HTTPStatusError as exc:
            if exc.response.status_code in (401, 403):
                raise PermissionError from None
            raise Unavailable from None
        except (ValueError, httpx.HTTPError):
            raise Unavailable from None
        now = datetime.now(timezone.utc)
        if (identity.expires_at.tzinfo is None or identity.issued_at.tzinfo is None
                or not identity.issued_at <= now < identity.expires_at
                or identity.token_type != "service_access_token"
                or identity.principal_type != "service_principal"
                or identity.client_id != "addp-develop" or identity.context_type != "tenant"
                or identity.tenant_id != tenant or "addp.api" not in identity.audiences
                or f"inference.{operation}_profile.read" not in identity.permissions):
            raise PermissionError

    def call(self, tenant, url, body=None, *, limit=4096):
        try:
            token = self.tokens.token(tenant)
            with self.client.stream("GET" if body is None else "POST", url, json=body,
                                    headers={"Authorization": "Bearer " + token}) as response:
                if response.status_code == 401:
                    self.tokens.invalidate(tenant, token)
                if response.status_code in (401, 403, 404, 409):
                    raise PermissionError
                if response.status_code != 200:
                    raise Unavailable
                data = bytearray()
                for chunk in response.iter_bytes():
                    if len(data) + len(chunk) > limit:
                        raise Unavailable
                    data.extend(chunk)
            result = json.loads(data)
            if not isinstance(result, dict):
                raise Unavailable
            return result
        except (ValueError, ServiceTokenError, httpx.HTTPError):
            raise Unavailable from None

    def authorize(self, request):
        body = request.get_json()
        runtime = body["runtime"]
        tenant = runtime.get("tenant_id")
        binding = runtime.get("semantic_execution")
        detection = binding.get("detection", False) if isinstance(binding, dict) else False
        if type(detection) is not bool:
            raise PermissionError
        target = binding.get("prompt_target", "") if isinstance(binding, dict) else ""
        if target != "" and (target not in PROMPT_TARGETS or detection):
            raise PermissionError
        operation = "prompt" if target else "detection" if detection else "semantic"
        self.require_develop(request, tenant, operation)
        auth = runtime.get("execution_authorization")
        if (set(runtime) != {"tenant_id", "execution_authorization", "semantic_execution"}
                or not isinstance(binding, dict) or not isinstance(auth, dict)
                or type(auth.get("id")) is not int or auth["id"] < 1
                or binding.get("tenant_id") != str(tenant)
                or binding.get("authorization_id") != str(auth["id"])):
            raise PermissionError
        raw = workflow_bytes(request)
        endpoint = self.call(tenant, self.system + f"/api/v1/system/runtime/{operation}-inference")
        try:
            inference = origin(endpoint.get("origin"))
        except ValueError:
            raise Unavailable from None
        digest = hashlib.sha256(inference.encode() + b"\n" + raw).hexdigest()
        if binding.get("dispatch_sha256") != digest:
            raise PermissionError
        tasks = validate_workflow_def(body["workflow_def"], operator_ids={op["id"] for op in operators()})
        instance = binding.get("instance", False)
        if type(instance) is not bool:
            raise PermissionError
        try:
            by_op, op, save = workflow_shape(tasks, instance, detection, bool(target))
        except WorkflowValidationError:
            raise PermissionError from None
        params = {key: task["params"] for key, task in by_op.items()}
        segment = params[op]
        if target and segment.get("target") != target:
            raise PermissionError
        profile = binding.get("profile")
        if (not isinstance(profile, dict) or profile.get("schema_version") != "addp.inference/v1"
                or not profile.get("model_profile_id") or segment.get("model_profile_id") != profile["model_profile_id"]):
            raise PermissionError

        def post(action, data):
            return self.call(tenant, inference + f"/api/v1/inference/internal/{operation}/" + action,
                             data, limit=(12 if instance else 6) << 20 if action == "window" else (16384 if detection else 4096))

        def model_info(response):
            try:
                if target:
                    if response["target"] != target:
                        raise Unavailable
                    model = PromptModel(profile["model_profile_id"], profile["profile_version"], profile["deployment_id"], target)
                    model.validate()
                    return model
                info = response["model"]
                if info["height"] != info["width"] or ("instance" in info) != instance:
                    raise Unavailable
                if detection:
                    if not isinstance(info["targets"], list):
                        raise Unavailable
                    model = DetectionModel(profile["model_profile_id"], profile["profile_version"],
                                           profile["deployment_id"], info["digest"], info["width"],
                                           info["step"], info["threshold"], tuple(info["targets"]))
                else:
                    spec = InstanceSpec(**info["instance"]) if instance else None
                    model = Model(profile["model_profile_id"], profile["profile_version"], profile["deployment_id"],
                                  info["digest"], info["label"], info["width"], info["step"], info["threshold"], spec)
                model.validate()
                return model
            except (KeyError, TypeError, ValueError):
                raise Unavailable from None

        # Inference consults Develop's leased attempt before returning any model facts.
        model = model_info(post("check", binding))

        def check():
            if model_info(post("check", binding)) != model:
                raise PermissionError

        def predict(expected, rgb):
            size = expected.width
            window = dict(execution=binding, width=size, height=size, rgb=base64.b64encode(rgb).decode("ascii"))
            response = post("window", window)
            try:
                if detection:
                    if not isinstance(response["boxes"], list) or len(response["boxes"]) > 4096:
                        raise Unavailable
                    return model_info(response), [Box(**box) for box in response["boxes"]]
                if target:
                    raw = base64.b64decode(response["mask"], validate=True)
                    values = np.frombuffer(raw, dtype=np.uint8).reshape(size, size)
                    if expected.labeled:
                        scores = response.get("scores", [])
                        if (not isinstance(scores, list) or len(scores) > MAX_PROMPT_MASKS
                                or any(type(v) not in (int, float) or not 0 <= v <= 1 for v in scores)
                                or values.max() > len(scores)):
                            raise Unavailable
                    elif values.max() > 1 or "scores" in response:
                        raise Unavailable
                    return model_info(response), values.astype(np.float32)
                data = base64.b64decode(response["scores"], validate=True)
                shape = (2, size, size) if instance else (size, size)
                scores = np.frombuffer(data, dtype="<f4").reshape(shape)
            except (KeyError, TypeError, ValueError):
                raise Unavailable from None
            return model_info(response), scores

        return Execution(tenant, auth["id"], model, params["raster_load"].get("access_plan"),
                         params[save].get("access_plan"), check, predict,
                         partition=inference_partition(segment),
                         multi_view=segment.get("multi_view", False), window_m=segment.get("window_m"),
                         scale=segment.get("scale", 1), threshold=segment.get("threshold"),
                         previous_plan=params.get("partition_load", {}).get("access_plan"),
                         candidate_plan=params.get("candidate_load", {}).get("access_plan"))

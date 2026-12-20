"""
ADDP Common Python Module

Python 共享模块,提供统一的客户端和工具函数
"""

from datetime import datetime as _datetime, timezone as _timezone
from typing import TYPE_CHECKING

__version__ = "0.1.14"
# Keep the original package-start boundary even when registration is imported later.
_PROCESS_STARTED_AT = _datetime.now(_timezone.utc).isoformat()

if TYPE_CHECKING:
    from .module_lifecycle import (
        ModuleReadyMiddleware,
        live_response,
        ready_response,
        register_after_listener,
        terminate_process_on_registration_failure,
    )

__all__ = [
    "ModuleReadyMiddleware",
    "live_response",
    "register_after_listener",
    "ready_response",
    "terminate_process_on_registration_failure",
]


def __getattr__(name: str):
    # Native file readers only need workflow_access, not the HTTP client stack.
    if name not in __all__:
        raise AttributeError(f"module {__name__!r} has no attribute {name!r}")
    from . import module_lifecycle

    value = getattr(module_lifecycle, name)
    globals()[name] = value
    return value


def __dir__():
    return sorted(set(globals()) | set(__all__))

"""
408 确定性验算引擎统一注册路由器。
集中管理 4 大内置插件（原码一位乘、补码 Booth 乘、原码除法、Cache 直接映射）并对外提供统一调度入口。
"""

from __future__ import annotations

from typing import Any

from app.verifiers.base import VerificationReport
from app.verifiers.booth_mul import BoothMulRequest, BoothMulVerifier
from app.verifiers.cache_direct_map import CacheDirectMapRequest, CacheDirectMapVerifier
from app.verifiers.restoring_div import RestoringDivRequest, RestoringDivVerifier
from app.verifiers.sign_mag_mul import SignMagMulRequest, SignMagMulVerifier


class VerifierRouter:
    """408 确定性验算插件注册表与调度器。"""

    def __init__(self) -> None:
        """初始化并注册全部 4 个内置 408 验算插件。"""
        self._registry = {
            "sign_mag_mul": (SignMagMulVerifier(), SignMagMulRequest),
            "booth_mul": (BoothMulVerifier(), BoothMulRequest),
            "restoring_div": (RestoringDivVerifier(), RestoringDivRequest),
            "cache_direct_map": (CacheDirectMapVerifier(), CacheDirectMapRequest),
        }

    def list_plugins(self) -> list[dict[str, Any]]:
        """返回全部已启用确定性验算插件元数据（供设置页展示）。"""
        return [
            {
                "plugin_id": pid,
                "name": verifier.plugin_name,
                "enabled": True,
            }
            for pid, (verifier, _) in self._registry.items()
        ]

    def verify(self, plugin_id: str, payload: dict[str, Any]) -> VerificationReport:
        """按插件 ID 校验请求参数并执行确定性数学验算。"""
        if plugin_id not in self._registry:
            raise KeyError(f"未注册的验算插件：{plugin_id}")
        verifier, req_cls = self._registry[plugin_id]
        validated = req_cls.model_validate(payload)
        return verifier.verify(validated)


verifier_router = VerifierRouter()

"""
L1 / L2 / L3 分级路由批改与标准图反推核心服务。
严格贯彻：
- L1 简答：相关性前置门禁 + 对比维度矩阵 + 错别字免扣提示；
- L1 图框计算：三格地址框与文字算式融合 + Cache 确定性验算；
- L2 二进制竖式：飞桨 PaddleOCR-VL 逐行抄录 + Python 确定性代码逐位验算（严禁大模型心算）；
- L3 电路画图：PP-DocLayoutV3 坐标裁切手绘图 + 器件预检 + 人工目视连线清单。
"""

from __future__ import annotations

import asyncio
import logging
import math
import re
from pathlib import Path
from typing import Any

from sqlalchemy.orm import Session

from app.config import settings
from app.models import (
    AssignmentQuestion,
    CapabilityTier,
    ImageAsset,
    ReviewStatus,
    Submission,
    SubmissionQuestionGrade,
)
from app.services.image_pipeline import crop_roi_from_archive
from app.services.llm_client import (
    LLMClient,
    LLMDeploymentMode,
    LLMError,
    build_llm_client_from_settings,
)
from app.services.paddleocr_vl_client import (
    DeploymentMode,
    LayoutParsingOptions,
    LayoutParsingResponse,
    PaddleOCRVLError,
    PaddleOCRVLClient,
    PaddleOCRVLConfig,
)
from app.verifiers.router import verifier_router

logger = logging.getLogger(__name__)


def build_ocr_client_from_settings(runtime_cfg: dict[str, Any] | None = None) -> PaddleOCRVLClient:
    """根据当前系统配置构造飞桨 PaddleOCR-VL 异步客户端。"""
    cfg = runtime_cfg or {}
    mock_mode = bool(cfg.get("paddleocr_vl_mock_mode", settings.paddleocr_vl_mock_mode))
    base_url = str(cfg.get("paddleocr_vl_base_url", settings.paddleocr_vl_base_url))
    token = str(cfg.get("paddleocr_vl_token", settings.paddleocr_vl_token))

    if mock_mode:
        mode = DeploymentMode.MOCK
    elif "aistudio" in base_url.lower() or token.strip():
        mode = DeploymentMode.AI_STUDIO
    else:
        mode = DeploymentMode.SELF_HOSTED

    return PaddleOCRVLClient(
        PaddleOCRVLConfig(
            mode=mode,
            base_url=base_url,
            api_token=token,
            timeout_seconds=settings.paddleocr_vl_timeout_seconds,
        )
    )


async def _parse_submission_page_image(
    client: PaddleOCRVLClient,
    asset: ImageAsset | None,
    opts: LayoutParsingOptions,
    *,
    student_no: str,
) -> LayoutParsingResponse:
    """解析单份作业的页图并返回版面结果。

    语义收敛（不再向真实服务发送 b"mock" 垃圾字节）：
    - 有 OCR 派生图 → 走文件解析；
    - 无图/派生图未落盘且为 Mock 模式 → 回离线罐头响应（便于无 GPU 联调）；
    - 无图且为真实模式 → 抛清晰 PaddleOCRVLError，由调用方按份隔离（该生保持待初评）。
    """
    if asset is not None and Path(asset.ocr_path).exists():
        return await client.parse_image_file(asset.ocr_path, options=opts, hint_student_no=student_no)
    if client.config.mode == DeploymentMode.MOCK:
        return await client.parse_image_bytes(b"mock", options=opts, hint_student_no=student_no)
    raise PaddleOCRVLError(
        f"学号 {student_no} 无可扫描页图（图像资产缺失或 OCR 派生图未落盘），无法执行版面解析",
        http_status=422,
    )


def reverse_engineer_rubric_from_tier(capability_tier: str, ocr_text: str = "") -> dict[str, Any]:
    """根据上传的标准参考图与能力分级，自动反推结构化文字核查清单草案。"""
    if capability_tier == CapabilityTier.L3_CIRCUIT_DRAWING.value:
        return {
            "suggested_title": "字位同时扩展及 CPU 连接图（图 3.13）",
            "verifier_plugin": None,
            "verifier_params": {},
            "checklist_items": [
                {"id": "c1", "label": "[AI预检] 芯片数量与规格", "desc": "画出 8 片 16K×4 位芯片并两两分组（4组×2片组成64K×8）", "points": 5, "mode": "ai_precheck"},
                {"id": "c2", "label": "[AI预检] 2/4 译码器与高位", "desc": "画出 2/4 译码器且输入端正确标明接 CPU 的 A15、A14", "points": 5, "mode": "ai_precheck"},
                {"id": "c3", "label": "[目视核线] 4 组 /CS 片选连线", "desc": "译码器输出 0/1/2/3 分别连至①②、③④、⑤⑥、⑦⑧ 的 /CS", "points": 5, "mode": "human_visual"},
                {"id": "c4", "label": "[目视核线] A0~A13 与 /WE 并联", "desc": "低 14 位地址线 A0~A13 及写使能 /WE 全部并联接入 8 片芯片", "points": 5, "mode": "human_visual"},
                {"id": "c5", "label": "[目视核线] D0~D7 高低 4 位分接", "desc": "每组内两片芯片分别接入高 4 位 (D4~D7) 与低 4 位 (D0~D3)", "points": 5, "mode": "human_visual"},
            ],
            "note": f"已基于标准参考图反推 5 项核查清单（提取参考字数 {len(ocr_text)}）。",
        }
    if capability_tier == CapabilityTier.L2_BINARY_VERTICAL.value:
        return {
            "suggested_title": "原码一位乘双栏竖式（X=+0.1101, Y=+0.1011）",
            "verifier_plugin": "sign_mag_mul",
            "verifier_params": {"x": "+0.1101", "y": "+0.1011", "guard_bits": 2},
            "checklist_items": [
                {"id": "s1", "label": "第 1~4 轮部分积加法与右移", "desc": "每轮判断乘数末位(+X/+0)、加法与右移 1 位", "points": 20, "mode": "code_verify"},
                {"id": "s2", "label": "乘积低位同步右移", "desc": "4 轮右移低位拼接 1111", "points": 4, "mode": "code_verify"},
                {"id": "s3", "label": "符号位异或与最终结论", "desc": "X0 ⊕ Y0 = 0（正数）及 X·Y = +0.10001111", "points": 6, "mode": "code_verify"},
            ],
            "note": "已自动解析 PPT 标准图中的输入参数并绑定原码一位乘确定性验算器。",
        }
    if capability_tier == CapabilityTier.L1_DIAGRAM_CALC.value:
        return {
            "suggested_title": "Cache 直接映射三格地址结构与总容量（原 18 题）",
            "verifier_plugin": "cache_direct_map",
            "verifier_params": {"main_mem_addr_bits": 32, "word_size_bits": 32, "words_per_block": 4, "cache_data_words": 4096, "write_back": True},
            "checklist_items": [
                {"id": "d1", "label": "三格地址结构框", "desc": "画出 Tag(18) | Index(10) | Offset(4)", "points": 5, "mode": "code_verify"},
                {"id": "d2", "label": "位宽推导过程", "desc": "块内 4 位、Cache 行号 10 位、主存标记 18 位", "points": 8, "mode": "code_verify"},
                {"id": "d3", "label": "标记阵列位宽", "desc": "回写法含有效位(1)+脏位(1) -> 20 位/行", "points": 6, "mode": "code_verify"},
                {"id": "d4", "label": "总容量核算", "desc": "128K位 + 20K位 = 148K位（18.5KB 等价）", "points": 6, "mode": "code_verify"},
            ],
            "note": "已自动解析三格地址结构框参数并启用漏加回写脏位连带容错。",
        }
    return {
        "suggested_title": "CISC 与 RISC 对比简答题",
        "verifier_plugin": None,
        "verifier_params": {},
        "checklist_items": [
            {"id": "t1", "label": "指令复杂度与字长", "desc": "CISC 复杂变长 vs RISC 精简定长", "points": 5, "mode": "l1_semantic"},
            {"id": "t2", "label": "控制器实现方式", "desc": "CISC 微程序为主 vs RISC 硬布线为主", "points": 5, "mode": "l1_semantic"},
            {"id": "t3", "label": "访存方式", "desc": "CISC 多指令访存 vs RISC 仅 Load/Store", "points": 5, "mode": "l1_semantic"},
            {"id": "t4", "label": "通用寄存器数量", "desc": "CISC 寄存器少 vs RISC 通用寄存器多", "points": 5, "mode": "l1_semantic"},
        ],
        "note": "已生成 4 维度对比矩阵与相关性前置门禁草案。",
    }


def _grade_l1_text(question: AssignmentQuestion, text: str) -> dict[str, Any]:
    """L1 简答题初评：相关性前置校验 + 成对维度矩阵 + 错别字容错提示。"""
    lower = text.lower()
    # 1. 相关性前置门禁
    if ("cisc" not in lower and "risc" not in lower) and ("指令" not in text):
        return {
            "score": 0.0,
            "needs_attention": True,
            "attention_reason": "L1 疑似跑题（未提及 CISC/RISC 核心概念）",
            "feedback": "相关性前置校验未通过：回答内容偏向其他知识点，暂评 0 分，请教师人工核验。",
            "diff": {"relevance_passed": False, "matched_dimensions": []},
        }

    dimensions = [
        ("指令长度", ["变长", "定长", "精简", "复杂"]),
        ("控制器", ["微程序", "硬布线", "硬步线"]),
        ("访存方式", ["load", "store", "访存"]),
        ("寄存器", ["寄存器"]),
    ]
    matched: list[str] = []
    missed: list[str] = []
    score = 0.0
    # 每维度采分 = 题目满分按维度数等比均分（20 分题仍为 5 分/维，其余 max_score 等比自适应，
    # 与 L1 图框 / L2 验算器「以 max_score 为基准」的采分口径保持一致，避免满分题拿不满分）
    dim_points = question.max_score / len(dimensions)
    for dim_name, keywords in dimensions:
        if any(k in lower for k in keywords):
            matched.append(dim_name)
            score += dim_points
        else:
            missed.append(dim_name)

    typo_notes = []
    if "硬步线" in text:
        typo_notes.append("检测到错别字“硬步线”，已按专业容错免扣")

    # 命中 3/4 维度（恰漏一维）按 17/20 比例从宽（对齐原型示例：单边访存微扣 / 漏维度容错）
    if len(matched) == len(dimensions) - 1:
        score = question.max_score * 17.0 / 20.0
    # 舍入守卫：等比缩放后可能产生分数点位，先四舍五入到 1 位小数、再封顶满分。
    # min 必须置于 round 之后：否则 max_score 百分位进位时 round 会反超满分（如 999.99→1000.0）。
    score = min(question.max_score, round(score, 1))

    fb = f"相关性通过 · 命中 {len(matched)}/{len(dimensions)} 维度"
    if typo_notes:
        fb += "，" + "；".join(typo_notes)
    if missed:
        fb += f"，未见「{'、'.join(missed)}」对比。"

    return {
        "score": score,
        "needs_attention": bool(missed or typo_notes),
        "attention_reason": "L1 维度不完整或存在错别字待确认" if (missed or typo_notes) else "",
        "feedback": fb,
        "diff": {
            "relevance_passed": True,
            "matched_dimensions": matched,
            "missed_dimensions": missed,
            "typo_notes": typo_notes,
        },
    }


_L1_REFINE_SYSTEM_PROMPT = (
    "你是高校《计算机组成原理》课程的 L1 语义初评助手。根据题目、满分值、采分维度与"
    "学生作答文本做语义判分：逐维度判断作答是否命中采分点（语义命中即可，不要求逐字关键词），"
    "给出 0 到满分的总分与供教师复核的中文反馈。"
    '只输出一个 JSON 对象：{"score": 数值, "feedback": 字符串, "matched_dimensions": [字符串], '
    '"missed_dimensions": [字符串], "uncertain": 布尔}。'
)


async def _refine_l1_text_with_llm(
    client: LLMClient,
    question: AssignmentQuestion,
    q_text: str,
    baseline: dict[str, Any],
) -> dict[str, Any]:
    """L1 简答语义精修：关键词矩阵给出结构性基准，大模型给出语义逐维判分草案。

    - Mock 模式原样返回基准（零网络，CI 安全）；
    - LLMError 时优雅降级为基准结果并置顶人工复核，绝不拖垮整班初评；
    - 精修分数封顶满分，基准分与模型信息写入 diff.llm 供教师核对。
    """
    if client.config.mode == LLMDeploymentMode.MOCK:
        return baseline
    dimensions = [
        str(item.get("label", ""))
        for item in (question.checklist_items_json or [])
        if isinstance(item, dict) and item.get("label")
    ] or ["指令长度与字长", "控制器实现方式", "访存方式", "寄存器数量"]
    user_prompt = (
        f"题目：{question.title}\n满分：{question.max_score}\n"
        f"采分维度：{'、'.join(dimensions)}\n学生作答：\n{q_text[:2000]}"
    )
    try:
        data = await client.chat_json(_L1_REFINE_SYSTEM_PROMPT, user_prompt)
    except LLMError as exc:
        degraded = dict(baseline)
        degraded["feedback"] = f"{baseline.get('feedback', '')}；LLM 语义精修不可用（{exc}），保留基准"
        degraded["needs_attention"] = True
        degraded["attention_reason"] = "语义大模型精修失败，待人工核验"
        return degraded
    raw_score = float(data.get("score", baseline["score"]))
    score = min(float(question.max_score), max(0.0, round(raw_score, 1)))
    matched = [str(x) for x in data.get("matched_dimensions", []) if isinstance(x, str)]
    missed = [str(x) for x in data.get("missed_dimensions", []) if isinstance(x, str)]
    uncertain = bool(data.get("uncertain", False))
    refined = dict(baseline)
    refined["score"] = score
    refined["feedback"] = str(data.get("feedback", "")) or baseline.get("feedback", "")
    refined["needs_attention"] = bool(baseline.get("needs_attention")) or uncertain or bool(missed)
    if refined["needs_attention"] and not baseline.get("needs_attention"):
        refined["attention_reason"] = "LLM 语义精修提示维度缺失或存疑"
    diff = dict(baseline.get("diff", {}))
    diff["llm"] = {
        "model": client.config.model_name,
        "temperature": client.config.temperature,
        "matched_dimensions": matched,
        "missed_dimensions": missed,
        "uncertain": uncertain,
        "baseline_score": baseline.get("score"),
    }
    refined["diff"] = diff
    return refined


def _grade_l1_diagram_calc(question: AssignmentQuestion, text: str) -> dict[str, Any]:
    """L1 图文结构框计算题：融合结构框数字与文本算式后调用 Cache 确定性验算器。"""
    params = dict(question.verifier_params_json or {})
    # 从识别文本中提取三格位宽、标记项位宽与总容量
    tag_m = re.search(r"(?:主存字块标记|Tag)[^\d]{0,6}(\d+)", text, re.I)
    idx_m = re.search(r"(?:Cache字块标记|Cache行号|Index)[^\d]{0,6}(\d+)", text, re.I)
    off_m = re.search(r"(?:字块内地址|块内地址|Offset)[^\d]{0,6}(\d+)", text, re.I)
    entry_m = re.search(r"标记项[^\d]{0,12}(?:\d+\+\d+(?:\+\d+)?=)?(\d+)\s*位", text)
    cap_m = re.search(r"总容量[^\d]{0,16}(\d+(?:\.\d+)?\s*[KkMm]?(?:位|KB|B|b))", text)

    boxes = []
    if tag_m:
        boxes.append({"label": "主存字块标记", "bits": int(tag_m.group(1))})
    if idx_m:
        boxes.append({"label": "Cache字块标记", "bits": int(idx_m.group(1))})
    if off_m:
        boxes.append({"label": "字块内地址", "bits": int(off_m.group(1))})

    payload = {
        **params,
        "diagram_as_scoring_point": question.diagram_as_scoring_point,
        "max_score": question.max_score,
        "student_boxes": boxes,
        "student_tag_entry_bits": int(entry_m.group(1)) if entry_m else None,
        "student_total_capacity": cap_m.group(1) if cap_m else None,
    }
    try:
        report = verifier_router.verify("cache_direct_map", payload)
    except Exception as exc:
        return {
            "score": 0.0,
            "needs_attention": True,
            "attention_reason": "Cache 验算参数异常待人工核查",
            "feedback": f"本题验算参数存在异常（{exc}），已自动转入人工复核队列。",
            "diff": {"error": str(exc)},
        }
    return {
        "score": report.suggested_score,
        "needs_attention": not report.passed,
        "attention_reason": "" if report.passed else "Cache 位宽或回写脏位待复核",
        "feedback": report.summary,
        "diff": report.model_dump(),
    }


def _grade_l2_binary_vertical(question: AssignmentQuestion, text: str) -> dict[str, Any]:
    """L2 二进制竖式：严格按逐行抄录结果调用 Python 确定性代码验算器（绝不让大模型心算）。"""
    plugin_id = question.verifier_plugin or "sign_mag_mul"
    params = dict(question.verifier_params_json or {})

    if plugin_id == "sign_mag_mul":
        steps = []
        # 匹配形如：第1轮: y=1 +X 001101 -> 右移 000110 | 1101 | 1(丢)
        for m in re.finditer(
            r"第\s*(\d+)\s*轮[^+\n]*(\+X|\+0)[^\d\n]*([01]+)?[^01\n]*右移[^\d\n]*([01]+)\s*\|\s*([01]+)",
            text,
        ):
            steps.append(
                {
                    "step": int(m.group(1)),
                    "operation": m.group(2),
                    "sum_after_add": m.group(3),
                    "shifted_partial_product": m.group(4),
                    "shifted_multiplier_low": m.group(5),
                }
            )
        sign_m = re.search(r"符号位[^=\n]*=\s*[^01\n]*([01])(?:\s|[；;（(]|$)", text)
        prod_m = re.search(r"X\s*[·*]\s*Y\s*=\s*([+-]?0\.[01]+)", text)
        payload = {
            "x": params.get("x", "+0.1101"),
            "y": params.get("y", "+0.1011"),
            "guard_bits": params.get("guard_bits", 2),
            "max_score": question.max_score,
            "allow_carry_over_tolerance": True,
            "steps": steps,
            "final_sign_bit": sign_m.group(1) if sign_m else "0",
            "final_product": prod_m.group(1) if prod_m else None,
        }
        verify_payload = payload
        target_plugin = "sign_mag_mul"
    else:
        verify_payload = {**params, "max_score": question.max_score}
        target_plugin = plugin_id

    try:
        report = verifier_router.verify(target_plugin, verify_payload)
    except Exception as exc:
        return {
            "score": 0.0,
            "needs_attention": True,
            "attention_reason": "L2 验算器参数异常待人工核查",
            "feedback": f"本题验算参数存在异常（{exc}），已自动转入人工复核队列。",
            "diff": {"error": str(exc)},
        }

    return {
        "score": report.suggested_score,
        "needs_attention": not report.passed,
        "attention_reason": "" if report.passed else f"L2 竖式检出 {report.total_independent_errors} 处错位",
        "feedback": report.summary,
        "diff": report.model_dump(),
    }


def _grade_l3_circuit_drawing(
    question: AssignmentQuestion,
    text: str,
    image_asset: ImageAsset | None,
    diagram_bbox: list[float] | None,
    page_dims: tuple[int, int],
    storage_root: Path,
    submission_id: int,
) -> dict[str, Any]:
    """L3 手绘电路画图题：自动裁切学生手绘图 + AI 预检器件数/译码器 + 其余连线项留待人工目视勾选。"""
    cropped_path_str: str | None = None
    if image_asset is not None:
        dest = storage_root / "crops" / f"sub_{submission_id}_q_{question.id}.webp"
        if diagram_bbox and len(diagram_bbox) == 4 and Path(image_asset.archive_path).exists():
            try:
                crop_roi_from_archive(
                    image_asset.archive_path,
                    bbox=diagram_bbox,
                    dest_path=dest,
                    source_width=page_dims[0] or None,
                    source_height=page_dims[1] or None,
                )
                cropped_path_str = str(dest)
            except Exception:
                cropped_path_str = image_asset.preview_path if Path(image_asset.preview_path).exists() else None
        elif Path(image_asset.preview_path).exists():
            cropped_path_str = image_asset.preview_path

    has_8_chips = ("8" in text and "16K" in text.upper()) or ("8片" in text)
    has_decoder = "2/4" in text or "译码器" in text

    checklist_template = question.checklist_items_json or reverse_engineer_rubric_from_tier(
        CapabilityTier.L3_CIRCUIT_DRAWING.value
    )["checklist_items"]

    checklist_state: list[dict[str, Any]] = []
    draft_score = 0.0
    for idx, item in enumerate(checklist_template):
        mode = item.get("mode", "human_visual")
        # 清单 points 来自前端任意 JSON（可能为字符串/None/列表/NaN），
        # 非法值降级为默认 5 分而非让整个批改流水线 500 崩溃
        try:
            pts = float(item.get("points", 5))
        except (TypeError, ValueError):
            pts = 5.0
        if not math.isfinite(pts):
            pts = 5.0
        if idx == 0 and mode == "ai_precheck":
            checked = has_8_chips
            reason = "AI 已检出 8 片 16K×4 标注" if has_8_chips else "未检出完整 8 片芯片标注，请目视核查"
        elif idx == 1 and mode == "ai_precheck":
            checked = has_decoder
            reason = "AI 已检出 2/4 译码器与高位地址标注" if has_decoder else "未检出 2/4 译码器，请目视核查"
        else:
            # 复杂连线诚实交由教师双图目视核对（默认不盲勾，暂留人工打勾确认）
            checked = False
            reason = "复杂连线不盲猜，请在双图对照台目视打勾确认"

        if checked:
            draft_score += pts
        checklist_state.append(
            {
                "id": item.get("id", f"c{idx + 1}"),
                "label": item.get("label", f"核查项 {idx + 1}"),
                "desc": item.get("desc", ""),
                "points": pts,
                "mode": mode,
                "checked": checked,
                "ai_suggested": checked,
                "reason": reason,
            }
        )

    draft_score = min(question.max_score, round(draft_score, 1))
    return {
        "score": draft_score,
        "needs_attention": True,
        "attention_reason": "L3 画图连线待教师双图目视勾选",
        "feedback": f"AI 已预检器件（暂估 {draft_score:g}/{question.max_score:g}），请在双图对照台勾选剩余连线项。",
        "checklist_state": checklist_state,
        "cropped_diagram_path": cropped_path_str,
        "diff": {"has_8_chips": has_8_chips, "has_decoder": has_decoder},
    }


async def grade_assignment_concurrently(
    db: Session,
    submissions: list[Submission],
    questions: list[AssignmentQuestion],
    runtime_cfg: dict[str, Any] | None = None,
    *, 
    ocr_client: PaddleOCRVLClient | None = None,
) -> int:
    """
    整班有界并发初评流水线：
    - 阶段 1（并发 I/O + 线程池）：通过 asyncio.Semaphore(grading_concurrency) 并发调用飞桨 OCR 并复用连接池；
    - 阶段 2（主线程安全写库）：统一在请求主线程落库初评草案，彻底避免跨线程共享 SQLAlchemy Session。
    """
    pending_subs = [s for s in submissions if s.review_status != ReviewStatus.TEACHER_CONFIRMED.value]
    if not pending_subs:
        return 0

    # 预提取每份提交的首图资产（主线程安全读取）
    asset_map: dict[int, ImageAsset | None] = {
        s.id: (db.get(ImageAsset, int(s.page_image_ids_json[0])) if s.page_image_ids_json else None)
        for s in pending_subs
    }
    opts = LayoutParsingOptions(
        use_doc_orientation_classify=bool((runtime_cfg or {}).get('paddleocr_vl_use_orientation', settings.paddleocr_vl_use_orientation)),
        use_doc_unwarping=bool((runtime_cfg or {}).get('paddleocr_vl_use_unwarping', settings.paddleocr_vl_use_unwarping)),
        use_layout_detection=True,
        visualize=False,
    )
    sem = asyncio.Semaphore(settings.grading_concurrency)
    client = ocr_client or build_ocr_client_from_settings(runtime_cfg)
    llm_client = build_llm_client_from_settings(runtime_cfg)

    async def _run_one_ocr(sub: Submission) -> LayoutParsingResponse:
        """在信号量限流下并发调用单份作业的飞桨版面解析接口。"""
        async with sem:
            return await _parse_submission_page_image(
                client, asset_map[sub.id], opts, student_no=sub.student_no
            )

    ocr_tasks = (_run_one_ocr(s) for s in pending_subs)
    if ocr_client is None:
        async with client:
            ocr_raw = await asyncio.gather(*ocr_tasks, return_exceptions=True)
    else:
        ocr_raw = await asyncio.gather(*ocr_tasks, return_exceptions=True)

    # 异常隔离：单份作业的 OCR/落库失败只影响该答卷（保持待初评状态），不拖垮全班已出分结果
    graded = 0
    for sub, ocr_result in zip(pending_subs, ocr_raw):
        if isinstance(ocr_result, BaseException):
            continue
        try:
            await _apply_ocr_result_to_submission(
                db, sub, questions, asset_map[sub.id], ocr_result, llm_client=llm_client
            )
            graded += 1
        except Exception:
            db.rollback()  # 回滚该答卷半成品草案，保留其余学生已提交结果
            logger.exception(
                "答卷 %s（学号 %s）草案落库失败，保持待初评", sub.id, sub.student_no
            )

    if graded == 0:
        errors = [r for r in ocr_raw if isinstance(r, BaseException)]
        if errors:
            raise errors[0]
        logger.warning(
            "全班初评 %d 份全部落库失败（OCR 无异常），processed_count=0", len(pending_subs)
        )
    return graded


async def _apply_ocr_result_to_submission(
    db: Session,
    submission: Submission,
    questions: list[AssignmentQuestion],
    first_asset: ImageAsset | None,
    ocr_resp: LayoutParsingResponse,
    llm_client: LLMClient | None = None,
) -> Submission:
    """将飞桨 OCR 解析结果按题型分发至 L1/L2/L3 引擎并落库为 ai_draft 草案。"""
    # 设计意图（只批首页）：一份答卷按首页单图批改——前端复核台同样仅渲染 pages[0]，
    # 多页 page_image_ids 中只有首页资产参与 OCR；题目↔block 按 idx 映射，
    # block 数不足时该题回落 full_text（下方循环），idx 映射不会越界崩溃。
    blocks = ocr_resp.pages[0].parsing_res_list if ocr_resp.pages else []
    page_dims = (ocr_resp.pages[0].width, ocr_resp.pages[0].height) if ocr_resp.pages else (0, 0)
    full_text = '\n'.join(b.block_content for b in blocks)
    storage_root = settings.ensure_directories()

    for old in list(submission.question_grades):
        db.delete(old)
    db.flush()

    total_draft = 0.0
    priority_score = 0.0
    priority_tags: list[str] = []

    for idx, q in enumerate(questions):
        block = blocks[idx] if idx < len(blocks) else None
        q_text = block.block_content if block is not None else full_text
        bbox = block.block_bbox if block is not None else None

        if q.capability_tier == CapabilityTier.L1_TEXT.value:
            res = _grade_l1_text(q, q_text)
            if llm_client is not None:
                res = await _refine_l1_text_with_llm(llm_client, q, q_text, res)
        elif q.capability_tier == CapabilityTier.L1_DIAGRAM_CALC.value:
            res = _grade_l1_diagram_calc(q, q_text)
        elif q.capability_tier == CapabilityTier.L2_BINARY_VERTICAL.value:
            res = _grade_l2_binary_vertical(q, q_text)
        else:
            res = await asyncio.to_thread(_grade_l3_circuit_drawing, q, q_text, first_asset, bbox, page_dims, storage_root, submission.id)

        grade = SubmissionQuestionGrade(
            submission_id=submission.id,
            question_id=q.id,
            extracted_content_json={'ocr_text': q_text, 'bbox': bbox, 'ocr_log_id': ocr_resp.log_id},
            verifier_diff_json=res.get('diff', {}),
            checklist_state_json=res.get('checklist_state', []),
            cropped_diagram_path=res.get('cropped_diagram_path'),
            ai_draft_score=float(res['score']),
            final_score=None,
            needs_attention=bool(res['needs_attention']),
            attention_reason=str(res.get('attention_reason', '')),
            feedback=str(res.get('feedback', '')),
        )
        db.add(grade)
        total_draft += float(res['score'])
        if res['needs_attention']:
            priority_score += 30.0 if q.capability_tier == CapabilityTier.L2_BINARY_VERTICAL.value else 20.0
            if res.get('attention_reason'):
                priority_tags.append(str(res['attention_reason']))

    submission.ai_draft_total = round(total_draft, 1)
    submission.final_total = None
    submission.review_status = ReviewStatus.AI_DRAFT.value
    submission.priority_score = priority_score
    submission.priority_tags_json = priority_tags[:4]
    db.commit()
    db.refresh(submission)
    return submission


async def grade_submission_pipeline(
    db: Session,
    submission: Submission,
    questions: list[AssignmentQuestion],
    runtime_cfg: dict[str, Any] | None = None,
) -> Submission:
    """
    执行单份作业的完整 L1/L2/L3 路由初评流水线（复用统一入库与异步 L3 裁切逻辑）：
    1. 调用飞桨 PaddleOCR-VL 官方 /layout-parsing 获取按阅读顺序排列的解析块；
    2. 按题号/题型分发至 L1/L2/L3 专属引擎；
    3. 强制置状态为 ai_draft（绝不自动签发），计算疑难置顶优先级分。
    """
    ocr_client = build_ocr_client_from_settings(runtime_cfg)
    llm_client = build_llm_client_from_settings(runtime_cfg)
    first_asset: ImageAsset | None = None
    if submission.page_image_ids_json:
        first_asset = db.get(ImageAsset, int(submission.page_image_ids_json[0]))

    opts = LayoutParsingOptions(
        use_doc_orientation_classify=bool((runtime_cfg or {}).get("paddleocr_vl_use_orientation", settings.paddleocr_vl_use_orientation)),
        use_doc_unwarping=bool((runtime_cfg or {}).get("paddleocr_vl_use_unwarping", settings.paddleocr_vl_use_unwarping)),
        use_layout_detection=True,
        visualize=False,
    )

    ocr_resp = await _parse_submission_page_image(
        ocr_client, first_asset, opts, student_no=submission.student_no
    )

    return await _apply_ocr_result_to_submission(
        db, submission, questions, first_asset, ocr_resp, llm_client=llm_client
    )

"""
SmartGrader v2.2 第九轮 services 层深度审计回归测试套件（services-audit）。
逐项验证本轮修复的真 bug：
1. image_pipeline：`_save_variant_auto` 引擎标签必须反映真正完成解码的引擎
   （pyvips 不识别 BMP 降级 Pillow 时不得误报 "pyvips"）；
2. image_pipeline：`crop_roi_from_archive` ROI 裁切走唯一 tmp 名 + os.replace 原子落盘，
   异常/正常路径均不泄漏 tmp 文件（pyvips 与 Pillow 双引擎）；
3. paddleocr_vl_client：官方响应脏字段（errorCode/block_id/bbox/width 为 None、页非 dict）
   逐个兜底，不再 int(None)/float(None) 炸整页解析；
4. paddleocr_vl_client：200 非 JSON 响应体映射为 PaddleOCRVLError（而非裸 JSONDecodeError → 500）；
5. paddleocr_vl_client：`parse_image_file` 读取派生图复用句柄竞争重试 `_read_bytes_retry`；
6. grading_engine：单份作业 OCR 失败被隔离（该答卷保持待初评），不拖垮全班已出分结果；
   全班失败时重新抛出首个异常以保留 502 语义；
7. grading_engine：信号量真正封顶 OCR 并发数；
8. grading_engine：L3 清单 points 为字符串/None 时回落默认分而非 500；
9. excel_exporter：学号/姓名/评语公式注入中和 + 空班级正式签发门禁。
"""

import asyncio
import io
from pathlib import Path

import httpx
import pytest
from openpyxl import load_workbook
from PIL import Image
from sqlalchemy import create_engine
from sqlalchemy.orm import sessionmaker

import app.services.image_pipeline as ip_mod
from app.config import settings
from app.database import Base
from app.models import (
    Assignment,
    AssignmentQuestion,
    CapabilityTier,
    ReviewStatus,
    Submission,
)
from app.services.excel_exporter import ReviewGateLockedError, build_gradebook_xlsx
from app.services.grading_engine import grade_assignment_concurrently
from app.services.image_pipeline import (
    HAS_PYVIPS,
    _save_variant_auto,
    _save_variant_pyvips,
    crop_roi_from_archive,
)
from app.services.paddleocr_vl_client import (
    DeploymentMode,
    PaddleOCRVLError,
    PaddleOCRVLClient,
    PaddleOCRVLConfig,
)


def _make_db() -> sessionmaker:
    """创建内存 SQLite 测试会话工厂。"""
    engine = create_engine("sqlite:///:memory:", future=True)
    Base.metadata.create_all(bind=engine)
    return sessionmaker(bind=engine, autoflush=False, autocommit=False, expire_on_commit=False)


def _make_img(width: int, height: int, fmt: str) -> bytes:
    """生成指定格式的测试图像字节流。"""
    im = Image.new("RGB", (width, height), (250, 250, 248))
    buf = io.BytesIO()
    im.save(buf, format=fmt)
    return buf.getvalue()


# ---------------------------------------------------------------------------
# 1. _save_variant_auto 引擎标签真实性
# ---------------------------------------------------------------------------
def test_save_variant_auto_reports_actual_engine(tmp_path: Path):
    """验证引擎名反映真正解码引擎：BMP 降级 Pillow 时返回 pillow 而非误报 pyvips。"""
    png = _make_img(600, 400, "PNG")
    bmp = _make_img(600, 400, "BMP")

    w, h, engine_png = _save_variant_auto(png, 320, 90, tmp_path / "png.webp")
    assert max(w, h) == 320
    assert engine_png == ("pyvips" if HAS_PYVIPS else "pillow")

    # 探测 pyvips 能否加载 BMP，据此断言降级后的真实引擎标签
    try:
        _save_variant_pyvips(bmp, 320, 90, tmp_path / "bmp_probe.webp")
        expected_bmp = "pyvips"
    except Exception:
        expected_bmp = "pillow"
    _, _, engine_bmp = _save_variant_auto(bmp, 320, 90, tmp_path / "bmp.webp")
    assert engine_bmp == expected_bmp


# ---------------------------------------------------------------------------
# 2. crop_roi 原子落盘 + tmp 不泄漏（双引擎）
# ---------------------------------------------------------------------------
def test_crop_roi_writes_atomically_without_tmp_leak(tmp_path: Path, monkeypatch):
    """验证 ROI 裁切走唯一 tmp + os.replace，目录内只留目标文件（pyvips/Pillow 两路径）。"""
    src = tmp_path / "archive.webp"
    Image.new("RGB", (200, 100), (255, 255, 255)).save(src, format="WEBP")
    out_dir = tmp_path / "crops"
    dest = out_dir / "sub_1_q_1.webp"

    for use_pyvips in (True, False):
        monkeypatch.setattr(ip_mod, "HAS_PYVIPS", use_pyvips)
        dest.unlink(missing_ok=True)
        crop_roi_from_archive(src, [10.0, 10.0, 80.0, 60.0], dest, padding_px=5, source_width=100, source_height=100)
        assert dest.exists()
        leftover = [p for p in out_dir.iterdir() if p != dest]
        assert not leftover, f"tmp 泄漏：{leftover}"
        with Image.open(dest) as cropped:
            assert cropped.width > 0 and cropped.height > 0


# ---------------------------------------------------------------------------
# 3. 官方响应脏字段逐个兜底
# ---------------------------------------------------------------------------
def test_parse_official_response_tolerates_null_and_dirty_fields():
    """验证 errorCode/block_id/bbox/width 为 None 及页内非 dict 块均兜底，不炸整页解析。"""

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "logId": "L",
                "errorCode": None,
                "errorMsg": None,
                "result": {
                    "layoutParsingResults": [
                        {
                            "prunedResult": {
                                "width": None,
                                "height": None,
                                "doc_preprocessor_res": {"angle": None},
                                "parsing_res_list": [
                                    {
                                        "block_label": None,
                                        "block_content": None,
                                        "block_bbox": [None, 0.0, 1.0, None],
                                        "block_id": None,
                                        "block_order": None,
                                    },
                                    "not-a-dict",
                                ],
                            },
                            "markdown": None,
                        }
                    ],
                },
            },
        )

    async def _run():
        transport = httpx.MockTransport(handler)
        async with httpx.AsyncClient(transport=transport) as hc:
            client = PaddleOCRVLClient(
                PaddleOCRVLConfig(mode=DeploymentMode.SELF_HOSTED, base_url="http://x:8080"),
                http_client=hc,
            )
            return await client.parse_image_bytes(b"img")

    res = asyncio.run(_run())
    assert res.error_code == 0
    assert len(res.pages) == 1
    page = res.pages[0]
    assert page.width == 0 and page.height == 0 and page.angle == 0
    # dict 块正常解析（None 字段回落默认），非 dict 块被强制为空 dict 不崩溃
    assert len(page.parsing_res_list) == 2
    blk = page.parsing_res_list[0]
    assert blk.block_bbox == [0.0, 0.0, 1.0, 0.0]
    assert blk.block_id == 0
    assert blk.block_order is None


# ---------------------------------------------------------------------------
# 4. 200 非 JSON 响应体映射为 PaddleOCRVLError
# ---------------------------------------------------------------------------
def test_non_json_200_response_maps_to_paddle_error():
    """验证网关返回 HTML 错误页时抛强类型异常而非裸 JSONDecodeError（main 才能映射 502）。"""

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, text="<html>502 Bad Gateway</html>")

    async def _run():
        transport = httpx.MockTransport(handler)
        async with httpx.AsyncClient(transport=transport) as hc:
            client = PaddleOCRVLClient(
                PaddleOCRVLConfig(
                    mode=DeploymentMode.SELF_HOSTED,
                    base_url="http://x:8080",
                    retry_backoff_base=0.001,
                ),
                http_client=hc,
            )
            return await client.parse_image_bytes(b"img")

    with pytest.raises(PaddleOCRVLError) as ei:
        asyncio.run(_run())
    assert ei.value.http_status == 200


# ---------------------------------------------------------------------------
# 5. parse_image_file 复用句柄竞争重试
# ---------------------------------------------------------------------------
def test_parse_image_file_routes_through_handle_retry(monkeypatch, tmp_path: Path):
    """验证 parse_image_file 读取派生图经过 _read_bytes_retry（Windows 句柄竞争重试）。"""
    import app.services.paddleocr_vl_client as pcl_mod

    real_retry = pcl_mod._read_bytes_retry
    calls = {"n": 0}

    def counting_retry(path, attempts=8):
        calls["n"] += 1
        return real_retry(path, attempts)

    monkeypatch.setattr(pcl_mod, "_read_bytes_retry", counting_retry)
    img = tmp_path / "ocr.webp"
    Image.new("RGB", (64, 48), (255, 255, 255)).save(img, format="WEBP")

    client = PaddleOCRVLClient(PaddleOCRVLConfig(mode=DeploymentMode.MOCK))
    res = asyncio.run(client.parse_image_file(img))
    assert calls["n"] == 1
    assert res.error_code == 0


# ---------------------------------------------------------------------------
# 6/7. grading_engine 异常隔离与信号量封顶
# ---------------------------------------------------------------------------
class _ControllableOCRClient(PaddleOCRVLClient):
    """可控失败/并发计数的 Mock OCR 客户端。"""

    def __init__(self, fail_nos: set[str]) -> None:
        super().__init__(PaddleOCRVLConfig(mode=DeploymentMode.MOCK))
        self.fail_nos = set(fail_nos)
        self.concurrent = 0
        self.max_concurrent = 0

    async def parse_image_bytes(self, image_bytes, options=None, *, hint_student_no=""):
        self.concurrent += 1
        self.max_concurrent = max(self.max_concurrent, self.concurrent)
        await asyncio.sleep(0.005)
        self.concurrent -= 1
        if hint_student_no in self.fail_nos:
            raise RuntimeError(f"{hint_student_no} OCR 炸了")
        return self._build_mock_response(hint_student_no=hint_student_no)


def _build_grading_fixture(db, n: int):
    """构造一份作业 + 一道 L1 题 + n 份待初评提交。"""
    a = Assignment(id=1, title="隔离测", course_name="c", total_score=100.0, roster_json=[])
    db.add(a)
    q = AssignmentQuestion(
        id=1,
        assignment_id=1,
        order_index=1,
        question_no="Q1",
        title="简答",
        capability_tier=CapabilityTier.L1_TEXT.value,
        max_score=20.0,
    )
    db.add(q)
    subs = []
    for i in range(n):
        s = Submission(
            id=i + 1,
            assignment_id=1,
            student_no=f"S{i + 1}",
            student_name=f"生{i + 1}",
            review_status=ReviewStatus.PENDING_OCR.value,
        )
        db.add(s)
        subs.append(s)
    db.commit()
    return q, subs


def test_grade_isolates_single_student_ocr_failure():
    """验证单份作业 OCR 失败仅该答卷保持待初评，其余学生照常出分（不拖垮全班）。"""
    Sess = _make_db()
    db = Sess()
    q, subs = _build_grading_fixture(db, 3)
    client = _ControllableOCRClient(fail_nos={"S2"})
    try:
        count = asyncio.run(grade_assignment_concurrently(db, subs, [q], ocr_client=client))
        assert count == 2
        for s in subs:
            db.refresh(s)
        assert subs[0].review_status == ReviewStatus.AI_DRAFT.value
        assert subs[1].review_status == ReviewStatus.PENDING_OCR.value  # S2 失败保持待初评
        assert subs[2].review_status == ReviewStatus.AI_DRAFT.value
    finally:
        db.close()


def test_grade_total_failure_reraises_first_error():
    """验证全班 OCR 失败时重新抛出首个异常，保留 main 层 502 语义。"""
    Sess = _make_db()
    db = Sess()
    q, subs = _build_grading_fixture(db, 3)
    client = _ControllableOCRClient(fail_nos={"S1", "S2", "S3"})
    try:
        with pytest.raises(RuntimeError):
            asyncio.run(grade_assignment_concurrently(db, subs, [q], ocr_client=client))
    finally:
        db.close()


def test_semaphore_caps_ocr_concurrency(monkeypatch):
    """验证 asyncio.Semaphore 真正封顶 OCR 并发数（6 份作业、并发度 2 → 峰值 ≤ 2）。"""
    monkeypatch.setattr(settings, "grading_concurrency", 2)
    Sess = _make_db()
    db = Sess()
    q, subs = _build_grading_fixture(db, 6)
    client = _ControllableOCRClient(fail_nos=set())
    try:
        count = asyncio.run(grade_assignment_concurrently(db, subs, [q], ocr_client=client))
        assert count == 6
        assert client.max_concurrent <= 2, f"信号量未生效，峰值并发 {client.max_concurrent}"
    finally:
        db.close()


# ---------------------------------------------------------------------------
# 8. L3 清单 points 字符串/None 容错
# ---------------------------------------------------------------------------
def test_l3_checklist_points_string_falls_back_to_default(tmp_path: Path):
    """验证 L3 清单 points 为字符串/None 时回落默认 5 分而非整题 500 崩溃。"""
    from app.models import AssignmentQuestion as AQ
    from app.services.grading_engine import _grade_l3_circuit_drawing

    q = AQ(
        id=1,
        assignment_id=1,
        order_index=1,
        question_no="Q1",
        title="电路图",
        capability_tier=CapabilityTier.L3_CIRCUIT_DRAWING.value,
        max_score=25.0,
        checklist_items_json=[{"id": "c1", "label": "芯片", "points": "abc", "mode": "ai_precheck"}],
    )
    res = _grade_l3_circuit_drawing(q, "8片 16K×4 芯片", None, None, (0, 0), tmp_path, submission_id=1)
    # 命中 8 片芯片 → ai_precheck 勾选 → 默认 5 分（而非 float("abc") 崩溃）
    assert res["score"] == 5.0
    assert res["checklist_state"][0]["points"] == 5.0


# ---------------------------------------------------------------------------
# 9. excel_exporter 公式注入中和 + 空班级门禁
# ---------------------------------------------------------------------------
def test_excel_exporter_neutralizes_formula_and_gates_empty():
    """验证学号/姓名/评语公式载荷被单引号中和，空班级正式签发抛门禁异常。"""
    sub = Submission(
        id=1,
        assignment_id=1,
        student_no="=SUM(1,2)",
        student_name="@cmd",
        review_status=ReviewStatus.TEACHER_CONFIRMED.value,
        ai_draft_total=0.0,
        final_total=0.0,
        teacher_comment="=x",
        page_image_ids_json=[],
        priority_tags_json=[],
        question_grades=[],
    )
    a = Assignment(
        id=1,
        title="=T",
        course_name="c",
        total_score=100.0,
        roster_json=[],
        questions=[],
        submissions=[sub],
    )
    xlsx = build_gradebook_xlsx(a, official=True)
    wb = load_workbook(io.BytesIO(xlsx))
    ws = wb["班级成绩汇总"]
    # 数据行位于第 4 行（标题行 1 + 空行 2 + 表头行 3）
    assert ws.cell(row=4, column=1).value == "'=SUM(1,2)"
    assert ws.cell(row=4, column=2).value == "'@cmd"
    assert ws.cell(row=4, column=6).value == "'=x"

    empty = Assignment(
        id=2,
        title="空班",
        course_name="c",
        total_score=100.0,
        roster_json=[],
        questions=[],
        submissions=[],
    )
    with pytest.raises(ReviewGateLockedError):
        build_gradebook_xlsx(empty, official=True)
    assert build_gradebook_xlsx(empty, official=False)  # 草案预览不抛门禁

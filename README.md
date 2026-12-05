# 阅卷助手 SmartGrader

面向《计算机组成原理》（408）等高校计算机专业课的手写主观大题 AI 辅助批改与 **100% 强制人工复核** 工作台。

## 核心设计原则

1. **100% 强制人工复核（不可省略）**：AI 仅产出初评草案、验算定位与预检结果，全班已交作业必须全部经教师点击确认终审（`teacher_confirmed`）后才解锁正式成绩签发；系统不提供任何自动通过或按置信度跳过复核的开关。
2. **一题一标（标准参考图 + AI 反推文字核查清单）**：每道题独立配置能力分级（L1/L2/L3）、标准参考图、细分采分点与专属容错开关。
3. **诚实的 L1 / L2 / L3 能力分级**：
   - **L1（简答 / 图文结构框计算）**：相关性前置门禁 + 对比维度矩阵；Cache 三格地址结构框读数与算式融合，支持图框独立采分开关与脏位连带容错。
   - **L2（二进制竖式计算）**：飞桨 `PaddleOCR-VL-1.6` 逐行抄录 + Python 确定性代码逐位验算（原码一位乘、补码一位乘 Booth、原码恢复余数/加减交替除、Cache 位宽），杜绝大模型心算二进制幻觉，并支持逐步连带容错。
   - **L3（手绘复杂电路/画图题）**：`PP-DocLayoutV3` 裁切手绘图与器件预检 + 复核台「标准参考图 vs 学生手绘图」并排对照 + 5 项核查清单 3 秒打勾快批。
4. **飞桨 PaddleOCR-VL 官方 API 接入**：严格遵循百度飞桨 `PaddleOCR-VL`（v1.6 / v1.8）官方 `POST /layout-parsing` 协议，支持自建 `FastAPI → Triton → vLLM/FastDeploy` 容器部署与百度 AI Studio 托管服务无缝切换。
5. **大图视觉无损瘦身与极速读取**：上传前自动 EXIF 旋正并转为长边 ≤ `2560px` 的 WebP Q92（体积直降 85%+，SHA-256 秒传）；后端采用 `pyvips` 流式派生 `archive` / `ocr` / `preview` / `thumb` 四级图，复核台支持 `Prefetch N+2` 瞬切与模糊局部 ROI 原分辨率重裁。

## 技术栈

- **前端**：React 18/19 + TypeScript + Vite + Tailwind CSS
- **后端**：Python 3.11+ + FastAPI + Pydantic v2 + SQLAlchemy 2.0 + SQLite/PostgreSQL + `pyvips` + `openpyxl`
- **OCR 产线**：百度飞桨 `PaddleOCR-VL-1.6`（`POST /layout-parsing`）
- **语义判分大模型**：OpenAI 兼容协议（DeepSeek-Reasoner / Qwen-Max / 本地 Ollama / vLLM）

## 快速启动

```bash
# 1. 后端启动
cd backend
python3 -m venv .venv && source .venv/bin/activate
pip install -r requirements.txt
uvicorn app.main:app --reload --port 8000

# 2. 运行全套后端单元测试
pytest -v

# 3. 前端启动
cd frontend
npm install && npm run dev
```

## 开源协议

MIT License

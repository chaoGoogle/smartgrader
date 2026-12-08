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
- **语义判分大模型**：OpenAI 兼容协议（默认本地 LM Studio `mmpro`；亦支持 DeepSeek / Qwen / Ollama / vLLM）

## 快速启动

> **免登录**：首开自动建立「默认教师」访客会话（`POST /api/auth/guest` 幂等），无需注册/登录即可直接使用；多教师隔离仍走注册/登录 API。
>
> **一键启动**：仓库根执行 `.\start-dev.cmd`（或 `.\start-dev.ps1`）——自动补齐 venv / backend/.env / node_modules，双窗口拉起后端 :8000 与前端 :5173 并等待就绪；停止 `.\start-dev.ps1 -Stop`。

> **Windows 备注**：若 `python` 不在 PATH 请用 `py`；测试必须写 `python -m pytest`（裸跑 `pytest` 会因找不到 `app` 包而失败）；`pyvips` 需要系统 `libvips-42.dll`，缺失时自动降级 Pillow 路径，功能不受影响（仅派生图速度较慢）。
>
> **语义大模型**：默认离线 Mock；实接本地 LM Studio 时在 `backend/.env` 设 `LLM_MOCK_MODE=false`（接口 `http://localhost:1234/v1`、模型键 `mmpro`），可用 `POST /api/settings/test-llm` 探测连通性。

```bash
# 0. 可选：复制配置模板（不建 .env 则全用默认值，OCR/LLM 走 Mock 模式离线可跑）
#    本地 uvicorn 从 backend/ 启动时读 backend/.env；docker compose 读仓库根 .env
Copy-Item .env.example backend\.env    # PowerShell
# cp .env.example backend/.env          # Linux / macOS / Git Bash

# 1. 后端启动（backend/ 下）
python -m venv .venv
.venv\Scripts\Activate.ps1             # PowerShell；Linux/macOS/Git Bash 用 source .venv/bin/activate
python -m pip install -r requirements.txt
python -m uvicorn app.main:app --reload --port 8000

# 2. 运行全套后端单元测试（backend/ 下，105 个用例约 35s）
python -m pytest -q

# 3. 前端测试与启动（frontend/ 下）
npm install
npm run test                           # Vitest 单元/组件测试（jsdom，44 个用例）
npm run test:e2e                       # Playwright 全栈 E2E（7 个 spec，自动拉起 uvicorn + vite）
npm run dev                            # http://localhost:5173，/api 代理到 127.0.0.1:8000
```

## 开源协议

MIT License

# SmartGrader 阅卷工作台

面向高校计算机专业课（如《计算机组成原理》408）手写主观大题的 AI 辅助批改与人工复核工作台。

## 核心工作流

1. **任务总览**：新建、编辑或删除作业任务，查看全班提交与复核进度，并支持一键导入 408 示例任务骨架。
2. **题目与评分标准**：按题配置题号、满分、题型分级（L1 简答/图框、L2 二进制竖式、L3 电路画图）、自定义评分说明、采分核查清单；支持上传标准参考图反推清单草案。
3. **收图与初评**：拖拽或选择学生答卷图片（前端 EXIF 旋正与 WebP 压缩、SHA-256 去重；后端 `pyvips` 流式派生 `archive` / `ocr` / `preview` / `thumb` 四级图），支持整班并发 OCR 转写与分级初评。
   - **L1（简答 / 图框计算）**：相关性校验 + 语义大模型精修（支持题目级 `custom_prompt`）+ Cache 位宽与地址框验算。
   - **L2（二进制竖式计算）**：OCR 逐行转写 + Python 确定性代码逐位验算（原码一位乘、Booth 补码一位乘、原码恢复余数除、Cache 直接映射），避免大模型心算出错。
   - **L3（手绘电路 / 画图题）**：版面裁切手绘图与器件预检，复核台支持标准参考图与学生手绘图双图对照打勾快批。
4. **人工复核**：三栏独立滚动工作台（学生队列 / 多页缩放看图与 OCR 原文切换 / 逐题调分与评语）。所有已提交答卷均须经教师点击确认终审（`teacher_confirmed`），系统不提供跳过复核的自动通过开关。
5. **学情与导出**：查看班级均分、各题得分率与学生成绩明细表；全班终审完成后解锁正式 Excel（`.xlsx`）成绩表导出（未终审完仅可导出草稿）。
6. **引擎设置**：配置 OCR 转写服务（`POST /layout-parsing` 协议，支持自建服务或托管服务）与 OpenAI 兼容语义大模型（默认本地 LM Studio `http://localhost:1234/v1`、模型 `mmpro`），支持连通性探测与离线 Mock 模式。

## 目录结构

```text
smartgrader/
├── backend/
│   ├── app/
│   │   ├── main.py              # FastAPI 路由、鉴权挂载、静态托管与 CRUD 端点
│   │   ├── models.py / schemas.py / config.py / auth.py / security.py / database.py
│   │   ├── services/            # grading_engine / image_pipeline / paddleocr_vl_client / llm_client / excel_exporter
│   │   └── verifiers/           # sign_mag_mul / booth_mul / restoring_div / cache_direct_map / router
│   └── tests/                   # 后端 pytest 套件（110 个用例）
├── frontend/
│   ├── src/
│   │   ├── App.tsx              # 工作台外壳与全局状态调度
│   │   ├── types.ts             # 共享页面/题型常量与类型
│   │   ├── api/client.ts        # REST API 封装
│   │   ├── components/          # Sidebar / Header / EmptyState
│   │   ├── pages/               # OverviewPage / RubricPage / UploadPage / ReviewPage / AnalyticsPage / SettingsPage
│   │   ├── hooks/               # usePrefetchNext
│   │   └── utils/               # imageSlimmer（浏览器端 EXIF 旋正与 WebP 压缩）
│   ├── scripts/run-vitest.mjs   # Windows 盘符大小写规范化启动包装
│   └── e2e/                     # Playwright 全栈 E2E 用例
├── start-dev.cmd / start-dev.ps1
├── Dockerfile / docker-compose.yml
└── .env.example
```

## 技术栈

- **前端**：React 18 + TypeScript + Vite 6 + Tailwind CSS 3 + Vitest + Playwright
- **后端**：Python 3.11+ + FastAPI + Pydantic v2 + SQLAlchemy 2.0 + SQLite / PostgreSQL + `pyvips` + `openpyxl`
- **OCR 服务**：支持兼容 `POST /layout-parsing` 协议的 OCR 转写服务，以及本地 OpenAI 兼容多模态模型（地址以 `/v1` 结尾时自动走单图防 OOM 逐行转写模式，含离线 Mock 模式）
- **语义大模型**：OpenAI 兼容 `/chat/completions` 协议（默认本地 LM Studio `mmpro`，支持 DeepSeek / Qwen / Ollama / vLLM 及离线 Mock 模式）

## 快速启动

> **免登录访客会话**：首开前端自动调用 `POST /api/auth/guest` 幂等建立默认教师会话，无需手动注册/登录即可使用；多教师租户隔离仍通过注册/登录 API 支持。
>
> **一键启动（Windows）**：在仓库根目录执行 `.\start-dev.cmd`（或 `.\start-dev.ps1`），脚本会自动补齐 `.venv` / `backend/.env` / `node_modules`，拉起后端 `:8000` 与前端 `:5173`；停止执行 `.\start-dev.ps1 -Stop`。
>
> **Windows 环境提示**：若 `python` 不在 PATH 请改用 `py`；后端测试请使用 `python -m pytest`；缺失 `libvips-42.dll` 时图像处理会自动降级到 Pillow 路径，功能不受影响。
>
> **接入真实大模型**：默认 `LLM_MOCK_MODE=true` 离线可跑；实接本地 LM Studio 时在 `backend/.env` 设 `LLM_MOCK_MODE=false`（或直接在前端「引擎设置」页修改并点击「测试大模型连通性」）。

```bash
# 0. 可选：复制配置模板（不建 .env 时默认走离线 Mock 模式）
#    本地 uvicorn 从 backend/ 启动时读 backend/.env；docker compose 读仓库根 .env
Copy-Item .env.example backend\.env    # PowerShell
# cp .env.example backend/.env          # Linux / macOS / Git Bash

# 1. 启动后端（backend/ 下）
python -m venv .venv
.venv\Scripts\Activate.ps1             # PowerShell；Linux/macOS 用 source .venv/bin/activate
python -m pip install -r requirements.txt
python -m uvicorn app.main:app --reload --port 8000

# 2. 运行后端测试（backend/ 下，110 个用例）
python -m pytest -q

# 3. 前端测试、构建与启动（frontend/ 下）
npm install
npm run test                           # Vitest 单元/组件测试（45 个用例）
npm run build                          # TypeScript 类型检查 + Vite 生产构建
npm run test:e2e                       # Playwright 全栈 E2E（7 个 spec，自动拉起前后端）
npm run dev                            # http://localhost:5173（/api 代理到 127.0.0.1:8000）
```

## Docker 部署

```bash
docker compose up --build -d
# 可选：同时启动 OCR GPU 容器（需 NVIDIA GPU）
docker compose --profile paddle-gpu up -d
```

## 开源协议

MIT License

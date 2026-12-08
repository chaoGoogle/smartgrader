# AGENTS.md — SmartGrader 阅卷工作台

面向《计算机组成原理》(408) 等专业课手写主观题的 AI 辅助批改与人工复核工作台。
双包仓库：`backend/`（FastAPI）+ `frontend/`（React 18 + TS + Vite 6 + Tailwind 3）。

## 常用命令（Windows / PowerShell 实测）

> 本机没有 `python`/`python3`，只有 `py`（Python 3.12）；PowerShell 不支持 `&&`，用 `;` 分隔。

```bash
# 一键启动 / 停止（仓库根；ps1 存为 UTF-8 BOM，PS 5.1 才读得动中文）
.\start-dev.cmd              # 补齐 venv/.env/node_modules 后双窗口拉 8000+5173 并等就绪；-NoBrowser 不开浏览器
.\start-dev.ps1 -Stop        # 停止前后端

# 后端环境（backend/ 下）
py -m venv .venv
.venv\Scripts\python -m pip install -r requirements.txt

# 启动后端（backend/ 下，读 CWD 的 .env）
.venv\Scripts\python -m uvicorn app.main:app --reload --port 8000

# 测试（必须在 backend/ 下，且必须用 python -m pytest）
.venv\Scripts\python -m pytest -q                           # 全套 110 个，约 32s
.venv\Scripts\python -m pytest tests/test_verifiers.py -q   # 单文件
.venv\Scripts\python -m pytest -k crud                      # 按关键字
# 裸跑 pytest 会报 ModuleNotFoundError: No module named 'app'

# 前端（frontend/ 下）
npm install
npm run dev      # 5173 端口，/api 代理到 127.0.0.1:8000
npm run test     # Vitest 单元/组件测试（45 个用例，经 scripts/run-vitest.mjs 规范化盘符）
npm run test:e2e # Playwright 全栈 E2E（webServer 自动拉起 uvicorn + vite，7 个 spec）
npm run build    # = tsc && vite build，tsc 即类型门禁；无 lint/format 配置

# Docker：单容器承载 FastAPI + 预构建前端，数据卷 ./data
docker compose up --build -d
docker compose --profile paddle-gpu up -d   # 可选：OCR 转写服务 GPU 容器（需 NVIDIA）
```

## 配置与环境坑

- `app/config.py` 用 pydantic-settings，`env_file=".env"` 按**进程 CWD** 解析：从 `backend/` 启动读 `backend/.env`，模板在仓库根 `.env.example`。
- `PADDLEOCR_VL_MOCK_MODE` / `LLM_MOCK_MODE` 默认 `true`：无 GPU、无 LLM key 也能离线跑通全流程与测试。
- 语义大模型默认本地 LM Studio：`http://localhost:1234/v1` + 模型键 `mmpro`；实接在 `backend/.env` 设 `LLM_MOCK_MODE=false` 或在前端「引擎设置」页修改保存；`POST /api/settings/test-llm` 探测连通；运行时改动经 `PUT /api/settings` 持久化到 `SystemSetting`。
- 默认 SQLite `./data/smartgrader.db` + 存储 `./data/storage`（相对 CWD）；生产用 `SMARTGRADER_DATABASE_URL` 切 PostgreSQL。
- `pyvips`：Windows 由 `pyvips-binary` 提供，缺失或遇到不识别格式（如 BMP）经 `_save_variant_auto` 逐图降级 Pillow，两引擎路径均需通过测试。
- `JWT_SECRET_KEY` 留空时每次进程生成随机密钥（重启即全体掉登录）；持久会话必须显式配置。
- **免登录访客会话**：`POST /api/auth/guest` 幂等创建/复用 `teacher`（默认教师, admin）并下发 Cookie；前端 bootstrap 与 401 过期均静默重建；`register`/`login` 路由保留供多教师 API 与后端隔离测试使用。
- **人工复核硬约束**：`settings.mandatory_human_review_locked` 恒为 `True`，全员 `teacher_confirmed` 后才允许导出正式成绩册。
- **Windows Vitest 盘符坑**：Vitest 4 在 Windows 下若 `cwd` 为小写盘符（如 `f:\...`），ESM 模块路径会解析为大写 `F:/` 导致双实例报错；`frontend/scripts/run-vitest.mjs` 先用 `fs.realpathSync.native(process.cwd())` 规范化盘符后再启动 Vitest，`npm run test` 已默认走此脚本。

## 架构要点

- `backend/app/main.py`：FastAPI 主入口，承载全部 29 个 HTTP 路由（含任务/题目/提交的 `PATCH`/`DELETE` 完整 CRUD、OCR/LLM 连通性测试、422 清洗中间件与生产模式 `frontend/dist` 静态托管）。
  - `POST /api/assignments/seed-408-demo` 仅生成 408 示例任务骨架（4 道预置题，**不含假学生提交**）；后端测试如需预填充提交，调用 `tests/conftest.py` 中的 `seed_shell_submissions(client, aid)`。
- `backend/app/services/`：
  - `grading_engine.py`：整班有界并发初评（`grade_assignment_concurrently`）+ 标准图反推；L1 简答分支会把非空 `question.custom_prompt` 传入 `_refine_l1_text_with_llm`。
  - `image_pipeline.py`：EXIF 旋正 → WebP 压缩 → `archive`/`ocr`/`preview`/`thumb` 四级派生图（2560/2048/1280/320）；并发写入必须保留唯一 tmp + `_atomic_replace` 与 `_read_bytes_retry`（防止 Windows 并发 `Errno 13 / WinError 5`）。
  - `paddleocr_vl_client.py`：`POST /layout-parsing` 与 OpenAI 兼容多模态 OCR（`DeploymentMode.OPENAI_VISION`，地址以 `/v1` 或 `/chat/completions` 结尾时自动启用，EXIF 旋正 + 1536px 缩放 + 并发=1 防 OOM + 纯文本/Markdown 逐行提示词）异步客户端（支持 `mock` / `self_hosted` / `ai_studio` / `openai_vision`）。
  - `llm_client.py`：OpenAI 兼容语义客户端（`MOCK` / `LOCAL` 双模式）；`conftest.py` autouse 将 `llm_mock_mode` 钉为 `True` 保套件离线。
  - `excel_exporter.py`：成绩册 `.xlsx` 导出，未全员终审时导出正式版抛 `ReviewGateLockedError`。
- `backend/app/verifiers/`：确定性验算插件（原码一位乘 / Booth 补码乘 / 恢复余数除 / Cache 直接映射），经 `router.py` 按 `verifier_plugin` 分发。
- **前端模块化结构**（无路由库，状态路由在 `src/App.tsx`）：
  - `src/App.tsx`：工作台外壳（访客会话引导、任务/队列/学情/配置状态与刷新）。
  - `src/types.ts`：页面 ID、题型枚举标签等共享类型常量。
  - `src/api/client.ts`：全部 REST 封装（含任务/题目/提交 CRUD 与 `testLlmConnection`）。
  - `src/components/`：`Sidebar.tsx`（可折叠导航）、`Header.tsx`（页面标题 + 全局任务切换器）、`EmptyState.tsx`。
  - `src/pages/`：`OverviewPage.tsx`（KPI + 新建任务弹窗 + 任务表）、`RubricPage.tsx`（题目与清单增删改 + 参考图反推）、`UploadPage.tsx`（拖拽收图 + 缺交快速填充 + 批量初评）、`ReviewPage.tsx`（全宽独立滚动三栏复核台 + 多页/缩放看图 + L2 验算表 + 条件显示 L3 双图快批）、`AnalyticsPage.tsx`（均分/进度/分题与学生明细/导出）、`SettingsPage.tsx`（OCR 与大模型双卡片配置及连通性测试）。
  - `src/utils/imageSlimmer.ts`：浏览器端上传前 EXIF 旋正与 WebP 瘦身。
  - `src/hooks/usePrefetchNext.ts`：复核台下一份答卷预览预取。

## 约定

- 注释、docstring、提交信息均为中文；commit 格式 `feat|fix(scope): 中文描述`。
- 测试文件：后端含核心功能测试与历轮加固回归测试（`test_round4/6/7/8/9/10/11/13_*` 及 `test_crud_endpoints.py`），`conftest.py` 每用例自动重置限流器并钉死 LLM Mock；前端单测 `src/**/*.test.{ts,tsx}`（Vitest + RTL + jsdom，`src/test/setup.ts` 含 canvas 桩），E2E 为 `e2e/NN-名称.spec.ts`。
- git：origin = `https://github.com/chaoGoogle/smartgrader.git`，主分支 `main`。
- CI：`.github/workflows/ci.yml` 在 push/PR 到 `main` 时自动运行后端 pytest、前端 `npm ci && npm run test && npm run build` 与 Playwright E2E job。

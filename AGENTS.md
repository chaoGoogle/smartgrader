# AGENTS.md — SmartGrader 阅卷助手

面向《计算机组成原理》(408) 手写主观题 AI 辅助批改 + 100% 强制人工复核工作台。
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
.venv\Scripts\python -m pytest -q                    # 全套 105 个，约 35s
.venv\Scripts\python -m pytest tests/test_verifiers.py -q   # 单文件
.venv\Scripts\python -m pytest -k round8            # 按关键字
# 裸跑 pytest 会报 ModuleNotFoundError: No module named 'app'（README 已修正为 python -m pytest）

# 前端（frontend/ 下；本 clone 已 npm install，重新 clone 后需先装）
npm install
npm run dev      # 5173 端口，/api 代理到 127.0.0.1:8000
npm run test     # Vitest 单元/组件测试（jsdom，src/**/*.test.{ts,tsx}）
npm run test:e2e # Playwright 全栈 E2E（webServer 自动拉起 uvicorn + vite，e2e/NN-名称.spec.ts）
npm run build    # = tsc && vite build，tsc 即类型门禁；无 lint/format 配置

# Docker：单容器承载 FastAPI + 预构建前端，数据卷 ./data
docker compose up --build -d
docker compose --profile paddle-gpu up -d   # 可选：飞桨 OCR GPU 容器（需 NVIDIA）
```

## 配置与环境坑

- `app/config.py` 用 pydantic-settings，`env_file=".env"` 按**进程 CWD** 解析：从 `backend/` 启动读 `backend/.env`，模板在仓库根 `.env.example`（根目录没有 .env，需自建或复制）。
- `PADDLEOCR_VL_MOCK_MODE` / `LLM_MOCK_MODE` 默认 `true`：无 GPU、无 LLM key 也能离线跑通全流程与测试。
- 语义大模型默认本地 LM Studio：`http://localhost:1234/v1` + 模型键 `mmpro`（config.py 默认值）；实接在 `backend/.env` 设 `LLM_MOCK_MODE=false`；`POST /api/settings/test-llm` 探测连通；运行时改动经 `PUT /api/settings` 持久化到 SystemSetting。
- 默认 SQLite `./data/smartgrader.db` + 存储 `./data/storage`（均 gitignore，相对 CWD）；生产用 `SMARTGRADER_DATABASE_URL` 切 PostgreSQL。
- `pyvips`：Windows 由 `pyvips-binary`（requirements 平台标记）提供，本机 `HAS_PYVIPS=True`；libvips 不识别的格式（如 BMP，缺 ImageMagick）经 `_save_variant_auto` 逐图降级 Pillow，测试两引擎下都须通过。
- `JWT_SECRET_KEY` 留空时每次进程生成随机密钥（重启即全体掉登录）；持久会话必须显式配置。
- **免登录访客会话**：`POST /api/auth/guest` 幂等创建/复用 `teacher`（默认教师, admin）并下发 Cookie；前端 bootstrap 与 401 过期均静默重建，UI 无登录/注册卡与退出按钮；register/login 路由保留供多教师 API 与 e2e helpers 使用。
- 100% 人工复核是**硬约束**：`settings.mandatory_human_review_locked` 恒为 True，没有开关，别去找配置项。

## 架构要点

- `backend/app/main.py` 是单体入口（981 行）：全部路由、中间件、422 序列化清洗、静态挂载都在此文件，改 API 先读它；生产模式下它把 `frontend/dist` 挂在 `/`（`StaticFiles(html=True)`），前后端同进程。
- `backend/app/services/`：`grading_engine`（整班并发初评 + 标准图 LLM 反推）、`image_pipeline`（上传 EXIF 旋正 → WebP 瘦身 → archive/ocr/preview/thumb 四级派生图，长边 2560/2048/1280/320）、`paddleocr_vl_client`（飞桨 `POST /layout-parsing` 协议）、`excel_exporter`（成绩册 xlsx，未终审全确认时抛 `ReviewGateLockedError`）。
- `backend/app/verifiers/`：确定性二进制验算插件（原码一位乘 / Booth 补码乘 / 恢复余数除 / Cache 直接映射），经 `router.py` 按题目 `verifier_plugin` 字段分发——L2 验算不走大模型心算。
- 能力分级 L1/L2/L3 对应简答图文 / 二进制竖式 / 手绘电路题，见 `models.py` 的 `CapabilityTier`。
- 前端无路由库、无组件目录：整个工作台是单个 `src/App.tsx`（~60KB），`src/api/client.ts` 封装全部 REST 调用；`utils/imageSlimmer.ts` 在浏览器端做上传前 WebP 瘦身。
- `image_pipeline` 并发不变量：同 sha 上传写同一 `assets/<sha>/` 目录，派生图必须唯一 tmp 名 + `os.replace` 原子落盘（`_atomic_replace`），读 archive 带句柄竞争重试（`_read_bytes_retry`）——Windows 并发 replace/open 会瞬时 Errno 13 / WinError 5，重试勿删。
- `services/llm_client.py`：OpenAI 兼容语义客户端（MOCK/LOCAL 双模式，镜像 Paddle 客户端的注入形态与 health_check）；`_refine_l1_text_with_llm` 对 L1_TEXT 基准做语义精修，`LLMError` 降级为基准 + 置顶复核——仅 L1 简答分支消费；conftest autouse 把 `llm_mock_mode` 钉 True，全套测试离线。

## 约定

- 注释、docstring、提交信息均为中文；commit 格式 `feat|fix(scope): 中文描述`（scope 如 verifiers/security/frontend/api/auth）。
- 测试文件按加固轮次命名（`test_round4/6/7/8/9/10/11_*`）；前端单测 `src/**/*.test.{ts,tsx}`（Vitest + RTL + jsdom，`src/test/setup.ts` 有 canvas 桩）、E2E `e2e/NN-名称.spec.ts`（Playwright，`e2e/helpers.ts` 有登录/导航助手，fixtures 用 `make-sample-png.mjs` 生成）；`conftest.py` 有 autouse fixture 每用例重置限流器，测试顺序无关。
- git：origin = `https://github.com/chaoGoogle/smartgrader.git`，主分支 `main`；本仓库由 `smartgrader_v2_2_git.bundle` 克隆而来（bundle 不在机器上时克隆会失败）。
- CI：`.github/workflows/ci.yml` 在 push/PR 到 main 时自动跑后端 pytest（ubuntu + libvips42 + Python 3.12）、前端 `npm ci && npm run test && npm run build`（Vitest + tsc 门禁）与独立 e2e job（Playwright chromium + 系统 python3 起全栈）；推送后 CI 红即有问题。

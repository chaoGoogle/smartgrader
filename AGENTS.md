# AGENTS.md — SmartGrader 阅卷工作台

面向《计算机组成原理》(408) 等专业课手写主观题的 AI 辅助批改与人工复核工作台。
双包仓库：`backend/`（**纯 Go，`CGO_ENABLED=0`**）+ `frontend/`（React 18 + TS + Vite 6 + Tailwind 3）。

## 常用命令（Windows / PowerShell 实测）

> PowerShell 5.1 不支持 `&&`，用 `;` 分隔；若 `C:` 盘剩余空间紧张，可设置 `$env:GOMODCACHE` / `$env:GOCACHE` / `$env:GOTMPDIR` 到大空间磁盘（如 `F:\ocr\.gocache`）。

```bash
# 一键启动 / 停止（仓库根；ps1 存为 UTF-8 BOM，PS 5.1 才读得动中文）
.\start-dev.cmd              # 自动编译 smartgrader-server.exe、补齐 .env/node_modules 后拉起 8000+5173；-NoBrowser 不开浏览器
.\start-dev.ps1 -Stop        # 停止前后端

# Go 后端（backend/ 下，纯 Go CGO_ENABLED=0）
go vet ./...
go test -v ./...
go build -o smartgrader-server.exe ./cmd/server
.\smartgrader-server.exe     # 默认监听 :8000，读 CWD 的 .env

# 前端（frontend/ 下）
npm install
npm run dev      # 5173 端口，/api 代理到 127.0.0.1:8000
npm run test     # Vitest 单元/组件测试（45 个用例，经 scripts/run-vitest.mjs 规范化盘符）
npm run test:e2e # Playwright 全栈 E2E（webServer 自动拉起 Go 后端 + vite，7 个 spec）
npm run build    # = tsc && vite build，tsc 即类型门禁

# Docker：多阶段编译 Go 静态二进制 + 前端静态产物，运行于 alpine:3.21
docker compose up --build -d
docker compose --profile paddle-gpu up -d   # 可选：OCR 转写服务 GPU 容器（需 NVIDIA）
```

## 配置与环境坑

- `internal/config/config.go` 通过 `godotenv` 读进程 CWD 下的 `.env`（不存在则全走环境变量默认值），模板在仓库根 `.env.example`。
- `PADDLEOCR_VL_MOCK_MODE` / `LLM_MOCK_MODE` 默认 `true`：无 GPU / 无本地推理框架也能离线跑通全流程与测试。
- **本地加速框架直连（防 OOM）**：在「引擎设置」页将 OCR 地址设为 `http://localhost:1234/v1`（或任意以 `/v1` / `/chat/completions` 结尾的 OpenAI 兼容多模态端点）并关闭 Mock 时，`ocr_client` 自动启用 `DeploymentMode.OPENAI_VISION`：EXIF 旋正 + 长边缩放至 `1536px` JPEG Q88、单图无历史上下文、强制纯文本/Markdown 逐行提示词，`grading_engine` 自动将并发压为 `1`（逐张顺序推理，避免显存 OOM）。
- 默认 SQLite `./data/smartgrader.db`（`modernc.org/sqlite` 纯 Go 驱动，WAL + `foreign_keys=ON` + `MaxOpenConns(1)`）+ 存储 `./data/storage`。
- `JWT_SECRET_KEY` 留空时每次进程生成随机 32 字节密钥（重启即掉登录）；持久会话必须显式配置。
- **免登录访客会话**：`POST /api/auth/guest` 幂等创建/复用 `teacher`（默认教师, admin）并下发 `HttpOnly` Cookie；前端 bootstrap 与 401 过期静默重建；`register`/`login`/`logout` 路由保留供多教师隔离与测试使用。
- **人工复核硬约束**：`mandatory_human_review_locked` 恒为 `true`，全员 `teacher_confirmed` 后才解锁正式 Excel 成绩表导出（未终审完返回 409）。
- **Windows Vitest 盘符坑**：Vitest 4 在 Windows 下若 `cwd` 为小写盘符（如 `f:\...`），ESM 模块路径解析大小写不一致会报错；`frontend/scripts/run-vitest.mjs` 先调用 `fs.realpathSync.native(process.cwd())` 规范化盘符后再启动 Vitest。

## 架构要点

- **`backend/cmd/server/main.go` + `backend/internal/`**（零 Python 依赖）：
  - `internal/config`：环境变量与 `.env` 解析。
  - `internal/security`：SSRF 校验（放行 `localhost`/LAN、拦截云元数据与混淆 IP）、密钥脱敏、图像魔数校验、路径越界检查与 Excel 单元格防注入。
  - `internal/model`：与前端 `client.ts` 一一对应的 Go 结构体与枚举常量。
  - `internal/db`：`modernc.org/sqlite` 连接与 7 表自动迁移（含 `ON DELETE CASCADE`）。
  - `internal/auth`：bcrypt 密码哈希、HS256 JWT Cookie/Bearer 提取、滑动窗口限流器。
  - `internal/verifiers`：4 个确定性 408 验算插件（`sign_mag_mul` / `booth_mul` / `restoring_div` / `cache_direct_map`）+ `router.go` 分发。
  - `internal/service`：`image_pipeline.go`（纯 Go EXIF 旋正、四级派生图与 SHA-256 去重、原子重命名 + Windows 重试、L3 ROI 裁切）、`ocr_client.go`（`mock`/`self_hosted`/`ai_studio`/`openai_vision`）、`llm_client.go`（OpenAI 兼容 L1 语义精修 + `custom_prompt` 透传）、`grading_engine.go`（有界并发初评）、`excel_exporter.go`（`excelize/v2` 双 Sheet 导出与终审门禁）。
  - `internal/server`：Go 1.22+ `http.ServeMux` 全量 29+ 路由（含任务/题目/提交 CRUD、删除题目自动重算提交总分、ETag/304 图像缓存、静态 SPA 托管）。
    - `POST /api/assignments/seed-408-demo` 仅生成 408 示例任务骨架（4 道预置题，**不含假学生提交**）。
- **前端模块化结构**（状态路由在 `src/App.tsx`）：
  - `src/App.tsx`、`src/types.ts`、`src/api/client.ts`
  - `src/components/`：`Sidebar.tsx`、`Header.tsx`、`EmptyState.tsx`
  - `src/pages/`：`OverviewPage.tsx`、`RubricPage.tsx`、`UploadPage.tsx`、`ReviewPage.tsx`、`AnalyticsPage.tsx`、`SettingsPage.tsx`
  - `src/utils/imageSlimmer.ts`、`src/hooks/usePrefetchNext.ts`

## 约定

- 注释、提交信息均为中文；commit 格式 `feat|fix|refactor(scope): 中文描述`。
- 测试：后端 `go test -v ./...` 覆盖全部核心包与端到端 HTTP 路由；前端单测 `src/**/*.test.{ts,tsx}`（Vitest + RTL），E2E `e2e/NN-名称.spec.ts`（Playwright）。
- git：origin = `https://github.com/chaoGoogle/smartgrader.git`，主分支 `main`。
- CI：`.github/workflows/ci.yml` 在 push/PR 到 `main` 时自动运行 Go `go vet`/`go test`/`go build`、前端 `npm ci && npm run test && npm run build` 与 Playwright 全栈 E2E job。

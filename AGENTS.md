# AGENTS.md — 计算机组成与结构作业批改系统（SmartGrader）

面向《计算机组成与结构》(408) 手写主观题的 AI 辅助批改与人工复核工作台。
双包仓库：`backend/`（**纯 Go，`CGO_ENABLED=0`**）+ `frontend/`（React 18 + TS + Vite 6 + Tailwind 3 + **Ant Design 5**）。

## 常用命令（Windows / PowerShell 实测）

> PowerShell 5.1 不支持 `&&`，用 `;` 分隔；若 `C:` 盘剩余空间紧张，可设置 `$env:GOMODCACHE` / `$env:GOCACHE` / `$env:GOTMPDIR` 到大空间磁盘（如 `F:\ocr\.gocache`）。

```bash
# 一键启动 / 停止 / 打包（仓库根）
.\start-dev.bat              # 自动编译 smartgrader-server.exe、补齐 .env/node_modules 后拉起 8000+5173；--no-browser 不开浏览器
.\start-dev.bat stop         # 停止前后端
.\build-exe.bat              # 纯 bat 一键打包前后端一体单文件 release\SmartGrader.exe（传 --no-pause 免暂停）

# Go 后端（backend/ 下，纯 Go CGO_ENABLED=0）
go vet ./...
go test -v ./...
go build -o smartgrader-server.exe ./cmd/server
.\smartgrader-server.exe     # 默认监听 :8000，读 CWD 的 .env

# 前端（frontend/ 下）
npm install
npm run dev      # 5173 端口，/api 代理到 127.0.0.1:8000
npm run test     # Vitest 单元/组件测试（45 个用例，经 scripts/run-vitest.mjs 规范化盘符）
npm run test:e2e # Playwright 全栈 E2E（webServer 自动拉起 Go 后端 + vite，9 个 spec）
npm run build    # = tsc && vite build，tsc 即类型门禁
```

## 配置与环境坑

- `internal/config/config.go` 通过 `godotenv` 读进程 CWD 下的 `.env`（不存在则全走环境变量默认值），模板在仓库根 `.env.example`。
- OCR 与 LLM 共用同一本地多模态端点（配置 `LLM_*`；OCR 直连 OpenAI 兼容 `/chat/completions`，转写系统提示词在设置页「OCR 转写系统提示词」配置，留空用内置默认）。无 Mock 开关：端点不可达时 OCR 回罐头转写、LLM 语义精修降级基准，批改管线保持存活。
- **本地加速框架直连（防 OOM）**：`ocr_client` 恒走 `OPENAI_VISION`：EXIF 旋正 + 长边缩放至 `1536px` JPEG Q88、单图无历史上下文、强制纯文本/Markdown 逐行提示词，`grading_engine` 自动将并发压为 `1`（逐张顺序推理，避免显存 OOM）。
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
  - `internal/service`：`image_pipeline.go`（纯 Go EXIF 旋正、四级派生图与 SHA-256 去重、原子重命名 + Windows 重试、L3 ROI 裁切）、`ocr_client.go`（`openai_vision`，直连 LM Studio `mbocr` 等 OpenAI 兼容多模态端点）、`llm_client.go`（OpenAI 兼容 L1 语义精修 + `custom_prompt`/采分清单透传逐项判断，返回命中/漏掉维度；`AnalyzeChecklist` 多模态一键推导采分核查清单：分值归一到满分、mode 校验、预置兜底）、`grading_engine.go`（有界并发初评 + 逐题按题号切段 + L1 按题目采分清单逐项严谨计分）、`score_points.go`（`l1DimensionsFor` 题目采分清单驱动维度：label+desc 关键词与逐项分值、无清单回退预置；得分点明细：L1 维度/验算项/L2 逐轮/L3 清单 → 带 OCR 证据摘录写入 `verifier_diff_json.score_points`）、`question_split.go`（整页 OCR 按题号锚点切段）、`regrade.go`/`regrade_all.go`（单题作答页改判 + 一键 AI 复测：全班/单份按最新题目要求重判）、`roster_import.go`（Excel/CSV 名单解析：表头列探测、学号去重、数值尾 .0 清理）、`excel_exporter.go`（`excelize/v2` 双 Sheet 导出与终审门禁）。
  - `internal/server`：Go 1.22+ `http.ServeMux` 全量路由（含任务/题目/提交 CRUD、删除题目自动重算提交总分、一键复测 `POST /api/assignments/{id}/regrade`（全班）与 `POST /api/submissions/{id}/regrade`（单份）、名单解析 `POST /api/assignments/{id}/import-roster`（Excel/CSV 草案不落库）、一键分析采分点 `POST /api/questions/analyze-rubric`（题目/标准答案/参考图 → 清单草案不落库）、ETag/304 图像缓存、静态 SPA 托管）。
- **前端模块化结构**（状态路由在 `src/App.tsx`）：
  - `src/App.tsx`、`src/types.ts`、`src/api/client.ts`
  - `src/components/`：`Sidebar.tsx`、`Header.tsx`、`EmptyState.tsx`
  - `src/pages/`：`OverviewPage.tsx`、`RubricPage.tsx`（采分核查清单「AI 分析采分点」一键推导回填 + 「一键删除」清空；参考图上传/删除不改动清单，推导只发生在 AI 分析）、`UploadPage.tsx`（按学生/批量上传：名单导入、学生搜索绑定、待上传队列按文件名学号自动匹配、排队上传 + 一键判分）、`ReviewPage.tsx`（得分点明细面板 + OCR 证据颜色加重 + 一键 AI 复测本份/全班）、`AnalyticsPage.tsx`、`SettingsPage.tsx`
  - `src/utils/imageSlimmer.ts`、`src/utils/roster.ts`（名单文本解析，总览/收图共用）、`src/utils/compsExample.ts`（计组经典 4 题模板：新建任务一键附带，E2E helper 共用）、`src/hooks/usePrefetchNext.ts`

## 约定

- 注释、提交信息均为中文；commit 格式 `feat|fix|refactor(scope): 中文描述`。
- 测试：后端 `go test -v ./...` 覆盖全部核心包与端到端 HTTP 路由；前端单测 `src/**/*.test.{ts,tsx}`（Vitest + RTL），E2E `e2e/NN-名称.spec.ts`（Playwright）。
- git：origin = `https://github.com/chaoGoogle/smartgrader.git`，主分支 `main`。
- CI：`.github/workflows/ci.yml` 在 push/PR 到 `main` 时自动运行 Go `go vet`/`go test`/`go build`、前端 `npm ci && npm run test && npm run build` 与 Playwright 全栈 E2E job。

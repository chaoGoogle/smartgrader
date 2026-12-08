# 计算机组成与结构作业批改系统（SmartGrader）

面向高校《计算机组成与结构》(408) 手写主观大题的 AI 辅助批改与人工复核工作台。
后端采用**纯 Go（`CGO_ENABLED=0`）单二进制架构**，直接对接本地加速推理框架（如 LM Studio / vLLM / Ollama）或兼容 `POST /layout-parsing` 的 OCR 服务，零 Python 运行时依赖。

## 核心工作流

1. **任务总览**：新建、编辑或删除作业任务，查看全班提交与复核进度。新建任务默认课程「计算机组成与结构」，勾选「附带计组经典示例题」一键创建 CISC/RISC · Cache 直接映射 · 原码一位乘 · 图 3.13 四道经典题模板。
2. **题目与评分标准**：按题配置题号、满分、题型分级（L1 简答/图框、L2 二进制竖式、L3 电路画图）、自定义评分说明、采分核查清单；上传标准参考图仅在清单为空时填充预置草案（不覆盖已编辑的清单与验算配置），或点「**AI 分析采分点**」由题目/标准答案/（已上传）参考图一键推导清单（分值自动归一到满分、核查方式按题型校验，LLM 不可用时题型预置兜底），回填编辑器供教师复核确认后保存。
   - **严谨判分**：L1 简答按题目自身采分清单逐项判分（label+desc 提取关键词基准命中、清单项分值逐项计分，LLM 按清单逐项语义复核）；新增题目无需改代码即按自身要求判分，并在复核台提示「AI 复测本份」补判。
3. **收图与初评**：拖拽或选择学生答卷图片（前端 EXIF 旋正与压缩、SHA-256 去重；Go 后端纯原生解码并派生 `archive` / `ocr` / `preview` / `thumb` 四级图），支持整班并发 OCR 转写与分级初评。
   - **批量收图**：收图页可「导入 / 更新学生名单」——粘贴文本（每行 `学号,姓名`）或 **Excel / CSV 导入**（自动识别学号/姓名列，学号去重、数值尾 .0 清理，与现有名单合并时同学号覆盖）；上传分「按学生上传」（学号姓名可搜索选择）与「批量上传」两种模式——整班照片一次拖入进入待上传队列，文件名含学号时自动匹配名单学生、其余逐张搜索绑定，确认后按学生分组排队上传建提交，勾选自动初评即全部上传完成后一键判分；「一键判分（批量初评）」随时可单独触发。
   - **L1（简答 / 图框计算）**：相关性校验 + 语义大模型精修（支持题目级 `custom_prompt`）+ Cache 位宽与地址框验算。
   - **L2（二进制竖式计算）**：OCR 逐行转写 + Go 确定性代码逐位验算（原码一位乘、Booth 补码一位乘、原码恢复余数除、Cache 直接映射），避免大模型心算出错。
   - **L3（手绘电路 / 画图题）**：ROI 裁切手绘图与器件预检，复核台支持标准参考图与学生手绘图双图对照打勾快批。
4. **人工复核**：三栏独立滚动工作台（学生队列 / 多页缩放看图与 OCR 原文切换 / 逐题调分与评语）。
   - **得分点颜色加重**：OCR 原文中命中得分点的证据片段绿色加重、错位/错误依据红色加重，顶部附图例；逐题「得分点明细」面板展示命中/未命中/连带免扣/待人工状态、对应分值与 OCR 证据摘录，让人工核对得分是否正确（旧数据自动按命中/漏掉维度兜底）。
   - **一键 AI 复测**：题目要求（标准答案/采分清单/自定义提示词）修改后，可「AI 复测本份」只重判当前学生，或「一键 AI 复测（全班）」重判全部提交（含已确认）。
   所有已提交答卷均须经教师点击确认终审（`teacher_confirmed`），系统不提供跳过复核的自动通过开关。
5. **学情与导出**：查看班级均分、各题得分率与学生成绩明细表；全班终审完成后解锁正式 Excel（`.xlsx`）成绩表导出（未终审完仅可导出草稿）。
6. **引擎设置**：配置 OCR 转写服务（支持 `POST /layout-parsing` 协议，以及 OpenAI 兼容本地多模态模型——地址以 `/v1` 结尾时自动走单图防 OOM 逐行转写模式）与 OpenAI 兼容语义大模型（默认本地 LM Studio `http://localhost:1234/v1`、模型 `mmpro`），支持一键连通性测试与离线 Mock 调试。

## 目录结构

```text
smartgrader/
├── backend/                     # 纯 Go 后端（CGO_ENABLED=0）
│   ├── go.mod / go.sum
│   ├── cmd/server/main.go       # HTTP 服务入口与优雅退出
│   └── internal/
│       ├── config/              # .env 与环境变量配置加载
│       ├── security/            # SSRF 校验、密钥脱敏、图像魔数与 Excel 注入防护
│       ├── model/               # 领域模型与 JSON 契约
│       ├── db/                  # modernc.org/sqlite 建库与自动迁移
│       ├── auth/                # bcrypt + HS256 JWT Cookie + 滑动窗口限流
│       ├── verifiers/           # sign_mag_mul / booth_mul / restoring_div / cache_direct_map / router
│       ├── service/             # image_pipeline / ocr_client / llm_client / grading_engine / excel_exporter
│       └── server/              # 全部 29+ HTTP 路由、租户隔离、静态 SPA 托管与集成测试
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
│   └── e2e/                     # Playwright 全栈 E2E 用例（7 个 spec）
├── start-dev.bat / build-exe.bat
└── .env.example
```

## 技术栈

- **前端**：React 18 + TypeScript + Vite 6 + Tailwind CSS 3 + **Ant Design 5**（按需命名导入，圆角主题）+ Vitest + Playwright
- **后端**：Go 1.24+（标准库 `net/http`）+ `modernc.org/sqlite`（纯 Go SQLite）+ `golang-jwt/jwt/v5` + `x/crypto` + `x/image` + `excelize/v2`
- **OCR 服务**：支持本地 OpenAI 兼容多模态推理框架（如 LM Studio `http://localhost:1234/v1`，自动防 OOM 单图逐行转写）或 `POST /layout-parsing` 协议服务（含离线 Mock 模式）
- **语义大模型**：OpenAI 兼容 `/chat/completions` 协议（默认本地 LM Studio `mmpro`，支持 DeepSeek / Qwen / Ollama / vLLM 及离线 Mock 模式）

## 快速启动

> **免登录访客会话**：首开前端自动调用 `POST /api/auth/guest` 幂等建立默认教师会话，无需手动注册/登录即可使用；多教师租户隔离仍通过注册/登录 API 支持。
>
> **一键启动（Windows）**：在仓库根目录执行 `.\start-dev.bat`，自动编译 Go 后端 `smartgrader-server.exe` 并拉起后端 `:8000` 与前端 `:5173`；停止执行 `.\start-dev.bat stop`。
>
> **直连本地加速框架（如 LM Studio）**：默认真实调用；OCR 与大模型地址默认均指向 `http://localhost:1234/v1`（模型名 `mmpro`），系统会自动启用单图防 OOM 逐行 OCR 调度（EXIF 旋正 + 1536px 缩放 + 并发=1）。无 GPU / 无本地服务时在前端「引擎设置」页勾选离线 Mock 模式。

```bash
# 0. 可选：复制配置模板（不建 .env 时默认走内置默认值：真实调用本地 LM Studio）
Copy-Item .env.example backend\.env    # PowerShell
# cp .env.example backend/.env          # Linux / macOS / Git Bash

# 1. 编译并启动 Go 后端（backend/ 下）
go build -o smartgrader-server ./cmd/server
./smartgrader-server                   # Windows: .\smartgrader-server.exe

# 2. 运行 Go 后端测试（backend/ 下）
go vet ./...
go test -v ./...

# 3. 前端测试、构建与启动（frontend/ 下）
npm install
npm run test                           # Vitest 单元/组件测试（45 个用例）
npm run build                          # TypeScript 类型检查 + Vite 生产构建
npm run test:e2e                       # Playwright 全栈 E2E（9 个 spec，自动拉起 Go 后端 + Vite）
npm run dev                            # http://localhost:5173（/api 代理到 127.0.0.1:8000）
```

## 打包单文件 EXE（Windows）

```bat
REM 双击或命令行执行：自动构建 React 前端并内嵌到纯 Go 静态二进制中，生成 release\SmartGrader.exe（约 17 MB）
build-exe.bat
```

## 开源协议

MIT License

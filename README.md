<div align="center">

# SmartGrader · 智评台

**开源、本地优先、可扩展的 AI 手写主观题批改与人工复核工作台**  
*An Open, Local-First, Extensible AI Assisted Grading & Human-in-the-Loop Review Workbench for Handwritten Exams*

[![CI](https://github.com/chaoGoogle/smartgrader/actions/workflows/ci.yml/badge.svg)](https://github.com/chaoGoogle/smartgrader/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-Pure%20Go%20(CGO__ENABLED%3D0)-00ADD8?logo=go&logoColor=white)](./backend/go.mod)
[![React](https://img.shields.io/badge/Frontend-React%2018%20%2B%20Vite%206%20%2B%20AntD%205-61DAFB?logo=react&logoColor=black)](./frontend/package.json)
[![Local-First AI](https://img.shields.io/badge/AI-OpenAI%20Compatible%20%7C%20Local--First-10B981)](#开放生态与扩展能力)

[核心亮点](#-核心亮点) · [开放生态](#-开放生态与扩展能力) · [系统架构](#-系统架构) · [完整工作流](#-完整教学工作流) · [快速开始](#-快速开始) · [单文件打包](#-一键打包单文件-exe) · [参与共建](#-参与共建与路线图)

</div>

---

## 为什么做 SmartGrader？

高校理工科课程（如《计算机组成与结构》(408)、数字逻辑、操作系统、计算机网络等）的平时作业与实验报告包含大量**手写主观大题、二进制竖式演算与手绘电路/结构图**。纯人工批改耗时繁琐，而纯大模型黑箱打分又容易出现**算术幻觉、标准漂移、无法复核与数据隐私风险**。

**SmartGrader（智评台）** 以**「AI 辅助初评 + 确定性代码验算 + 人工终审门禁」**为核心理念打造：

- **默认开箱即用**：内置《计算机组成与结构》(408) 经典题模板与 4 个确定性硬件/算术验算器，下载即可体验完整批改闭环。
- **架构完全开放**：依托**题目级采分核查清单、自定义 Prompt 覆盖、OpenAI 兼容多模态接口与插件化 Verifier 路由**，不绑定任何闭源厂商，可零改代码平滑迁移至**任意学科的手写主观题**，也欢迎社区贡献新学科验算插件！

---

## ✨ 核心亮点

### 1. 三层混合批改引擎（告别大模型心算幻觉）
针对不同题型采用最合适的批改策略，兼顾语义理解与数学严谨性：
- **L1 简答 / 图框计算**：支持教师自定义评分标准、`custom_prompt` 与采分核查清单，结合关键词基准命中与多模态 LLM 逐项语义精修，并支持 **AI 一键从题面/标准答案/参考图自动推导采分点**。
- **L2 二进制竖式 / 确定性计算**：OCR 逐行转写学生手写步骤后，交由 **Go 确定性验算插件**逐位校验（已内置原码一位乘、Booth 补码一位乘、原码恢复余数除、Cache 直接映射地址划分与命中分析），彻底避免大模型心算错误，并支持连带错位免重复扣分。
- **L3 手绘电路 / 画图题**：自动进行 ROI 区域裁切与器件预检，复核台提供**标准参考图 vs 学生手绘图**双图并排对照与核查清单快批。

### 2. 透明可解释的 Human-in-the-Loop 人工复核台
AI 永远只是助教，教师掌握最终裁量权：
- **三栏独立滚动工作台**：学生队列 / 多页缩放看图与 OCR 原文切换 / 逐题调分与评语，高效顺滑。
- **OCR 证据高亮 + WCAG AA 无障碍配色**：OCR 原文中命中得分点的片段绿色加重、错漏依据红色加重，右侧「得分点明细」逐项展示状态、分值与证据摘录，一眼核对 AI 打分是否靠谱。
- **一键 AI 复测**：修改题目标准答案、采分清单或 Prompt 后，支持单份或全班一键重新 AI 复测。
- **硬性终审门禁**：所有提交须经教师确认终审（`teacher_confirmed`）后才解锁正式双 Sheet Excel 成绩表导出，杜绝未复核误发成绩。

### 3. 纯 Go 零依赖单文件部署 + 本地优先 AI（数据不出校园）
- **极简运行态**：后端采用 **纯 Go（`CGO_ENABLED=0`）+ 纯 Go SQLite（`modernc.org/sqlite`）**，零 Python 环境依赖、零 CGO 烦恼；可一键编译为前后端合一的**单文件 `SmartGrader.exe`（约 17 MB）**，发给助教双击即用。
- **本地大模型防 OOM 调度**：原生适配 **LM Studio**（推荐加载 `mbocr` 多模态模型），统一通过 OpenAI 兼容 `/v1/chat/completions` 完成手写 OCR 逐行转写与语义精修，无需额外部署独立 OCR 服务；自动执行 EXIF 旋正、长边缩放与单图无历史上下文顺序推理，消费级显卡也能稳定批改整班答卷。
- **连通性守卫与实时日志抽屉**：内置 AI 引擎连通性检测与可搜索、自动脱敏（API Key / Bearer Token）的实时运行日志抽屉，排查问题一目了然。

### 4. 现代 Liquid Glass 视觉体验
- 融合 **Liquid Glass（液态玻璃）** 交互组件、柔和启动动效与 Ant Design 5 信息密度规范，在保持教务工作台严谨高效的同时，带来细腻流畅的桌面级体验。

---

## 🌐 开放生态与扩展能力

SmartGrader 从底层设计就坚持**开放、中立、可扩展**：

| 开放维度 | 能力说明 |
| :--- | :--- |
| **学科开放（不限于 408）** | 新建任务与题目时可自由编写题面、标准答案、上传标准参考图、自定义 Prompt 或让 AI 自动推导采分核查清单——**无需改一行代码**即可批改操作系统、计算机网络、数据结构、微机原理、高数/物理等手写作业。 |
| **模型开放（Model-Agnostic）** | 全面兼容 OpenAI `/v1/chat/completions` 协议，默认直连本地 **LM Studio（`mbocr` 模型）** 统一完成视觉转写与语义批改，亦支持切换 Ollama / vLLM 或云端 DeepSeek / Qwen / OpenAI / Gemini 等多模态模型。 |
| **插件开放（Verifier 路由）** | 后端 `backend/internal/verifiers/` 采用标准化验算接口与路由器，开发者可按需扩展任意确定性验算插件（如 IEEE 754 浮点转换、子网划分、银行家算法、卡诺图化简等）。 |
| **数据开放（标准格式导入导出）** | 支持 Excel / CSV 一键导入学生名单（自动识别列头、学号去重），答卷图片 SHA-256 去重与四级派生存储，最终一键导出标准 `.xlsx` 双 Sheet 成绩单与学情统计。 |
| **协议开放（MIT License）** | 完全开源，可自由用于高校教学、助教团队私有化部署、教研二次开发与商业集成。 |

---

## 🏗 系统架构

```mermaid
flowchart LR
    A["教师 / 助教浏览器<br/>React 18 + Liquid Glass + AntD 5"] -->|REST API / Cookie JWT| B["纯 Go 单文件服务<br/>net/http + 内嵌 SPA"]
    B --> C["图像流水线<br/>EXIF 旋正 / SHA-256 去重 / 四级派生 / ROI 裁切"]
    B --> D["分级批改引擎<br/>并发调度 + 题号切段 + 得分点对齐"]
    D -->|L1/L3 视觉转写与语义精修| E["LM Studio (mbocr)<br/>OpenAI 兼容多模态端点"]
    D -->|L2 确定性逐位验算| F["插件化 Verifiers<br/>原码乘 · Booth · 恢复余数除 · Cache"]
    B --> G["纯 Go SQLite (WAL)<br/>+ 本地对象存储"]
    B --> H["Excelize 双 Sheet 导出<br/>+ 实时脱敏日志抽屉"]
```

---

## 🔄 完整教学工作流

1. **任务总览**：新建/编辑/删除作业任务，查看全班提交与终审进度；可选一键附带计组经典 4 题模板快速上手。
2. **题目与评分标准**：配置题号、满分、题型（L1 / L2 / L3）、自定义 Prompt 与参考图；点击 **「AI 分析采分点」** 自动推导采分核查清单，教师确认后保存。
3. **批量收图与初评**：
   - 支持粘贴文本或 **Excel / CSV 导入学生名单**；
   - 支持「按学生上传」与「整班照片拖拽批量上传」（文件名含学号自动匹配名单、浏览器端 EXIF 旋正压缩、排队上传）；
   - 上传后自动或一键触发整班并发 OCR 转写与分级初评。
4. **人工复核**：三栏联动看图、对照 OCR 颜色加重证据与逐项得分点明细、微调分数与评语、必要时「AI 复测本份 / 全班」，逐份确认终审。
5. **学情分析与导出**：查看班级均分、各题得分率与明细分布，全班终审完成后一键导出正式 `.xlsx` 成绩表（未终审完可先导出草稿）。
6. **引擎设置与运维**：配置本地或云端大模型端点、OCR 转写系统提示词，支持一键连通性测试与右上角实时日志抽屉排障。

---

## 🚀 快速开始

### 环境要求
- **Go** `1.24+`（推荐 Go `1.27+`，`CGO_ENABLED=0` 无需 GCC/C 编译器）
- **Node.js** `20+`（仅前端开发/构建时需要；使用单文件二进制运行无需 Node）
- **AI 引擎**（开箱推荐）：
  - **本地 LM Studio + `mbocr` 模型**（默认直连 `http://127.0.0.1:1234/v1`，手写识别与语义批改共用同一多模态端点，无需部署额外 OCR 引擎）
  - 也兼容其他 OpenAI `/v1/chat/completions` 多模态服务（如 Ollama / vLLM / 云端 API）
  - 端点未启动时系统提供连通性守卫提示，并支持基础工作台界面预览

### 方式一：Windows 一键启动（推荐）

```powershell
# 克隆仓库
git clone https://github.com/chaoGoogle/smartgrader.git
cd smartgrader

# 一键编译 Go 后端、初始化环境并启动后端 (:8000) + 前端 (:5173)
.\start-dev.bat

# 停止前后端服务
.\start-dev.bat stop
```

> **免登录访客体验**：首次打开前端会自动通过 `POST /api/auth/guest` 建立默认教师会话，开箱即用；同时也保留完整的注册/登录与多教师租户隔离能力。

### 方式二：手动分步启动（Windows / Linux / macOS）

```bash
# 0. 可选：复制环境变量模板（不创建时自动使用内置默认值）
cp .env.example backend/.env           # Linux / macOS / Git Bash
# Copy-Item .env.example backend\.env  # Windows PowerShell

# 1. 启动纯 Go 后端（默认监听 :8000）
cd backend
CGO_ENABLED=0 go build -o smartgrader-server ./cmd/server
./smartgrader-server                   # Windows: .\smartgrader-server.exe

# 2. 启动前端开发服务（默认监听 :5173，自动代理 /api 到 :8000）
cd ../frontend
npm install
npm run dev
```

### 运行完整测试套件

```bash
# 后端静态检查与单元测试
cd backend
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -v ./...

# 前端单元测试、类型检查与构建
cd ../frontend
npm run test
npm run build

# Playwright 全栈 E2E 测试（15 个场景，自动拉起 Go 后端 + Vite）
npm run test:e2e
```

---

## 📦 一键打包单文件 EXE

在 Windows 仓库根目录执行：

```bat
build-exe.bat
```

脚本将自动构建 React 生产包并通过 Go `embed` 内嵌到纯 Go 静态二进制中，生成独立可分发的 **`release\SmartGrader.exe`**（约 17 MB，无外部运行时依赖，双击即可在局域网或本机启动完整服务）。

---

## 📁 项目结构

```text
smartgrader/
├── backend/                          # 纯 Go 后端（CGO_ENABLED=0）
│   ├── cmd/server/main.go            # HTTP 服务入口与优雅退出
│   └── internal/
│       ├── applog/                   # 线程安全环形日志缓冲与敏感信息自动脱敏
│       ├── auth/                     # bcrypt + HS256 JWT Cookie + 滑动窗口限流
│       ├── config/                   # .env 与环境变量解析
│       ├── db/                       # modernc.org/sqlite 建库与 7 表自动迁移
│       ├── model/                    # 领域模型与前后端共享 JSON 契约
│       ├── security/                 # SSRF 防护、图像魔数校验、路径隔离、Excel 防注入
│       ├── verifiers/                # 插件化确定性验算器（原码乘 / Booth / 恢复余数除 / Cache）
│       ├── service/                  # 图像流水线 / OCR & LLM 客户端 / 批改引擎 / 得分点 / 复测 / 导入导出
│       └── server/                   # net/http 全量路由、租户隔离、日志接口与内嵌 SPA 托管
├── frontend/                         # React 18 + TypeScript + Vite 6
│   ├── src/
│   │   ├── api/                      # REST 客户端与类型定义
│   │   ├── components/               # Header / Sidebar / LogDrawer / StartupIntro / Liquid Glass 组件库
│   │   ├── pages/                    # Overview / Rubric / Upload / Review / Analytics / Settings
│   │   └── utils/                    # 图像前端瘦身 / 名单解析 / WCAG AA 评分配色 / 经典题模板
│   └── e2e/                          # 15 个 Playwright 全栈 E2E 测试套件
├── .github/workflows/ci.yml          # GitHub Actions 自动化 CI（Go + Vitest + Build + Playwright E2E）
├── start-dev.bat / build-exe.bat     # 一键开发启动与单文件 EXE 打包脚本
└── .env.example                      # 配置模板
```

---

## 🤝 参与共建与路线图

SmartGrader 是一个面向教育与开源社区的开放项目，非常欢迎高校教师、助教、学生和开发者一起共建！

### 近期开放方向（欢迎认领 PR / Issue）
- [ ] **更多学科确定性 Verifier 插件**：IEEE 754 浮点数编码/运算、IP 子网划分、页面置换算法（LRU/OPT）、银行家算法、数字逻辑卡诺图化简等
- [ ] **可分享的课程题库模板包**：支持 JSON 导入/导出课程评分模板，共建 408 / 微机原理 / 高数等开源题库
- [ ] **跨平台一键发行版**：GitHub Releases 自动构建 Windows / macOS / Linux 单文件二进制与 Docker 镜像
- [ ] **多语言支持（i18n）**：中英文界面切换，服务更多国际高校课程

### 如何贡献
1. Fork 本仓库并创建你的特性分支：`git checkout -b feat/your-amazing-feature`
2. 提交遵循约定式提交规范的代码：`git commit -m "feat(verifier): 新增 IEEE 754 浮点转换验算器"`
3. 确保本地 `go test ./...`、`npm run test` 与 `npm run build` 全部通过
4. 发起 Pull Request，或在 [Issues](https://github.com/chaoGoogle/smartgrader/issues) 中提出你的想法与教学场景需求！

---

## 📄 开源协议

本项目基于 [MIT License](./LICENSE) 开源。如果 SmartGrader 为你的教学、助教工作或项目带来了帮助，欢迎点亮一颗 ⭐️ **Star** 支持我们！

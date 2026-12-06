import { existsSync } from 'node:fs';
import { defineConfig, devices } from '@playwright/test';

/**
 * 后端解释器：优先 backend/ 内 venv（Windows 本机开发），
 * CI（ubuntu）无 venv 时回退系统 python3（pip 已装 uvicorn）。
 */
const backendPython =
  process.platform === 'win32'
    ? // Windows cmd.exe 无法解析以 ../ 开头的正斜杠程序路径,必须用反斜杠
      '..\\backend\\.venv\\Scripts\\python.exe'
    : existsSync('../backend/.venv/bin/python')
      ? '../backend/.venv/bin/python'
      : 'python3';

/**
 * Playwright E2E 配置：webServer 自动拉起后端（uvicorn，独立 e2e 库 + Mock 模式）
 * 与前端（vite dev，/api 代理到 8000），测试直打 5173 走真实全栈。
 * CI 下强制新起服务（不复用），保证限流器/库状态干净。
 */
export default defineConfig({
  testDir: './e2e',
  timeout: 45_000,
  expect: { timeout: 6_000 },
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI
    ? [['github'], ['html', { open: 'never' }]]
    : [['list'], ['html', { open: 'never' }]],
  use: {
    // vite 6 默认绑定 localhost(本机解析为 IPv6 ::1),127.0.0.1 不可达,必须用 localhost
    baseURL: 'http://localhost:5173',
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
    ...devices['Desktop Chrome'],
  },
  webServer: [
    {
      command: `${backendPython} -m uvicorn app.main:app --port 8000`,
      cwd: '../backend',
      url: 'http://127.0.0.1:8000/api/health',
      reuseExistingServer: !process.env.CI,
      timeout: 60_000,
      env: {
        // 独立 e2e 数据库与存储目录：不污染开发库；Mock 模式离线可跑全流程
        SMARTGRADER_DATABASE_URL: 'sqlite:///./data/e2e.db',
        SMARTGRADER_STORAGE_DIR: './data/e2e-storage',
        PADDLEOCR_VL_MOCK_MODE: 'true',
        LLM_MOCK_MODE: 'true',
        JWT_SECRET_KEY: 'e2e-fixed-secret-key',
      },
    },
    {
      command: 'npm run dev -- --strictPort',
      url: 'http://localhost:5173',
      reuseExistingServer: !process.env.CI,
      timeout: 60_000,
    },
  ],
});
import { existsSync } from 'node:fs';
import { defineConfig, devices } from '@playwright/test';

/**
 * 后端启动命令：优先使用已编译的纯 Go 二进制（启动极快），
 * 若尚未编译（如 CI 直接跑）则回退 `go run ./cmd/server`。
 */
const hasCompiledBin =
  process.platform === 'win32'
    ? existsSync('../backend/smartgrader-server.exe')
    : existsSync('../backend/smartgrader-server');

const backendCommand = hasCompiledBin
  ? process.platform === 'win32'
    ? 'smartgrader-server.exe'
    : './smartgrader-server'
  : 'go run ./cmd/server';

/**
 * Playwright E2E 配置：webServer 自动拉起 Go 后端（独立 e2e 库 + Mock 模式）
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
      command: backendCommand,
      cwd: '../backend',
      url: 'http://127.0.0.1:8000/api/health',
      reuseExistingServer: !process.env.CI,
      timeout: 60_000,
      env: {
        // 独立 e2e 数据库与存储目录：不污染开发库
        PORT: '8000',
        SMARTGRADER_DATABASE_URL: 'sqlite:///./data/e2e.db',
        SMARTGRADER_STORAGE_DIR: './data/e2e-storage',
        // 指向无监听端口 + 显式开启 E2E 用 Mock OCR：OCR/LLM 立即连接失败→回罐头转写与基准分，
        // 避免 E2E 依赖本机 LM Studio 或被真实推理拖慢而超时。
        LLM_API_BASE_URL: 'http://127.0.0.1:65535/v1',
        SMARTGRADER_ALLOW_MOCK_OCR: '1',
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

import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

/**
 * Vitest 单元/组件测试配置（jsdom 环境）。
 * 仅收录 src/**\/*.test.{ts,tsx}；e2e/ 由 Playwright 负责（playwright.config.ts）。
 * 不合并 vite.config.ts：单测无需 dev proxy，独立配置避免相互影响。
 */
export default defineConfig({
  plugins: [react()],
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
    css: false,
    testTimeout: 15000,
  },
});

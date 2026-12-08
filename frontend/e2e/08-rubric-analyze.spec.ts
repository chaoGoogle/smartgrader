import { expect, test } from '@playwright/test';
import { createDemoAssignment, registerAndEnter } from './helpers';

/**
 * 一键 AI 分析采分点：题目与标准页选中题目 → 点「AI 分析采分点」→
 * 端点不可达降级题型预置清单回填编辑器 + 提示条展示兜底说明。
 */
test('题目与标准:一键 AI 分析采分点回填清单', async ({ page }) => {
  await page.goto('/');
  await registerAndEnter(page, 'rubric');
  await createDemoAssignment(page);
  await page.locator('aside').getByRole('button', { name: /题目与标准/ }).click();

  // 首题默认选中：清单头部出现「AI 分析采分点」按钮
  const analyzeBtn = page.getByRole('button', { name: /AI 分析采分点/ });
  await expect(analyzeBtn).toBeVisible();
  await analyzeBtn.click();
  await expect(page.getByRole('status').first()).toHaveText(/采分点分析完成/, { timeout: 20000 });
  // L1 预置 4 项清单回填 + 兜底说明提示条
  await expect(page.getByText(/采分核查清单 \(4\)/)).toBeVisible();
  await expect(page.getByText(/预置清单兜底/).first()).toBeVisible();
});
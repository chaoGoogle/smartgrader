import { expect, test } from '@playwright/test';
import { createDemoAssignment, registerAndEnter } from './helpers';

/**
 * 一键 AI 分析采分点：题目与标准页选中题目 → 点「AI 分析采分点」→
 * 推导清单回填编辑器 + 提示条展示说明。
 * 注意：E2E 专用后端 LLM 指向无监听端口（降级「预置清单兜底」说明），
 * 复用本机开发后端时 LLM 可达（说明为 LLM 自由文本），故不断言说明文案，
 * 只断言清单已回填（计数非空）与说明提示条（indigo 段落）出现。
 */
test('题目与标准:一键 AI 分析采分点回填清单', async ({ page }) => {
  // 离线 E2E 后端无真实 LM Studio：放行连通性状态以测试「AI 分析采分点」按钮及降级兜底完整链路
  await page.route('**/api/settings/ai-status', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ ok: true, endpoint: 'http://127.0.0.1:65535/v1/models', detail: 'e2e' }),
    });
  });
  await page.goto('/');
  await registerAndEnter(page, 'rubric');
  await createDemoAssignment(page);
  await page.locator('aside').getByRole('button', { name: /题目与标准/ }).click();

  // 首题默认选中：清单头部出现「AI 分析采分点」按钮
  const analyzeBtn = page.getByRole('button', { name: /AI 分析采分点/ });
  await expect(analyzeBtn).toBeVisible();
  await analyzeBtn.click();
  await expect(page.getByRole('status').first()).toHaveText(/采分点分析完成|AI 采分点分析已降级/, { timeout: 20000 });
  // 降级兜底且已有采分点时，会弹出防误覆盖确认框
  const confirmOverwrite = page.getByRole('button', { name: /仍要覆盖/ });
  if (await confirmOverwrite.isVisible({ timeout: 1500 }).catch(() => false)) {
    await confirmOverwrite.click();
  }
  // 推导清单回填（计数为具体项数）+ 说明提示条出现
  await expect(page.getByText(/采分核查清单 \(\d+\)/)).toBeVisible();
  await expect(page.locator('p.text-indigo-700')).toBeVisible();
});
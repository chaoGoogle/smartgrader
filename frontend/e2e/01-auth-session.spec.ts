import { expect, test } from '@playwright/test';
import { registerAndEnter } from './helpers';

/**
 * 注册登录流:新用户注册 → 总览页渲染(任务列表容器 + L1/L2/L3 学情卡片)
 * → 刷新页面会话保持(HttpOnly cookie,不掉回登录页)。
 */
test('注册新教师 → 总览渲染 → 刷新后会话保持', async ({ page }) => {
  await page.goto('/');
  const { displayName } = await registerAndEnter(page, 'auth');

  // 总览页结构:标题 + 任务列表容器 + 学情卡片(新账号名下无任务,列表区显示引导文案)
  await expect(page.getByRole('heading', { name: '任务总览' })).toBeVisible();
  await expect(page.getByText('作业批改任务列表')).toBeVisible();
  await expect(page.getByText('L1 · 高可靠自动初评')).toBeVisible();
  await expect(page.getByText('L2 · 飞桨转写 + 代码确定性验算')).toBeVisible();
  await expect(page.getByText('L3 · 器件预检 + 双图清单快批')).toBeVisible();
  await expect(page.getByText('暂无任务')).toBeVisible();

  // 刷新:会话 cookie 持久,仍在工作台且显示本人姓名
  await page.reload();
  await expect(page.locator('aside')).toBeVisible();
  await expect(page.locator('aside').getByText(displayName)).toBeVisible();
  await expect(page.getByRole('heading', { name: '任务总览' })).toBeVisible();
  await expect(page.getByRole('button', { name: '登录工作台' })).toHaveCount(0);
});

import { expect, test } from '@playwright/test';
import { loginAndEnter, navButton, registerAndEnter } from './helpers';

/**
 * 登出:点「退出」→ 回登录页(aside 卸载)→ 同账号再登录恢复工作台。
 */
test('登出回登录页 → 再登录恢复工作台', async ({ page }) => {
  await page.goto('/');
  const { username, displayName } = await registerAndEnter(page, 'logout');
  await expect(page.locator('aside').getByText(displayName)).toBeVisible();

  // 登出:侧边栏卸载,回到登录页(注册页签残留时提交按钮为「注册并进入工作台」,先切登录页签)
  await navButton(page, '退出').click();
  await page.getByRole('button', { name: '教师登录' }).click();
  await expect(page.getByRole('button', { name: '登录工作台' })).toBeVisible();
  await expect(page.locator('aside')).toHaveCount(0);

  // 再登录:恢复工作台与本人姓名
  await loginAndEnter(page, username);
  await expect(page.locator('aside').getByText(displayName)).toBeVisible();
  await expect(page.getByRole('heading', { name: '任务总览' })).toBeVisible();
});

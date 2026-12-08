import { expect, test } from '@playwright/test';

/**
 * 免登录访客会话:首开即以「默认教师」直进工作台(无登录/注册卡);
 * 刷新页面会话保持(HttpOnly cookie)。
 */
test('首开直进工作台 → 刷新后会话保持', async ({ page }) => {
  await page.goto('/');
  await expect(page.locator('aside')).toBeVisible();
  await expect(page.getByRole('heading', { name: '任务总览' })).toBeVisible();
  await expect(page.getByRole('button', { name: '登录工作台' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: '注册并进入工作台' })).toHaveCount(0);

  await page.reload();
  await expect(page.locator('aside')).toBeVisible();
  await expect(page.locator('aside').getByText('默认教师')).toBeVisible();
  await expect(page.getByRole('heading', { name: '任务总览' })).toBeVisible();
});

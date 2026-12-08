import { expect, test } from '@playwright/test';

/**
 * 访客会话幂等:重复调用 /api/auth/guest 返回同一默认教师;
 * 工作台无退出按钮(免登录直进,侧栏仅展示身份)。
 */
test('访客会话幂等 → 重复调用同一默认教师', async ({ page }) => {
  await page.goto('/');
  await expect(page.locator('aside')).toBeVisible();
  await expect(page.locator('aside').getByText('默认教师')).toBeVisible();
  await expect(page.getByRole('button', { name: '退出' })).toHaveCount(0);

  const first = await (await page.request.post('/api/auth/guest')).json();
  const second = await (await page.request.post('/api/auth/guest')).json();
  expect(first.user.id).toBe(second.user.id);
  expect(first.user.username).toBe('teacher');
  expect(first.user.display_name).toBe('默认教师');
});

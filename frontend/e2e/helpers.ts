import { Locator, Page, expect } from '@playwright/test';

/** 统一测试密码(≥8 位满足注册校验)。 */
export const E2E_PASSWORD = 'e2e-pass-123';

/**
 * 注册新用户并进入工作台。
 * 用户名带 spec 标签 + 时间戳,保证复用 e2e 库时也不撞名(409)。
 */
export async function registerAndEnter(
  page: Page,
  tag: string,
): Promise<{ username: string; displayName: string }> {
  const username = `e2e_${tag}_${Date.now()}`;
  const displayName = `E2E ${tag}`;
  // 免登录 UI 后改走 API 注册：响应 Cookie 写入同一 jar，reload 后即以新身份进工作台
  const res = await page.request.post('/api/auth/register', {
    data: { username, display_name: displayName, password: E2E_PASSWORD },
  });
  expect(res.ok()).toBeTruthy();
  await page.reload();
  await expect(page.locator('aside')).toBeVisible();
  return { username, displayName };
}

/** 以既有账号登录进入工作台（API 登录 + reload 换会话）。 */
export async function loginAndEnter(page: Page, username: string): Promise<void> {
  const res = await page.request.post('/api/auth/login', {
    data: { username, password: E2E_PASSWORD },
  });
  expect(res.ok()).toBeTruthy();
  await page.reload();
  await expect(page.locator('aside')).toBeVisible();
}

/** 点击左侧导航项(侧边栏与顶栏存在同名按钮,限定 aside 作用域)。 */
export function navButton(page: Page, name: RegExp): Locator {
  return page.locator('aside').getByRole('button', { name });
}

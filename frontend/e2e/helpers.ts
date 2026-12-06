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
  await page.getByRole('button', { name: '注册账号（首位为管理员）' }).click();
  await page.getByPlaceholder('例如：teacher_li').fill(username);
  await page.getByPlaceholder('例如：李老师').fill(displayName);
  await page.locator('input[type="password"]').fill(E2E_PASSWORD);
  await page.getByRole('button', { name: '注册并进入工作台' }).click();
  // 进入工作台的标志:左侧导航 aside 渲染(登录校验完成后才挂载)
  await expect(page.locator('aside')).toBeVisible();
  return { username, displayName };
}

/** 以既有账号登录进入工作台(先切到登录页签,兼容注册页签残留)。 */
export async function loginAndEnter(page: Page, username: string): Promise<void> {
  await page.getByRole('button', { name: '教师登录' }).click();
  await page.getByPlaceholder('例如：teacher_li').fill(username);
  await page.locator('input[type="password"]').fill(E2E_PASSWORD);
  await page.getByRole('button', { name: '登录工作台' }).click();
  await expect(page.locator('aside')).toBeVisible();
}

/** 点击左侧导航项(侧边栏与顶栏存在同名按钮,限定 aside 作用域)。 */
export function navButton(page: Page, name: RegExp): Locator {
  return page.locator('aside').getByRole('button', { name });
}

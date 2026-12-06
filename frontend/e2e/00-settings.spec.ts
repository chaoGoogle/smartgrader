import { expect, test } from '@playwright/test';
import { E2E_PASSWORD } from './helpers';

/**
 * 设置页(引擎设置):固定用户名 e2e_settings_admin——
 * 首跑(e2e 空库)时按「首位注册自动管理员」晋升为 admin,走完整保存流;
 * 复跑或复用开发库时改为登录既有账号,按角色断言(管理员保存/教师只读)。
 * 本 spec 字母序最先运行,保证其余 spec 注册的用户不会抢先占掉 admin 位。
 */
const ADMIN_USER = 'e2e_settings_admin';

test('设置页:管理员带空格地址保存后规范化回显;普通教师为只读视图', async ({ page }) => {
  await page.goto('/');

  // 先尝试注册固定账号
  await page.getByRole('button', { name: '注册账号（首位为管理员）' }).click();
  await page.getByPlaceholder('例如：teacher_li').fill(ADMIN_USER);
  await page.getByPlaceholder('例如：李老师').fill('E2E 设置');
  await page.locator('input[type="password"]').fill(E2E_PASSWORD);
  await page.getByRole('button', { name: '注册并进入工作台' }).click();

  // 两种结局:注册成功直接进工作台,或 409 撞名后切登录页签复用同一密码
  const conflict = page.getByText('该用户名已被注册');
  const aside = page.locator('aside');
  await expect(conflict.or(aside)).toBeVisible({ timeout: 10_000 });
  if (await conflict.isVisible()) {
    await page.getByRole('button', { name: '教师登录' }).click();
    await page.getByRole('button', { name: '登录工作台' }).click();
    await expect(aside).toBeVisible();
  }

  // 进入引擎设置页(设置内容依赖 runtimeSettings 加载,断言可见即自动等待)
  await aside.getByRole('button', { name: /引擎设置/ }).click();
  // 设置页唯一的无 type 属性输入框 = PaddleOCR-VL 服务地址(token 为 password、Mock 为 checkbox)
  const urlInput = page.locator('input:not([type])');
  await expect(urlInput).toBeVisible();

  const isAdmin = await aside.getByText('系统管理员').isVisible();
  if (isAdmin) {
    // 带首尾空格的地址 → 后端 validate_outbound_url strip 后持久化 → 受控输入框回显规范地址
    await urlInput.fill('  http://127.0.0.1:9000/layout-parsing  ');
    await page.getByRole('button', { name: '保存配置' }).click();
    await expect(page.getByText('已保存飞桨 PaddleOCR-VL 与模型配置。')).toBeVisible();
    await expect(urlInput).toHaveValue('http://127.0.0.1:9000/layout-parsing');
  } else {
    // 普通教师:只读横幅 + 保存按钮禁用
    await expect(page.getByText('当前为普通教师只读视图')).toBeVisible();
    await expect(page.getByRole('button', { name: '保存配置' })).toBeDisabled();
  }
});

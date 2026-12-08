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

  // 免登录 UI：固定账号走 API 注册/登录（409 撞名复用同一密码），reload 换会话
  const reg = await page.request.post('/api/auth/register', {
    data: { username: ADMIN_USER, display_name: 'E2E 设置', password: E2E_PASSWORD },
  });
  if (!reg.ok()) {
    const login = await page.request.post('/api/auth/login', {
      data: { username: ADMIN_USER, password: E2E_PASSWORD },
    });
    expect(login.ok()).toBeTruthy();
  }
  await page.reload();
  const aside = page.locator('aside');
  await expect(aside).toBeVisible({ timeout: 10_000 });

  // 进入引擎设置页(设置内容依赖 runtimeSettings 加载,断言可见即自动等待)
  await aside.getByRole('button', { name: /引擎设置/ }).click();
  const urlInput = page.locator('#llm-base-url');
  await expect(urlInput).toBeVisible();

  const isAdmin = await aside.getByText('系统管理员').isVisible();
  if (isAdmin) {
    // 带首尾空格的地址 → 后端 validate_outbound_url strip 后持久化 → 受控输入框回显规范地址
    // 用无监听端口：保存只做 URL 规范化校验，后续用例判分时也能立即失败回退，避免真实推理拖慢 E2E
    await urlInput.fill('  http://127.0.0.1:65534/v1  ');
    await page.getByRole('button', { name: '保存配置' }).click();
    await expect(page.getByRole('status').first()).toHaveText('成功');
    await expect(urlInput).toHaveValue('http://127.0.0.1:65534/v1');
  } else {
    // 普通教师:只读横幅 + 保存按钮禁用
    await expect(page.getByText('当前为普通教师只读视图')).toBeVisible();
    await expect(page.getByRole('button', { name: '保存配置' })).toBeDisabled();
  }
});

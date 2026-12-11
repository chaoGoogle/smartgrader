import { expect, test } from '@playwright/test';

test.describe('Welcome 启动动画与开关持久化验收', () => {
  test('首次启动播放默认 Welcome 动画，可在设置页关闭（刷新不再生效）并随时重新预览', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/');

    // 1. 默认开启：启动即出现默认 Welcome 单线手写与四芒星开屏动画层
    const overlay = page.getByTestId('startup-intro-overlay');
    await expect(overlay).toBeVisible({ timeout: 8000 });
    await expect(overlay.locator('.boot-welcome-svg')).toBeVisible();
    await page.waitForTimeout(1200);
    await page.screenshot({
      path: '../../ui_shots/liquid_glass_08_startup_intro.png',
      fullPage: false,
      animations: 'allow',
    });

    // 2. 按 Esc 立即跳过启动动画
    await page.keyboard.press('Escape');
    await expect(overlay).toBeHidden({ timeout: 4000 });

    // 3. 进入「引擎设置」页关闭启动动画开关
    await page.locator('aside').getByRole('button', { name: /引擎设置/ }).click();
    await expect(page.getByText('界面体验与启动动画')).toBeVisible();
    const animCard = page.locator('.ant-card', { hasText: '界面体验与启动动画' });
    const animSwitch = animCard.getByRole('switch').first();
    await expect(animSwitch).toHaveAttribute('aria-checked', 'true');
    await animSwitch.click();
    await expect(animSwitch).toHaveAttribute('aria-checked', 'false');

    // 4. 刷新页面：关闭状态持久化，不再自动播放启动动画
    await page.reload();
    await expect(page.getByRole('heading', { name: '任务总览' })).toBeVisible({ timeout: 10000 });
    await expect(page.getByTestId('startup-intro-overlay')).toHaveCount(0);

    // 5. 回到设置页点击「立即预览动画」可随时重播，按 Esc / 点按钮可立即跳过
    await page.locator('aside').getByRole('button', { name: /引擎设置/ }).click();
    await page.getByRole('button', { name: '立即预览动画' }).click();
    await expect(page.getByTestId('startup-intro-overlay')).toBeVisible({ timeout: 4000 });
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('startup-intro-overlay')).toBeHidden({ timeout: 4000 });
  });
});

import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import { createDemoAssignment, registerAndEnter } from './helpers';

/** 上传夹具:48×32 渐变 PNG。 */
const FIXTURE = resolve(dirname(fileURLToPath(import.meta.url)), 'fixtures/e2e-sample-photo.png');

/**
 * 批量上传全链路：收图页导入学生名单 → 切「批量上传」→ 一次拖入两张照片进入待上传队列
 * → 逐张搜索绑定学生 → 确认批量上传（排队上传 + 自动一键判分）→ 两份提交入列。
 */
test('批量上传:导入名单 + 多学生绑定 + 排队上传一键判分', async ({ page }) => {
  await page.goto('/');
  await registerAndEnter(page, 'batch');
  await createDemoAssignment(page);
  await page.locator('aside').getByRole('button', { name: /收图与初评/ }).click();

  // 1. 导入学生名单（2 名学生）
  await page.getByRole('button', { name: '导入 / 更新名单' }).click();
  await page.getByPlaceholder(/每行：学号,姓名/).fill('202614,李思远\n202615,王五');
  await page.getByRole('button', { name: '保存名单' }).click();
  await expect(page.getByText(/学生名单（2）/)).toBeVisible();
  await expect(page.getByText(/未提交 2/)).toBeVisible();

  // 2. 切批量上传模式，一次加入两张照片 → 待上传队列
  await page.locator('.ant-segmented-item', { hasText: '批量上传' }).click();
  await page.locator('input[type="file"][multiple]').setInputFiles([FIXTURE, FIXTURE]);
  await expect(page.getByText(/待上传队列（2 张/)).toBeVisible();
  await expect(page.getByText('2 张待绑定学生')).toBeVisible();

  // 3. 逐张搜索绑定名单学生（键入过滤 + Enter 选中，规避下拉隐藏/portal 双份）
  const binds = page.getByRole('combobox', { name: /绑定学生/ });
  await expect(binds).toHaveCount(2);
  const pickBySearch = async (bindIdx: number, text: string) => {
    await binds.nth(bindIdx).click();
    await page.keyboard.type(text);
    await page.keyboard.press('Enter');
  };
  await pickBySearch(0, '李思远');
  await pickBySearch(1, '王五');
  await expect(page.getByText(/2 名学生/).first()).toBeVisible();

  // 4. 确认批量上传（勾选自动初评）→ 排队上传建提交 → 一键判分完成
  await page.getByRole('button', { name: /确认批量上传/ }).click();
  await expect(page.getByRole('status').first()).toHaveText('成功', { timeout: 45000 });
  await expect(page.getByText(/已提交答卷 \(2\)/)).toBeVisible();
  await expect(page.getByText(/分（初评）/).first()).toBeVisible();
});
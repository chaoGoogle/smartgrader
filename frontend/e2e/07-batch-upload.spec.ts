import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import { createDemoAssignment, registerAndEnter } from './helpers';

/** 上传夹具:48×32 渐变 PNG。 */
const FIXTURE = resolve(dirname(fileURLToPath(import.meta.url)), 'fixtures/e2e-sample-photo.png');
/** Excel 名单夹具：表头 学号|姓名 + 202616 赵六 / 202617 钱七。 */
const ROSTER_XLSX = resolve(dirname(fileURLToPath(import.meta.url)), 'fixtures/roster.xlsx');

/**
 * 批量上传全链路：收图页粘贴 + Excel 导入学生名单 → 切「批量上传」→ 一次拖入两张照片
 * 进入待上传队列 → 逐张搜索绑定学生 → 确认批量上传（排队上传 + 自动一键判分）→ 两份提交入列。
 */
test('批量上传:导入名单 + 多学生绑定 + 排队上传一键判分', async ({ page }) => {
  await page.goto('/');
  await registerAndEnter(page, 'batch');
  await createDemoAssignment(page);
  await page.locator('aside').getByRole('button', { name: /收图与初评/ }).click();

  // 1. 粘贴名单 2 人 + Excel 导入再合并 2 人（同学号覆盖、去重）
  await page.getByRole('button', { name: '导入 / 更新名单' }).click();
  await expect(page.getByRole('dialog')).toBeVisible();
  // 取消响应：弹窗关闭（回归——此前缺 onCancel，取消/右上角×/遮罩均无响应）
  await page.getByRole('button', { name: /取\s*消/ }).click();
  await expect(page.getByRole('dialog')).toBeHidden();
  await page.getByRole('button', { name: '导入 / 更新名单' }).click();
  await expect(page.getByRole('dialog')).toBeVisible();
  await page.getByPlaceholder(/每行：学号,姓名/).fill('202614,李思远\n202615,王五');
  await page.locator('input[type="file"][accept*=".xlsx"]').setInputFiles(ROSTER_XLSX);
  await expect(page.getByText(/解析到 2 名学生/)).toBeVisible();
  const rosterInput = page.getByPlaceholder(/每行：学号,姓名/);
  await expect(rosterInput).toHaveValue(/202616/);
  await expect(rosterInput).toHaveValue(/202617/);
  await page.getByRole('button', { name: '保存名单' }).click();
  await expect(page.getByText(/学生名单（4）/)).toBeVisible();
  await expect(page.getByText(/未提交 4/)).toBeVisible();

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
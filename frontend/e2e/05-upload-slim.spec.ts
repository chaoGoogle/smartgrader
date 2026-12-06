import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import { registerAndEnter } from './helpers';

/** 上传夹具:48×32 渐变 PNG(e2e/fixtures/make-sample-png.mjs 生成)。 */
const FIXTURE = resolve(dirname(fileURLToPath(import.meta.url)), 'fixtures/e2e-sample-photo.png');

/**
 * 上传瘦身:同一文件连传两次——
 * 第一次出瘦身日志(MB→KB/image/webp);第二次验证「重复选同一文件仍触发 change」
 * (round-11 修的 input value 重置)且服务端 SHA-256 去重显示「秒传」;
 * 最后学生提交(默认学号 202614/李思远)绑定进复核队列。
 */
test('上传瘦身:重复选同一文件 → 瘦身日志 + SHA-256 秒传 + 绑定提交', async ({ page }) => {
  await page.goto('/');
  await registerAndEnter(page, 'upload');
  await page.getByRole('button', { name: '+ 生成 408 示例任务' }).click();
  await expect(page.getByText(/四题示例任务/)).toBeVisible();

  await page.locator('aside').getByRole('button', { name: /批量收图/ }).click();
  const fileInput = page.locator('input[type="file"][multiple]');
  await expect(fileInput).toBeAttached();

  // 第一次上传:瘦身日志区出现,含体积对比与 WebP 编码信息
  await fileInput.setInputFiles(FIXTURE);
  await expect(page.getByText('最新上传瘦身与秒传记录')).toBeVisible();
  const logName = page.getByText(/e2e-sample-photo\.png/);
  await expect(logName.first()).toBeVisible();
  await expect(page.getByText(/MB → \d+KB \(image\/webp/)).toBeVisible();

  // 第二次选同一文件:input 已重置 value,change 正常触发 → 两条日志 + 秒传标记
  await fileInput.setInputFiles(FIXTURE);
  await expect(logName).toHaveCount(2);
  await expect(page.getByText(/SHA-256 秒传/).first()).toBeVisible();

  // 学生提交绑定:复核队列出现默认姓名「李思远」
  await page.locator('aside').getByRole('button', { name: /全量人工复核台/ }).click();
  await expect(page.getByRole('button', { name: /李思远/ })).toBeVisible();
});

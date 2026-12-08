import { expect, test } from '@playwright/test';
import { createDemoAssignment, registerAndEnter, seedShellSubmissions } from './helpers';

/**
 * seed 408 示例 → 进入复核:一键示例任务出现在列表顶部(id desc)
 * → 复核队列/学生按钮渲染 → 点击队列项切换当前审阅学生(中栏标题随动)。
 */
test('seed 408 示例 → 复核队列渲染 → 队列项切换学生', async ({ page }) => {
  await page.goto('/');
  await registerAndEnter(page, 'seed');

  // 通过公开 API 创建示例任务（原 seed-408-demo 端点已删除）
  await createDemoAssignment(page);
  const title = '计组期中手写大题（第 2–5 章）';
  await expect(page.locator('tbody tr.ant-table-row').first()).toContainText(title);

  // 补建两份学生提交并初评（seed 仅建任务骨架，不含假学生）
  await seedShellSubmissions(page);

  // 进入人工复核
  await page.getByRole('button', { name: /进入人工复核/ }).click();
  await expect(page.getByRole('heading', { name: '人工复核' })).toBeVisible();
  await expect(page.getByText(/复核队列/)).toBeVisible();

  // seed 自带两份提交:张小明(202601)与王雨桐(202629)
  const zhang = page.getByRole('button', { name: /张小明/ });
  const wang = page.getByRole('button', { name: /王雨桐/ });
  await expect(zhang).toBeVisible();
  await expect(wang).toBeVisible();

  // 切换:点队列项 → 中栏标题切到对应学生;再切回验证双向
  await wang.click();
  await expect(page.getByRole('heading', { name: /王雨桐 \(202629\)/ })).toBeVisible();
  await zhang.click();
  await expect(page.getByRole('heading', { name: /张小明 \(202601\)/ })).toBeVisible();
});

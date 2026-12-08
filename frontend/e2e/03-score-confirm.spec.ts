import { expect, test } from '@playwright/test';
import { registerAndEnter, seedShellSubmissions } from './helpers';

/**
 * 打分终审:number 框草稿态(第十二轮 round-11 修复——清空显空、再输入不拼 "012")
 * → 终审总分=各分数框之和 → 确认终审 → 状态提示 + 待审数 2→1 + 自动切到下一份待审。
 */
test('复核台打分:草稿态输入框 + 终审确认自动切下一份', async ({ page }) => {
  await page.goto('/');
  await registerAndEnter(page, 'score');
  await page.getByRole('button', { name: '导入 408 示例' }).first().click();
  await expect(page.getByText(/已导入《计算机组成原理》/)).toBeVisible();
  await seedShellSubmissions(page);
  await page.getByRole('button', { name: /进入人工复核/ }).click();

  const spinbuttons = page.getByRole('spinbutton');
  await expect(spinbuttons.first()).toBeVisible();

  // 草稿态:清空 → 显空串(修复前会显 0);再逐字输入 → 不拼前导 0
  const first = spinbuttons.first();
  await first.fill('');
  await expect(first).toHaveValue('');
  await first.pressSequentially('12');
  await expect(first).toHaveValue('12');

  // 终审总分 = 全部题分数框当前值之和(数值态与草稿态同步)
  const count = await spinbuttons.count();
  const values: string[] = [];
  for (let i = 0; i < count; i += 1) values.push(await spinbuttons.nth(i).inputValue());
  const expected = Number(values.reduce((acc, v) => acc + (Number(v) || 0), 0).toFixed(1));
  await expect(page.getByText(/终审总分/)).toContainText(String(expected));

  // 初始待审 2 份
  const aside = page.locator('aside');
  await expect(aside.getByText('2 待审')).toBeVisible();

  // 确认终审 → 成功提示 + 自动切到另一份待审 + 待审数降为 1
  const heading = page.getByRole('heading', { name: /202601|202629/ });
  const before = await heading.innerText();
  await page.getByRole('button', { name: /确认终审并切换下一份/ }).click();
  await expect(page.getByText(/的人工终审确认/)).toBeVisible();
  await expect(aside.getByText('1 待审')).toBeVisible();
  await expect(heading).not.toHaveText(before);
});

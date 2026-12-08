import { expect, test } from '@playwright/test';
import { registerAndEnter, seedShellSubmissions } from './helpers';

/**
 * L3 清单联动:切到画图题视图 → 勾选全部核查项 → 「本题得分」重算为 min(满分, 总分)
 * → 全部取消勾选 → 回落 0(round-11 修的 toggleL3Check 纯净 updater 路径)。
 * seed 的 L3 清单为 5 项 × 5 分(满分 25),points 从 DOM 解析以免写死。
 */
test('L3 核查清单:勾选全量重算 min(满分,总分),取消回落 0', async ({ page }) => {
  await page.goto('/');
  await registerAndEnter(page, 'l3');
  await page.getByRole('button', { name: '导入 408 示例' }).first().click();
  await expect(page.getByText(/已导入《计算机组成原理》/)).toBeVisible();
  await seedShellSubmissions(page);
  await page.getByRole('button', { name: /进入人工复核/ }).click();

  // 切到 L3 画图题双图对照视图
  await page.getByRole('button', { name: '画图题对照' }).click();
  const scoreEl = page.getByText(/本题得分/);
  await expect(scoreEl).toBeVisible();

  // 解析「本题得分：X / 满分」(冒号为全角,正则两者兼容)
  const m = (await scoreEl.innerText()).match(/本题得分[:：]\s*(\d+(?:\.\d+)?) \/ (\d+(?:\.\d+)?)/);
  expect(m).not.toBeNull();
  const maxScore = Number(m?.[2]);

  const boxes = page.getByRole('checkbox');
  const n = await boxes.count();
  expect(n).toBe(5); // L3 清单 5 项

  // 从 DOM 累加各项分值("+N" 或 "+N 分" 徽标,「分」字后缀在并行重构中可能缺席)
  let total = 0;
  for (let i = 0; i < n; i += 1) {
    const pm = (await boxes.nth(i).locator('..').innerText()).match(/\+(\d+(?:\.\d+)?)(?:\s*分)?/);
    total += Number(pm?.[1] ?? 0);
  }
  const expectedAll = Math.min(maxScore, Number(total.toFixed(1)));

  // 勾选全部未勾项 → 得分 = min(满分, 总分)
  for (let i = 0; i < n; i += 1) {
    if (!(await boxes.nth(i).isChecked())) await boxes.nth(i).check();
  }
  await expect(scoreEl).toContainText(`${expectedAll} /`);

  // 全部取消 → 回落 0
  for (let i = 0; i < n; i += 1) await boxes.nth(i).uncheck();
  await expect(scoreEl).toContainText('0 /');
});

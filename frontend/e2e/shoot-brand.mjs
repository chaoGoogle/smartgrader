/**
 * 品牌截图：计算机组成与结构作业批改系统——总览（侧边栏品牌）+ 新建任务弹窗（默认课程 + 计组示例题勾选）。
 * 前置：后端 :8000 与前端 :5173 已运行。用法：node e2e/shoot-brand.mjs
 */
import { chromium } from '@playwright/test';

const OUT = 'F:/ocr/ui_shots';
const browser = await chromium.launch();
const ctx = await browser.newContext({
  viewport: { width: 1440, height: 900 },
  deviceScaleFactor: 2,
});
const page = await ctx.newPage();
await page.goto('http://localhost:5173');
await page.waitForSelector('aside', { timeout: 20000 });

// 08a 总览：侧边栏品牌「计算机组成与结构 / 作业批改系统」
await page.screenshot({ path: `${OUT}/08a_系统界面_计算机组成与结构作业批改系统.png` });
console.log('✓ 08a 总览（品牌）');

// 08b 新建任务弹窗：默认课程「计算机组成与结构」+ 计组经典示例题勾选
await page.getByRole('button', { name: /新建任务/ }).first().click();
await page.waitForTimeout(400);
await page.screenshot({ path: `${OUT}/08b_新建任务_默认计组课程与示例题.png` });
console.log('✓ 08b 新建任务弹窗');

await browser.close();
/**
 * UI 截图脚本(样式比对用):
 * 前置:后端 :8000 与前端 :5173 已运行(uvicorn + vite dev)。
 * 流程:管理员登录(失败则注册兜底)→ 一键 seed 408 示例 → 六页面全页截图
 * (1440x900 @2x,宽 2880,与仓库根参照图同规格)→ F:\ocr\ui_shots\。
 * 用法:node e2e/shoot-ui.mjs(或 npm run shoot:ui)
 */
import { mkdirSync } from 'node:fs';
import { chromium } from '@playwright/test';

const OUT = 'F:/ocr/ui_shots';
const PW = 'e2e-pass-123';
mkdirSync(OUT, { recursive: true });

const browser = await chromium.launch();
const ctx = await browser.newContext({
  viewport: { width: 1440, height: 900 },
  deviceScaleFactor: 2,
});
const page = await ctx.newPage();
await page.goto('http://localhost:5173');

/** 等待首屏(登录表单或已登录 aside)。 */
await page.waitForSelector('form, aside', { timeout: 20000 });

const nav = (name) => page.locator('aside').getByRole('button', { name });

async function enterWorkbench() {
  // 优先复用既有管理员(00-settings spec 的固定账号);失败则注册新教师兜底
  await page.getByPlaceholder('例如：teacher_li').fill('e2e_settings_admin');
  await page.locator('input[type="password"]').fill(PW);
  await page.getByRole('button', { name: '登录工作台' }).click();
  const ok = await page.waitForSelector('aside', { timeout: 8000 }).then(() => true).catch(() => false);
  if (!ok) {
    await page.getByRole('button', { name: '注册账号（首位为管理员）' }).click();
    await page.getByPlaceholder('例如：teacher_li').fill(`shots_${Date.now()}`);
    await page.getByPlaceholder('例如：李老师').fill('截图教师');
    await page.locator('input[type="password"]').fill(PW);
    await page.getByRole('button', { name: '注册并进入工作台' }).click();
    await page.waitForSelector('aside', { timeout: 8000 });
  }
}

await enterWorkbench();

// 一键创建示例任务(由公开 API 构造,原 seed-408-demo 端点已删除)
const demoRes = await page.request.post('/api/assignments', {
  data: {
    title: '计组期中手写大题（第 2–5 章）',
    course_name: '计算机组成原理 (408)',
    total_score: 100,
  },
});
if (!demoRes.ok()) throw new Error(`创建示例任务失败: ${demoRes.status()}`);
await page.reload();
await page.waitForTimeout(800); // 列表渲染稳定

/** 全页截图(2880 宽,与参照图同规格);先回顶,防 sticky 侧栏随滚动偏移。 */
const shoot = async (file) => {
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.waitForTimeout(250);
  await page.screenshot({ path: `${OUT}/${file}`, fullPage: true });
  console.log(`✓ ${file}`);
};

// 01 任务总览(默认页)
await shoot('01_任务总览.png');

// 02a 逐题标准:选 Q2(Cache 直接映射三格框,对应参照 02a 的 L1 图框态)
await nav(/逐题评价标准/).click();
await page.getByText('Cache 直接映射三格框与总容量').click();
await page.waitForTimeout(400);
await shoot('02a_逐题标准_L1_Cache图框与文字.png');

// 02b 逐题标准:Q3(原码一位乘双栏竖式,L2 竖式态)
await page.getByText('原码一位乘双栏竖式').click();
await page.waitForTimeout(400);
await shoot('02b_逐题标准_L2_原码一位乘竖式.png');

// 02c 逐题标准:Q4(字位同时扩展及 CPU 连接图,L3 反推清单态)
await page.getByText('字位同时扩展及 CPU 连接图').click();
await page.waitForTimeout(400);
await shoot('02c_逐题标准_L3_图3.13标准图反推清单.png');

// 03 批量收图与多引擎队列
await nav(/批量收图与初评/).click();
await page.waitForTimeout(400);
await shoot('03_批量收图与多引擎队列.png');

// 04a 全量人工复核台(首份待审答卷,视图 A 整卷+L2 逐位验算)
await nav(/全量人工复核台/).click();
await page.waitForTimeout(400);
await shoot('04a_全量人工复核台_L2竖式逐位验算.png');

// 04b 复核台视图 B:L3 画图题双图对照清单快批
await page.getByRole('button', { name: 'L3 画图题：双图对照清单快批' }).click();
await page.waitForTimeout(400);
await shoot('04b_全量人工复核台_L3画图双图对照快批.png');

// 05 学情诊断与成绩签发
await nav(/学情与成绩签发/).click();
await page.waitForTimeout(400);
await shoot('05_学情诊断与成绩签发.png');

// 06 L1/L2/L3 引擎与合规设置
await nav(/引擎设置/).click();
await page.waitForTimeout(400);
await shoot('06_L1-L3引擎与合规设置.png');

await browser.close();
console.log('全部 9 张截图完成 →', OUT);
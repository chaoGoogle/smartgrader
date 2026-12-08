/**
 * 全 UI 巡检：遍历 6 页面 + 关键状态（新建弹窗、批量队列、复核整卷/OCR/画图对照、侧边栏折叠），
 * 在 1440 / 1280 两种视口下测量：
 *  - 页面横向溢出（scrollWidth > clientWidth）
 *  - 可见元素右缘越出视口（排除滚动容器内）
 *  - flex 行内相邻兄弟节点重叠（错位特征）
 * 输出报告；1440 下另存 09_*.png 截图。用法：node e2e/audit-ui.mjs
 */
import { readFileSync } from 'node:fs';
import { chromium } from '@playwright/test';

const OUT = 'F:/ocr/ui_shots';
const FIXTURE_FILE = 'e2e/fixtures/e2e-sample-photo.png';
const FIXTURE = readFileSync(FIXTURE_FILE).toString('base64');
const browser = await chromium.launch();
const report = [];

async function setup(width, tag) {
  const ctx = await browser.newContext({
    baseURL: 'http://localhost:5173',
    viewport: { width, height: 900 },
    deviceScaleFactor: 1,
  });
  const page = await ctx.newPage();
  await page.goto('http://localhost:5173');
  await page.waitForSelector('aside', { timeout: 20000 });
  const username = `audit_${tag}_${Date.now()}`;
  const res = await page.request.post('/api/auth/register', {
    data: { username, display_name: 'UI 巡检', password: 'e2e-pass-123' },
  });
  if (!res.ok()) throw new Error(`register ${res.status()}`);
  await page.reload();
  await page.waitForSelector('aside');

  // 建任务 + 2 题（L1 / L3）+ 1 份带图提交并初评，保证各页有内容
  const asgRes = await page.request.post('/api/assignments', {
    data: { title: 'UI 巡检任务', course_name: '计算机组成与结构', total_score: 45 },
  });
  const asg = await asgRes.json();
  const questions = [
    {
      order_index: 1, question_no: '第 1 题', title: 'CISC 与 RISC 对比', capability_tier: 'L1_TEXT',
      max_score: 20, reference_image_id: null, diagram_as_scoring_point: false, verifier_plugin: null,
      verifier_params_json: {},
      checklist_items_json: [
        { id: 't1', label: '指令复杂度与字长', desc: 'CISC 复杂变长 vs RISC 精简定长', points: 10, mode: 'l1_semantic' },
        { id: 't2', label: '控制器实现方式', desc: 'CISC 微程序为主 vs RISC 硬布线为主', points: 10, mode: 'l1_semantic' },
      ],
      custom_prompt: '', standard_answer: 'CISC 变长微程序；RISC 定长硬布线',
    },
    {
      order_index: 2, question_no: '第 2 题', title: '图 3.13 存储器扩展', capability_tier: 'L3_CIRCUIT_DRAWING',
      max_score: 25, reference_image_id: null, diagram_as_scoring_point: true, verifier_plugin: null,
      verifier_params_json: {},
      checklist_items_json: [
        { id: 'c1', label: '[AI预检] 芯片数量与规格', desc: '8 片 16K×4 分组', points: 15, mode: 'ai_precheck' },
        { id: 'c2', label: '[目视核线] /CS 片选连线', desc: '译码器输出接各组 /CS', points: 10, mode: 'human_visual' },
      ],
      custom_prompt: '', standard_answer: '8 片分 4 组，译码器接 A15/A14',
    },
  ];
  for (const q of questions) {
    const qr = await page.request.post(`/api/assignments/${asg.id}/questions`, { data: q });
    if (!qr.ok()) throw new Error(`question ${qr.status()}`);
  }
  // 压力态：补到 12 题，验证题目列表内部滚动不撑破布局
  for (let i = 3; i <= 12; i += 1) {
    const qr = await page.request.post(`/api/assignments/${asg.id}/questions`, {
      data: {
        order_index: i,
        question_no: `第 ${i} 题`,
        title: `压力测试题目 ${i}（Cache 直接映射与位宽推导）`,
        capability_tier: 'L1_TEXT',
        max_score: 10,
        reference_image_id: null,
        diagram_as_scoring_point: false,
        verifier_plugin: null,
        verifier_params_json: {},
        checklist_items_json: [],
        custom_prompt: '',
        standard_answer: '',
      },
    });
    if (!qr.ok()) throw new Error(`question ${i} ${qr.status()}`);
  }
  const img = await page.evaluate(async (b64) => {
    const bin = atob(b64);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i += 1) bytes[i] = bin.charCodeAt(i);
    const fd = new FormData();
    fd.append('file', new Blob([bytes], { type: 'image/png' }), 'audit.png');
    const r = await fetch('/api/images/upload', { method: 'POST', body: fd });
    return r.json();
  }, FIXTURE);
  const subRes = await page.request.post(`/api/assignments/${asg.id}/submissions`, {
    data: { student_no: '202601', student_name: '巡检生', page_image_ids: [img.asset_id] },
  });
  if (!subRes.ok()) throw new Error(`submission ${subRes.status()}`);
  const gr = await page.request.post(`/api/assignments/${asg.id}/grade`);
  if (!gr.ok()) throw new Error(`grade ${gr.status()}`);
  await page.reload();
  await page.waitForSelector('aside');
  return { ctx, page };
}

const MEASURE = `(() => {
  const vw = window.innerWidth;
  const issues = [];
  const doc = document.documentElement;
  if (doc.scrollWidth > vw + 2) issues.push('PAGE-X-SCROLL ' + doc.scrollWidth + ' > ' + vw);
  const visible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 4 || r.height < 4) return false;
    const st = getComputedStyle(el);
    return st.visibility !== 'hidden' && st.display !== 'none';
  };
  const inScrollX = (el) => {
    let p = el.parentElement;
    while (p && p !== document.body) {
      const st = getComputedStyle(p);
      if (st.overflowX === 'auto' || st.overflowX === 'scroll') return true;
      p = p.parentElement;
    }
    return false;
  };
  for (const el of document.querySelectorAll('body *')) {
    if (!visible(el) || inScrollX(el)) continue;
    const r = el.getBoundingClientRect();
    if (r.right > vw + 2) {
      issues.push('OUT-R ' + el.tagName + '.' + String(el.className).slice(0, 40) + ' right=' + Math.round(r.right));
    }
  }
  for (const el of document.querySelectorAll('main *')) {
    const st = getComputedStyle(el);
    if (st.display !== 'flex' || st.flexWrap !== 'nowrap') continue;
    const kids = [...el.children].filter((c) => {
      const r = c.getBoundingClientRect();
      const cs = getComputedStyle(c);
      // 绝对/相对定位层（antd 搜索框、箭头、segmented 滑块）不计入重叠误报
      return r.width > 4 && visible(c) && cs.position !== 'absolute' && cs.position !== 'relative';
    });
    for (let i = 1; i < kids.length; i += 1) {
      const a = kids[i - 1].getBoundingClientRect();
      const b = kids[i].getBoundingClientRect();
      if (b.left < a.right - 2 && a.top < b.bottom - 2 && b.top < a.bottom - 2) {
        issues.push('OVERLAP ' + String(kids[i - 1].className).slice(0, 30) + ' ∩ ' + String(kids[i].className).slice(0, 30));
      }
    }
  }
  // 信息项：内部纵向滚动容器（题目列表压力态应在此出现，属预期）
  const scrolls = [...document.querySelectorAll('main *')]
    .filter((el) => {
      const st = getComputedStyle(el);
      return (st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 4;
    })
    .map(
      (el) =>
        el.tagName + '.' + String(el.className).slice(0, 36) + ' (' + el.scrollHeight + '>' + el.clientHeight + ')',
    )
    .slice(0, 6);
  return { issues: issues.slice(0, 12), scrolls };
})()`;

async function audit(page, label, width) {
  const res = await page.evaluate(MEASURE);
  report.push({ width, label, issues: res.issues, scrolls: res.scrolls });
}

for (const width of [1440, 1280, 1024]) {
  const { ctx, page } = await setup(width, width);
  const nav = (name) => page.locator('aside').getByRole('button', { name });

  await audit(page, '任务总览', width);

  await page.getByRole('button', { name: /新建任务/ }).first().click();
  await page.waitForTimeout(350);
  await audit(page, '总览-新建任务弹窗', width);
  if (width === 1440) await page.screenshot({ path: `${OUT}/09a_新建任务弹窗.png` });
  await page.getByRole('button', { name: /取\s*消/ }).click();

  await nav(/题目与标准/).click();
  await page.waitForTimeout(350);
  await audit(page, '题目与标准', width);
  if (width === 1440) await page.screenshot({ path: `${OUT}/09b_题目与标准.png` });

  await nav(/收图与初评/).click();
  await page.waitForTimeout(350);
  await audit(page, '收图与初评-按学生', width);

  await page.locator('.ant-segmented-item', { hasText: '批量上传' }).click();
  await page.locator('input[type="file"][multiple]').setInputFiles([FIXTURE_FILE, FIXTURE_FILE]);
  await page.waitForTimeout(300);
  await audit(page, '收图与初评-批量队列', width);
  if (width === 1440) await page.screenshot({ path: `${OUT}/09c_批量上传队列.png` });

  await nav(/人工复核/).click();
  await page.waitForTimeout(400);
  await audit(page, '人工复核-整卷', width);
  if (width === 1440) await page.screenshot({ path: `${OUT}/09d_人工复核整卷.png` });

  await page.locator('.ant-segmented-item', { hasText: 'OCR 原文' }).click();
  await page.waitForTimeout(300);
  await audit(page, '人工复核-OCR原文', width);

  await page.locator('.ant-segmented-item', { hasText: '画图题对照' }).click();
  await page.waitForTimeout(350);
  await audit(page, '人工复核-画图对照', width);

  await nav(/学情与导出/).click();
  await page.waitForTimeout(350);
  await audit(page, '学情与导出', width);

  await nav(/引擎设置/).click();
  await page.waitForTimeout(350);
  await audit(page, '引擎设置', width);

  // 侧边栏折叠态
  await page.getByRole('button', { name: '收起侧边栏' }).click();
  await page.waitForTimeout(300);
  await audit(page, '侧边栏折叠', width);

  await ctx.close();
}

await browser.close();

let bad = 0;
for (const r of report) {
  if (r.issues.length) {
    bad += 1;
    console.log(`✗ ${r.width}px ${r.label}:`);
    for (const i of r.issues) console.log(`    ${i}`);
  } else {
    console.log(`✓ ${r.width}px ${r.label}`);
  }
  for (const s of r.scrolls) console.log(`    · 内部滚动 ${s}`);
}
console.log(bad === 0 ? '全部 UI 无溢出/重叠' : `${bad} 处待修`);
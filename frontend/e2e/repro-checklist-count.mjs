/**
 * 复现：参考图上传/删除对采分核查清单数量的影响。
 * 用法：node e2e/repro-checklist-count.mjs
 */
import { readFileSync } from 'node:fs';
import { chromium } from '@playwright/test';

const FIXTURE = readFileSync('e2e/fixtures/e2e-sample-photo.png').toString('base64');
const browser = await chromium.launch();
const ctx = await browser.newContext({
  baseURL: 'http://localhost:5173',
  viewport: { width: 1440, height: 900 },
});
const page = await ctx.newPage();
await page.goto('http://localhost:5173');
await page.waitForSelector('aside');
const username = `repro_${Date.now()}`;
const reg = await page.request.post('/api/auth/register', {
  data: { username, display_name: '复现', password: 'e2e-pass-123' },
});
if (!reg.ok()) throw new Error(`register ${reg.status()}`);
await page.reload();
await page.waitForSelector('aside');

const asgRes = await page.request.post('/api/assignments', {
  data: { title: '清单计数复现', course_name: '计算机组成与结构', total_score: 20 },
});
const asg = await asgRes.json();
const qRes = await page.request.post(`/api/assignments/${asg.id}/questions`, {
  data: {
    order_index: 1, question_no: '第 1 题', title: 'CISC 与 RISC 对比', capability_tier: 'L1_TEXT',
    max_score: 20, reference_image_id: null, diagram_as_scoring_point: false, verifier_plugin: null,
    verifier_params_json: {},
    checklist_items_json: [
      { id: 't1', label: '指令复杂度与字长', desc: 'CISC 复杂变长 vs RISC 精简定长', points: 5, mode: 'l1_semantic' },
      { id: 't2', label: '控制器实现方式', desc: 'CISC 微程序为主 vs RISC 硬布线为主', points: 5, mode: 'l1_semantic' },
    ],
    custom_prompt: '', standard_answer: '',
  },
});
if (!qRes.ok()) throw new Error(`question ${qRes.status()}`);
await page.reload();
await page.waitForSelector('aside');
await page.locator('aside').getByRole('button', { name: /题目与标准/ }).click();
await page.waitForTimeout(400);

const count = async () => {
  const t = await page.getByText(/采分核查清单 \(\d+\)/).first().innerText();
  return t;
};

console.log('初始（2 项自定义清单）:', await count());

// 上传参考图
const png = await page.evaluate(async (b64) => {
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i += 1) bytes[i] = bin.charCodeAt(i);
  const fd = new FormData();
  fd.append('file', new Blob([bytes], { type: 'image/png' }), 'ref.png');
  const input = document.querySelector('input[type="file"][accept="image/*"]');
  return input ? 'input-found' : 'input-missing';
}, FIXTURE);
console.log('ref input:', png);
await page.locator('input[type="file"][accept="image/*"]').setInputFiles({
  name: 'ref.png',
  mimeType: 'image/png',
  buffer: Buffer.from(FIXTURE, 'base64'),
});
await page.waitForTimeout(1200);
console.log('上传参考图后:', await count());

// 删除标准参考图
await page.getByRole('button', { name: /删除标准图/ }).click();
await page.waitForTimeout(300);
await page.getByRole('button', { name: /删\s*除/ }).last().click();
await page.waitForTimeout(1000);
console.log('删除参考图后:', await count());

// 空清单题目：上传/删除参考图均不改动清单（仅「AI 分析采分点」推导）
const q2Res = await page.request.post(`/api/assignments/${asg.id}/questions`, {
  data: {
    order_index: 2, question_no: '第 2 题', title: '空清单题', capability_tier: 'L1_TEXT',
    max_score: 10, reference_image_id: null, diagram_as_scoring_point: false, verifier_plugin: null,
    verifier_params_json: {}, checklist_items_json: [], custom_prompt: '', standard_answer: '',
  },
});
if (!q2Res.ok()) throw new Error(`q2 ${q2Res.status()}`);
await page.reload();
await page.waitForSelector('aside');
await page.locator('aside').getByRole('button', { name: /题目与标准/ }).click();
await page.getByText('空清单题').click();
await page.waitForTimeout(400);
console.log('空清单题初始:', await count());
await page.locator('input[type="file"][accept="image/*"]').setInputFiles({
  name: 'ref.png',
  mimeType: 'image/png',
  buffer: Buffer.from(FIXTURE, 'base64'),
});
await page.waitForTimeout(1200);
console.log('空清单题上传参考图后（应保持 0，不再补位预置）:', await count());

// 一键删除：切回第 1 题（2 项清单）→ 点「一键删除」→ Popconfirm 确认 → 0
await page.getByRole('button', { name: /CISC/ }).first().click();
await page.waitForTimeout(400);
console.log('切回第 1 题（应 2 项）:', await count());
await page.getByRole('button', { name: /一键删除/ }).click();
await page.waitForTimeout(300);
await page.getByRole('button', { name: /删\s*除/ }).last().click();
await page.waitForTimeout(400);
console.log('一键删除确认后（应 0）:', await count());

await browser.close();
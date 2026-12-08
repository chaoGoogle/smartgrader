/**
 * 一次性截图脚本：得分点明细面板 + OCR 证据颜色加重 + 一键 AI 复测按钮。
 * 前置：后端 :8000（e2e 库 + 罐头转写）与前端 :5173 已运行。
 * 用法：node e2e/shoot-score-points.mjs → F:/ocr/ui_shots/07_*.png
 */
import { mkdirSync } from 'node:fs';
import { chromium, expect } from '@playwright/test';

const OUT = 'F:/ocr/ui_shots';
mkdirSync(OUT, { recursive: true });

const browser = await chromium.launch();
const ctx = await browser.newContext({
  baseURL: 'http://localhost:5173',
  viewport: { width: 1600, height: 1000 },
  deviceScaleFactor: 2,
});
const page = await ctx.newPage();
await page.goto('http://localhost:5173');
await page.waitForSelector('aside', { timeout: 20000 });

// 新教师会话
const username = `shots_sp_${Date.now()}`;
const reg = await page.request.post('/api/auth/register', {
  data: { username, display_name: '截图教师', password: 'e2e-pass-123' },
});
if (!reg.ok()) throw new Error(`register failed: ${reg.status()}`);
await page.reload();
await page.waitForSelector('aside');

// 建 3 题示例任务（L1 简答 / Cache / L2 竖式）+ 上传样例图 + 初评
const asgRes = await page.request.post('/api/assignments', {
  data: { title: '得分点明细演示任务', course_name: '计算机组成原理 (408)', total_score: 75 },
});
const asg = await asgRes.json();
const questions = [
  {
    order_index: 1,
    question_no: '第 1 题（简答）',
    title: 'CISC 与 RISC 对比简答题',
    capability_tier: 'L1_TEXT',
    max_score: 20,
    diagram_as_scoring_point: false,
    checklist_items_json: [
      { id: 't1', label: '指令复杂度与字长', desc: 'CISC 复杂变长 vs RISC 精简定长', points: 5, mode: 'l1_semantic' },
      { id: 't2', label: '控制器实现方式', desc: 'CISC 微程序为主 vs RISC 硬布线为主', points: 5, mode: 'l1_semantic' },
      { id: 't3', label: '访存方式', desc: 'CISC 多指令访存 vs RISC 仅 Load/Store', points: 5, mode: 'l1_semantic' },
      { id: 't4', label: '通用寄存器数量', desc: 'CISC 寄存器少 vs RISC 通用寄存器多', points: 5, mode: 'l1_semantic' },
    ],
    custom_prompt: '',
    standard_answer: 'CISC 变长、微程序；RISC 定长、硬布线',
  },
  {
    order_index: 2,
    question_no: '第 2 题（Cache）',
    title: 'Cache 直接映射三格地址结构与总容量',
    capability_tier: 'L1_DIAGRAM_CALC',
    max_score: 25,
    diagram_as_scoring_point: true,
    verifier_plugin: 'cache_direct_map',
    verifier_params_json: {
      main_mem_addr_bits: 32, word_size_bits: 32, words_per_block: 4,
      cache_data_words: 4096, write_back: true,
    },
    checklist_items_json: [],
    custom_prompt: '',
  },
  {
    order_index: 3,
    question_no: '第 3 题（原码乘）',
    title: '原码一位乘双栏竖式（X=+0.1101, Y=+0.1011）',
    capability_tier: 'L2_BINARY_VERTICAL',
    max_score: 30,
    diagram_as_scoring_point: false,
    verifier_plugin: 'sign_mag_mul',
    verifier_params_json: { x: '+0.1101', y: '+0.1011', guard_bits: 2 },
    checklist_items_json: [],
    custom_prompt: '',
  },
];
for (const q of questions) {
  const qRes = await page.request.post(`/api/assignments/${asg.id}/questions`, { data: q });
  if (!qRes.ok()) throw new Error(`question failed: ${qRes.status()}`);
}

// 上传样例图并绑定提交（页面内 fetch + FormData，走真实会话 Cookie）
const { readFileSync } = await import('node:fs');
const pngB64 = readFileSync('e2e/fixtures/e2e-sample-photo.png').toString('base64');
const img = await page.evaluate(async (b64) => {
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i += 1) bytes[i] = bin.charCodeAt(i);
  const fd = new FormData();
  fd.append('file', new Blob([bytes], { type: 'image/png' }), 'sample.png');
  const res = await fetch('/api/images/upload', { method: 'POST', body: fd });
  return { status: res.status, body: await res.json() };
}, pngB64);
if (img.status !== 200 || !img.body.asset_id) {
  console.log('upload debug:', img.status, JSON.stringify(img.body));
  throw new Error(`upload failed: ${img.status}`);
}
const subRes = await page.request.post(`/api/assignments/${asg.id}/submissions`, {
  data: { student_no: '202601', student_name: '张小明', page_image_ids: [img.body.asset_id] },
});
if (!subRes.ok()) {
  console.log('submission debug:', subRes.status(), await subRes.text());
  throw new Error(`submission failed: ${subRes.status()}`);
}
const gradeRes = await page.request.post(`/api/assignments/${asg.id}/grade`);
if (!gradeRes.ok()) throw new Error(`grade failed: ${gradeRes.status()}`);

await page.reload();
await page.waitForSelector('aside');
await page.locator('aside').getByRole('button', { name: /人工复核/ }).click();
await page.waitForTimeout(500);

// 整卷复核：右栏得分点明细 + 底部一键复测按钮
await expect(page.getByText(/得分点明细（\d+）/).first()).toBeVisible({ timeout: 8000 });
await expect(page.getByRole('button', { name: 'AI 复测本份' })).toBeVisible();
await expect(page.getByRole('button', { name: '一键 AI 复测（全班）' })).toBeVisible();
await expect(page.getByText(/OCR 证据：/).first()).toBeVisible();
await page.screenshot({ path: `${OUT}/07a_复核台_得分点明细与一键复测.png`, fullPage: true });
console.log('✓ 07a 整卷复核（右栏得分点明细 + AI 复测本份按钮）');

// 切 OCR 原文视图：颜色加重 + 图例（antd Segmented 为 radio label，用文本定位）
await page.locator('.ant-segmented-item', { hasText: 'OCR 原文' }).click();
await page.waitForTimeout(400);
await expect(page.getByText('颜色图例')).toBeVisible();
const markCount = await page.locator('mark').count();
if (markCount === 0) throw new Error('OCR 原文视图中没有得分点颜色加重 mark');
console.log(`  mark 高亮片段数：${markCount}`);
await page.screenshot({ path: `${OUT}/07b_复核台_OCR得分点颜色加重.png`, fullPage: true });
console.log('✓ 07b OCR 原文（得分点证据颜色加重 + 图例）');

// AI 复测本份：新路由 POST /api/submissions/{id}/regrade 全栈走通
await page.getByRole('button', { name: 'AI 复测本份' }).click();
await expect(page.getByRole('status').first()).toContainText('本份 AI 复测完成', { timeout: 20000 });
console.log('✓ AI 复测本份（单份路由）成功提示');

// 一键 AI 复测（全班）点击效果
await page.getByRole('button', { name: '一键 AI 复测（全班）' }).click();
await expect(page.getByRole('status').first()).toContainText('AI 复测完成', { timeout: 20000 });
await page.waitForTimeout(600);
await page.screenshot({ path: `${OUT}/07c_一键AI复测全班完成提示.png`, fullPage: true });
console.log('✓ 07c 一键 AI 复测（全班）完成');

await browser.close();
console.log('截图完成 →', OUT);
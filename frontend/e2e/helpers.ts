import { Locator, Page, expect } from '@playwright/test';

/** 统一测试密码(≥8 位满足注册校验)。 */
export const E2E_PASSWORD = 'e2e-pass-123';

/**
 * 注册新用户并进入工作台。
 * 用户名带 spec 标签 + 时间戳,保证复用 e2e 库时也不撞名(409)。
 */
export async function registerAndEnter(
  page: Page,
  tag: string,
): Promise<{ username: string; displayName: string }> {
  const username = `e2e_${tag}_${Date.now()}`;
  const displayName = `E2E ${tag}`;
  // 免登录 UI 后改走 API 注册：响应 Cookie 写入同一 jar，reload 后即以新身份进工作台
  const res = await page.request.post('/api/auth/register', {
    data: { username, display_name: displayName, password: E2E_PASSWORD },
  });
  expect(res.ok()).toBeTruthy();
  await page.reload();
  await expect(page.locator('aside')).toBeVisible();
  return { username, displayName };
}

/** 以既有账号登录进入工作台（API 登录 + reload 换会话）。 */
export async function loginAndEnter(page: Page, username: string): Promise<void> {
  const res = await page.request.post('/api/auth/login', {
    data: { username, password: E2E_PASSWORD },
  });
  expect(res.ok()).toBeTruthy();
  await page.reload();
  await expect(page.locator('aside')).toBeVisible();
}

/**
 * 通过公开 API 创建 4 题示例任务（L1 简答 / L1 Cache / L2 原码乘 / L3 画图）。
 * 原后端 seed-408-demo 端点已删除，这里用测试夹具自行构造。
 */
const DEMO_QUESTIONS = [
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
  },
  {
    order_index: 2,
    question_no: '第 2 题（Cache）',
    title: 'Cache 直接映射三格地址结构与总容量（原 18 题）',
    capability_tier: 'L1_DIAGRAM_CALC',
    max_score: 25,
    diagram_as_scoring_point: true,
    verifier_plugin: 'cache_direct_map',
    verifier_params_json: {
      main_mem_addr_bits: 32,
      word_size_bits: 32,
      words_per_block: 4,
      cache_data_words: 4096,
      write_back: true,
    },
    checklist_items_json: [
      { id: 'd1', label: '三格地址结构框', desc: '画出 Tag(18) | Index(10) | Offset(4)', points: 5, mode: 'code_verify' },
      { id: 'd2', label: '位宽推导过程', desc: '块内 4 位、Cache 行号 10 位、主存标记 18 位', points: 8, mode: 'code_verify' },
      { id: 'd3', label: '标记阵列位宽', desc: '回写法含有效位(1)+脏位(1) -> 20 位/行', points: 6, mode: 'code_verify' },
      { id: 'd4', label: '总容量核算', desc: '128K位 + 20K位 = 148K位（18.5KB 等价）', points: 6, mode: 'code_verify' },
    ],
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
    checklist_items_json: [
      { id: 's1', label: '第 1~4 轮部分积加法与右移', desc: '每轮判断乘数末位(+X/+0)、加法与右移 1 位', points: 20, mode: 'code_verify' },
      { id: 's2', label: '乘积低位同步右移', desc: '4 轮右移低位拼接 1111', points: 4, mode: 'code_verify' },
      { id: 's3', label: '符号位异或与最终结论', desc: 'X0 ⊕ Y0 = 0（正数）及 X·Y = +0.10001111', points: 6, mode: 'code_verify' },
    ],
    custom_prompt: '',
  },
  {
    order_index: 4,
    question_no: '第 4 题（图 3.13）',
    title: '字位同时扩展及 CPU 连接图（图 3.13）',
    capability_tier: 'L3_CIRCUIT_DRAWING',
    max_score: 25,
    diagram_as_scoring_point: true,
    checklist_items_json: [
      { id: 'c1', label: '[AI预检] 芯片数量与规格', desc: '画出 8 片 16K×4 位芯片并两两分组（4组×2片组成64K×8）', points: 5, mode: 'ai_precheck' },
      { id: 'c2', label: '[AI预检] 2/4 译码器与高位', desc: '画出 2/4 译码器且输入端正确标明接 CPU 的 A15、A14', points: 5, mode: 'ai_precheck' },
      { id: 'c3', label: '[目视核线] 4 组 /CS 片选连线', desc: '译码器输出 0/1/2/3 分别连至①②、③④、⑤⑥、⑦⑧ 的 /CS', points: 5, mode: 'human_visual' },
      { id: 'c4', label: '[目视核线] A0~A13 与 /WE 并联', desc: '低 14 位地址线 A0~A13 及写使能 /WE 全部并联接入 8 片芯片', points: 5, mode: 'human_visual' },
      { id: 'c5', label: '[目视核线] D0~D7 高低 4 位分接', desc: '每组内两片芯片分别接入高 4 位 (D4~D7) 与低 4 位 (D0~D3)', points: 5, mode: 'human_visual' },
    ],
    custom_prompt: '',
  },
];

export async function createDemoAssignment(page: Page): Promise<number> {
  const res = await page.request.post('/api/assignments', {
    data: {
      title: '计组期中手写大题（第 2–5 章）',
      course_name: '计算机组成原理 (408)',
      total_score: 100,
    },
  });
  expect(res.ok()).toBeTruthy();
  const created = (await res.json()) as { id: number };
  for (const q of DEMO_QUESTIONS) {
    const qRes = await page.request.post(`/api/assignments/${created.id}/questions`, { data: q });
    expect(qRes.ok()).toBeTruthy();
  }
  await page.reload();
  await expect(page.locator('aside')).toBeVisible();
  await expect(page.locator('tbody tr.ant-table-row').first()).toContainText('计组期中手写大题');
  return created.id;
}

/** 点击左侧导航项(侧边栏与顶栏存在同名按钮,限定 aside 作用域)。 */
export function navButton(page: Page, name: RegExp): Locator {
  return page.locator('aside').getByRole('button', { name });
}

/**
 * 为已导入的空壳示例任务补建两份学生提交并触发初评，随后刷新页面以载入最新队列。
 * 与后端 tests/conftest.py 的 seed_shell_submissions 保持一致。
 */
export async function seedShellSubmissions(
  page: Page,
  students: Array<[string, string]> = [
    ['202601', '张小明'],
    ['202629', '王雨桐'],
  ],
): Promise<number> {
  const listRes = await page.request.get('/api/assignments');
  expect(listRes.ok()).toBeTruthy();
  const list = (await listRes.json()) as Array<{ id: number }>;
  expect(list.length).toBeGreaterThan(0);
  const aid = list[0].id;
  for (const [student_no, student_name] of students) {
    const subRes = await page.request.post(`/api/assignments/${aid}/submissions`, {
      data: { student_no, student_name },
    });
    expect(subRes.ok()).toBeTruthy();
  }
  const gradeRes = await page.request.post(`/api/assignments/${aid}/grade`);
  expect(gradeRes.ok()).toBeTruthy();
  await page.reload();
  await expect(page.locator('aside')).toBeVisible();
  return aid;
}

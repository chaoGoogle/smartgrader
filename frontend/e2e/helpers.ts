import { Locator, Page, expect } from '@playwright/test';
import { COMPS_EXAMPLE_QUESTIONS } from '../src/utils/compsExample';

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
 * 与新建任务「计组经典示例题」模板共用同一份定义（src/utils/compsExample.ts）。
 */
const DEMO_QUESTIONS = COMPS_EXAMPLE_QUESTIONS;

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
  // 异步 202 Accepted：轮询 /grade-progress 直到后台批改完成
  for (let i = 0; i < 60; i++) {
    const pRes = await page.request.get(`/api/assignments/${aid}/grade-progress`);
    if (pRes.ok()) {
      const p = (await pRes.json()) as { running?: boolean };
      if (!p.running) break;
    }
    await page.waitForTimeout(150);
  }
  await page.reload();
  await expect(page.locator('aside')).toBeVisible();
  return aid;
}

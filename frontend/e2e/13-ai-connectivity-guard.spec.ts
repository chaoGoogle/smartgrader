import http from 'node:http';
import { expect, test } from '@playwright/test';
import { createDemoAssignment, registerAndEnter, seedShellSubmissions } from './helpers';

function startMockOpenAIServer(): Promise<{ baseUrl: string; close: () => Promise<void> }> {
  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      if (req.url === '/v1/models') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ object: 'list', data: [{ id: 'mock-vision-llm' }] }));
        return;
      }
      res.writeHead(404);
      res.end();
    });
    server.on('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      if (!addr || typeof addr === 'string') {
        reject(new Error('unexpected address'));
        return;
      }
      resolve({
        baseUrl: `http://127.0.0.1:${addr.port}/v1`,
        close: () => new Promise<void>((r) => server.close(() => r())),
      });
    });
  });
}

test.describe('启动 AI 连通性检测与断连禁用守卫', () => {
  test('启动检测到 AI 未连通时禁用所有 AI 操作；配置可用服务后立即解锁', async ({ page }) => {
    // 默认访客会话具备管理员权限，可直接测试「引擎设置」保存后自动重检解锁流程
    await page.goto('/');
    await expect(page.getByRole('heading', { name: '任务总览' })).toBeVisible({ timeout: 10000 });
    await createDemoAssignment(page, 'AI 连通性守卫验收任务');
    await seedShellSubmissions(page, [['202601', '张小明']]);

    // 1. 默认 E2E 后端指向无监听端口 -> 启动检测自动失败并出现顶部提示横幅
    const banner = page.getByTestId('ai-connectivity-banner');
    await expect(banner).toBeVisible({ timeout: 10000 });
    await expect(banner).toContainText('AI 服务连通性检测失败');

    // 2. 题目与标准页：「AI 分析采分点」禁用
    await page.locator('aside').getByRole('button', { name: /题目与标准/ }).click();
    await expect(page.getByRole('button', { name: /AI 分析采分点/ })).toBeDisabled();

    // 3. 收图与初评页：「一键判分（批量初评）」与自动初评勾选禁用
    await page.locator('aside').getByRole('button', { name: /收图与初评/ }).click();
    await expect(page.getByRole('button', { name: /一键判分/ })).toBeDisabled();
    await expect(page.getByRole('checkbox').first()).toHaveAttribute('aria-disabled', 'true');

    // 4. 人工复核页：「一键 AI 复测（全班）」与「AI 复测本份」禁用，但人工终审仍可用
    await page.locator('aside').getByRole('button', { name: /人工复核/ }).click();
    await expect(page.getByRole('button', { name: /一键 AI 复测/ })).toBeDisabled();
    await expect(page.getByRole('button', { name: /AI 复测本份/ })).toBeDisabled();

    // 5. 启动本地 mock OpenAI 服务，在「引擎设置」中保存后自动重检连通 -> 横幅消失且 AI 按钮全部解锁
    const mock = await startMockOpenAIServer();
    try {
      await page.locator('aside').getByRole('button', { name: /引擎设置/ }).click();
      await page.locator('#llm-base-url').fill(mock.baseUrl);
      await page.locator('#llm-model-name').fill('mock-vision-llm');
      await page.getByRole('button', { name: /保存配置/ }).click();

      await expect(banner).toBeHidden({ timeout: 10000 });

      await page.locator('aside').getByRole('button', { name: /题目与标准/ }).click();
      await expect(page.getByRole('button', { name: /AI 分析采分点/ })).toBeEnabled();

      await page.locator('aside').getByRole('button', { name: /收图与初评/ }).click();
      await expect(page.getByRole('button', { name: /一键判分/ })).toBeEnabled();

      await page.locator('aside').getByRole('button', { name: /人工复核/ }).click();
      await expect(page.getByRole('button', { name: /一键 AI 复测/ })).toBeEnabled();
      await expect(page.getByRole('button', { name: /AI 复测本份/ })).toBeEnabled();
    } finally {
      // 恢复不可达地址，避免影响后续测试
      await page.request.put('/api/settings', {
        data: { llm_api_base_url: 'http://127.0.0.1:65535/v1' },
      }).catch(() => undefined);
      await mock.close();
    }
  });
});

import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import { E2E_PASSWORD, createDemoAssignment } from './helpers';

const ADMIN_USER = 'e2e_settings_admin';
const FIXTURE = resolve(dirname(fileURLToPath(import.meta.url)), 'fixtures/e2e-sample-photo.png');

interface CapturedChatCall {
  kind: 'ocr' | 'analyze' | 'refine';
  systemPrompt: string;
  userContent: unknown;
}

function readJsonBody(req: IncomingMessage): Promise<Record<string, unknown>> {
  return new Promise((resolveBody, reject) => {
    const chunks: Buffer[] = [];
    req.on('data', (c: Buffer) => chunks.push(c));
    req.on('end', () => {
      try {
        resolveBody(JSON.parse(Buffer.concat(chunks).toString('utf8')) as Record<string, unknown>);
      } catch (err) {
        reject(err);
      }
    });
    req.on('error', reject);
  });
}

function classifyChatCall(messages: Array<{ role: string; content: unknown }>): CapturedChatCall {
  const sysMsg = messages.find((m) => m.role === 'system');
  const userMsg = messages.find((m) => m.role === 'user');
  const systemPrompt = typeof sysMsg?.content === 'string' ? sysMsg.content : '';
  const userContent = userMsg?.content;

  let userText = '';
  if (typeof userContent === 'string') {
    userText = userContent;
  } else if (Array.isArray(userContent)) {
    userText = userContent
      .filter((p): p is { type: string; text?: string } => typeof p === 'object' && p !== null)
      .map((p) => (p.type === 'text' && typeof p.text === 'string' ? p.text : ''))
      .join('\n');
  }

  let kind: CapturedChatCall['kind'] = 'refine';
  if (userText.includes('OCR 识别')) {
    kind = 'ocr';
  } else if (userText.includes('满分：') && userText.includes('题目：')) {
    kind = 'analyze';
  }
  return { kind, systemPrompt, userContent };
}

test('R2 验收: AI 分析采分点去图 OCR 直传多模态 + 提示词完全覆盖与留空回退默认', async ({ page }) => {
  test.setTimeout(90_000);

  const STUB_MODEL = `stub-vlm-${Date.now()}`;
  const capturedCalls: CapturedChatCall[] = [];
  const stubServer = createServer(async (req: IncomingMessage, res: ServerResponse) => {
    res.setHeader('Content-Type', 'application/json');
    if (req.method === 'GET' && req.url?.endsWith('/models')) {
      res.writeHead(200);
      res.end(JSON.stringify({ data: [{ id: STUB_MODEL }] }));
      return;
    }
    if (req.method === 'POST' && req.url?.endsWith('/chat/completions')) {
      const body = await readJsonBody(req);
      const messages = (body.messages as Array<{ role: string; content: unknown }>) || [];
      const captured = classifyChatCall(messages);
      capturedCalls.push(captured);

      let replyContent = '';
      if (captured.kind === 'analyze') {
        replyContent = JSON.stringify({
          checklist_items: [
            { label: '桩模型采分点A', desc: '来自多模态直传分析', points: 10, mode: 'l1_semantic' },
            { label: '桩模型采分点B', desc: '覆盖题干与参考图', points: 10, mode: 'l1_semantic' },
          ],
          note: '桩模型多模态采分点分析完成',
        });
      } else if (captured.kind === 'ocr') {
        replyContent = '第1题\n测试学生作答：命中桩模型采分点A。';
      } else {
        replyContent = JSON.stringify({
          relevant: true,
          matched_dimensions: ['桩模型采分点A'],
          missed_dimensions: ['桩模型采分点B'],
          score: 10,
          feedback: '桩模型判分反馈',
        });
      }
      res.writeHead(200);
      res.end(JSON.stringify({ choices: [{ message: { content: replyContent } }] }));
      return;
    }
    res.writeHead(404);
    res.end(JSON.stringify({ error: 'not found' }));
  });

  await new Promise<void>((resolveListen) => {
    stubServer.listen(0, '127.0.0.1', () => resolveListen());
  });
  const addr = stubServer.address();
  const port = typeof addr === 'object' && addr ? addr.port : 0;
  const stubBaseUrl = `http://127.0.0.1:${port}/v1`;

  const CUSTOM_OCR_PROMPT = `CUSTOM_OCR_SYSTEM_OVERRIDE_TOKEN_987_${Date.now()}`;
  const CUSTOM_ANALYZE_PROMPT = 'CUSTOM_ANALYZE_SYSTEM_OVERRIDE_TOKEN_654';

  await page.goto('/');
  // 复用/注册管理员账号以拥有系统设置权限
  const reg = await page.request.post('/api/auth/register', {
    data: { username: ADMIN_USER, display_name: 'E2E 设置', password: E2E_PASSWORD },
  });
  if (!reg.ok()) {
    const login = await page.request.post('/api/auth/login', {
      data: { username: ADMIN_USER, password: E2E_PASSWORD },
    });
    expect(login.ok()).toBeTruthy();
  }
  await page.reload();
  const aside = page.locator('aside');
  await expect(aside).toBeVisible();
  await expect(aside.getByText('系统管理员')).toBeVisible();

  try {
    // 1. 在引擎设置页配置桩服务地址与两个自定义提示词并持久化保存
    await aside.getByRole('button', { name: /引擎设置/ }).click();
    await page.locator('#llm-base-url').fill(stubBaseUrl);
    await page.locator('#llm-model-name').fill(STUB_MODEL);
    await page.locator('#llm-api-key').fill('stub-secret-key');
    await page.locator('#ocr-prompt').fill(`  ${CUSTOM_OCR_PROMPT}  `);
    await page.locator('#analyze-rubric-prompt').fill(`  ${CUSTOM_ANALYZE_PROMPT}  `);
    await page.getByRole('button', { name: '保存配置' }).click();
    await expect(page.getByRole('status').filter({ hasText: '成功' }).last()).toBeVisible();

    // 刷新页面验证持久化回显（trim 后）
    await page.reload();
    await aside.getByRole('button', { name: /引擎设置/ }).click();
    await expect(page.locator('#ocr-prompt')).toHaveValue(CUSTOM_OCR_PROMPT);
    await expect(page.locator('#analyze-rubric-prompt')).toHaveValue(CUSTOM_ANALYZE_PROMPT);

    // 2. 建示例任务，进入「题目与标准」，上传标准参考图并填写标准答案，触发「AI 分析采分点」
    await createDemoAssignment(page);
    await aside.getByRole('button', { name: /题目与标准/ }).click();

    await page.locator('input[type="file"][accept="image/*"]').first().setInputFiles(FIXTURE);
    await expect(page.locator('img[alt="本题标准参考图"]')).toBeVisible({ timeout: 15_000 });
    await page.locator('textarea').nth(1).fill('自定义标准答案要点：总线仲裁包含集中式与分布式。');

    capturedCalls.length = 0;
    await page.getByRole('button', { name: /AI 分析采分点/ }).click();
    await expect(page.getByRole('status').filter({ hasText: /采分点分析完成/ }).last()).toBeVisible({
      timeout: 20_000,
    });

    // 断言：零 OCR 调用，仅一次多模态 analyze 调用
    const ocrOnAnalyze = capturedCalls.filter((c) => c.kind === 'ocr');
    const analyzeCalls = capturedCalls.filter((c) => c.kind === 'analyze');
    expect(ocrOnAnalyze).toHaveLength(0);
    expect(analyzeCalls).toHaveLength(1);

    // 断言：system prompt 完全等于自定义 analyze_rubric_prompt（不含内置默认任何片段）
    expect(analyzeCalls[0].systemPrompt).toBe(CUSTOM_ANALYZE_PROMPT);
    expect(analyzeCalls[0].systemPrompt).not.toContain('命题与阅卷助手');
    expect(analyzeCalls[0].systemPrompt).not.toContain('采分核查清单');

    // 断言：user content 为多模态数组，直传 base64 JPEG 参考图 + 题干 + 标准答案
    expect(Array.isArray(analyzeCalls[0].userContent)).toBeTruthy();
    const parts = analyzeCalls[0].userContent as Array<{
      type: string;
      text?: string;
      image_url?: { url: string };
    }>;
    const imgPart = parts.find((p) => p.type === 'image_url');
    const txtPart = parts.find((p) => p.type === 'text');
    expect(imgPart?.image_url?.url).toMatch(/^data:image\/jpeg;base64,/);
    expect(txtPart?.text).toContain('题目：');
    expect(txtPart?.text).toContain('自定义标准答案要点：总线仲裁包含集中式与分布式。');

    // 3. 上传学生答卷并触发判分，验证自定义 ocr_prompt 完整替换内置 OCR 系统提示词
    await aside.getByRole('button', { name: /收图与初评/ }).click();
    await page.getByLabel('学号').fill('202699');
    await page.getByLabel('姓名').fill('提示词验证');
    capturedCalls.length = 0;
    await page.locator('input[type="file"][multiple]').first().setInputFiles(FIXTURE);
    await expect(page.getByRole('cell', { name: '提示词验证' })).toBeVisible({ timeout: 20_000 });
    await page.getByRole('button', { name: /一键判分/ }).click();
    await expect
      .poll(() => capturedCalls.filter((c) => c.kind === 'ocr').length, { timeout: 25_000 })
      .toBeGreaterThan(0);

    const ocrCallsCustom = capturedCalls.filter((c) => c.kind === 'ocr');
    expect(ocrCallsCustom.length).toBeGreaterThan(0);
    for (const call of ocrCallsCustom) {
      expect(call.systemPrompt).toBe(CUSTOM_OCR_PROMPT);
      expect(call.systemPrompt).not.toContain('高精度的中文手写与印刷体 OCR 转写引擎');
    }

    // 4. 留空两个提示词并保存，验证恢复为系统内置默认提示词
    await aside.getByRole('button', { name: /引擎设置/ }).click();
    await page.locator('#ocr-prompt').fill('');
    await page.locator('#analyze-rubric-prompt').fill('');
    await page.getByRole('button', { name: '保存配置' }).click();
    await expect(page.getByRole('status').filter({ hasText: '成功' }).last()).toBeVisible();

    // 再次触发 AI 分析采分点 -> 恢复内置默认 analyzeChecklistSystemPrompt
    await aside.getByRole('button', { name: /题目与标准/ }).click();
    capturedCalls.length = 0;
    await page.getByRole('button', { name: /AI 分析采分点/ }).click();
    await expect(page.getByRole('status').filter({ hasText: /采分点分析完成/ }).last()).toBeVisible({
      timeout: 20_000,
    });
    const analyzeDefault = capturedCalls.filter((c) => c.kind === 'analyze');
    expect(analyzeDefault).toHaveLength(1);
    expect(analyzeDefault[0].systemPrompt).toContain('命题与阅卷助手');
    expect(analyzeDefault[0].systemPrompt).not.toContain(CUSTOM_ANALYZE_PROMPT);

    // 再次复测学生答卷 -> 恢复内置默认 OpenAIVisionSystemPrompt
    await aside.getByRole('button', { name: /人工复核/ }).click();
    capturedCalls.length = 0;
    await page.getByRole('button', { name: 'AI 复测本份' }).click();
    await expect(page.getByRole('status').filter({ hasText: /复测完成/ }).last()).toBeVisible({
      timeout: 25_000,
    });
    const ocrDefault = capturedCalls.filter((c) => c.kind === 'ocr');
    expect(ocrDefault.length).toBeGreaterThan(0);
    expect(ocrDefault[0].systemPrompt).toContain('高精度的中文手写与印刷体 OCR 转写引擎');
    expect(ocrDefault[0].systemPrompt).not.toContain(CUSTOM_OCR_PROMPT);
  } finally {
    // 清理全局系统设置，避免影响其他 E2E 用例
    await page.request
      .put('/api/settings', {
        data: {
          llm_api_base_url: 'http://127.0.0.1:65534/v1',
          ocr_prompt: '',
          analyze_rubric_prompt: '',
        },
      })
      .catch(() => undefined);
    stubServer.close();
  }
});
